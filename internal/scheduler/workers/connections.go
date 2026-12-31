package workers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jusoaresg/gorgon/config"
	prowlarr "github.com/jusoaresg/gorgon/external/prowlarr/service"
	qbittorrent "github.com/jusoaresg/gorgon/external/qbittorrent/service"
)

var (
	errTorrentNotConfigured  = errors.New("qBittorrent is not set up")
	errProwlarrNotConfigured = errors.New("Prowlarr is not set up")
)

// loginRetryDelay keeps a wrong password from getting this address banned.
const loginRetryDelay = 5 * time.Minute

type torrentSettings struct {
	host, port, username, password, folder string
}

// TorrentClient shares a client and login retry policy across the scheduler.
type TorrentClient struct {
	mu      sync.Mutex
	current *torrentConnection
}

type torrentConnection struct {
	settings torrentSettings
	client   *qbittorrent.QBittorrentService
	mu       sync.Mutex
	refused  *loginRefusedError
}

// loginRefusedError is returned until retryAt without sending another login.
type loginRefusedError struct {
	err     *qbittorrent.LoginRefusedError
	retryAt time.Time
}

func (e *loginRefusedError) Error() string {
	return fmt.Sprintf("%v (next login at %s)", e.err, e.retryAt.Format(time.RFC3339))
}

func (e *loginRefusedError) Unwrap() error { return e.err }

func (c *TorrentClient) connection() (*torrentConnection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cfg := config.GetAppConfig()
	settings := torrentSettings{
		host:     strings.TrimSpace(cfg.QBittorrentHost),
		port:     strings.TrimSpace(cfg.QBittorrentPort),
		username: cfg.QBittorrentUsername,
		password: cfg.QBittorrentPassword,
		folder:   cfg.QBittorrentDownloadFolder,
	}
	if c.current != nil && c.current.settings == settings {
		return c.current, nil
	}
	c.current = nil
	if settings.host == "" || settings.port == "" || settings.username == "" || settings.password == "" {
		return nil, errTorrentNotConfigured
	}
	client, err := qbittorrent.NewQBittorrentServiceFromConfig(cfg, config.GetLogger())
	if err != nil {
		return nil, err
	}
	c.current = &torrentConnection{settings: settings, client: client}
	return c.current, nil
}

func (c *TorrentClient) connect(ctx context.Context) (*qbittorrent.QBittorrentService, error) {
	conn, err := c.connection()
	if err != nil {
		return nil, err
	}
	// Only checks for the same credentials wait for one another. A slow
	// request must not delay or throttle a login with new settings.
	conn.mu.Lock()
	defer conn.mu.Unlock()
	// Another part of the app may have logged in since, so the wait is over.
	if conn.refused != nil && !conn.client.IsAuthenticated() && time.Now().Before(conn.refused.retryAt) {
		return nil, conn.refused
	}
	conn.refused = nil
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := conn.client.CheckConnectionContext(ctx); err != nil {
		// Only a refused login waits. A server that is starting, unreachable or
		// failing is tried again on the next cycle.
		var refused *qbittorrent.LoginRefusedError
		if errors.As(err, &refused) {
			conn.refused = &loginRefusedError{err: refused, retryAt: time.Now().Add(loginRetryDelay)}
			return nil, conn.refused
		}
		return nil, err
	}
	return conn.client, nil
}

// torrentProblem explains a connect error on the Health page.
func torrentProblem(err error) string {
	var refused *loginRefusedError
	if !errors.As(err, &refused) {
		return "Could not reach qBittorrent. Check that it is running and that the address and port in Settings are right. Gorgon tries again on every check."
	}
	next := refused.retryAt.In(config.GetAppLocation()).Format("15:04")
	if refused.err.Banned {
		return "qBittorrent blocked Gorgon after too many failed logins. Restart qBittorrent to remove the block, and check the username and password in Settings. Gorgon waits until " + next + " to try again."
	}
	return "qBittorrent did not accept the username or password. Correct them in Settings and the next check uses the new ones. Otherwise Gorgon waits until " + next + " to avoid being blocked."
}

func currentProwlarr() (*prowlarr.ProwlarrSearchService, error) {
	client, err := prowlarr.NewProwlarrSearchService(config.GetLogger())
	if err != nil || strings.TrimSpace(client.ApiKey) == "" {
		return nil, errProwlarrNotConfigured
	}
	return client, nil
}

// The public ping endpoint also succeeds with an invalid API key.
func checkProwlarr(ctx context.Context, client *prowlarr.ProwlarrSearchService) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return client.APIService.GetContext(ctx, "/api/v1/system/status", nil, map[string]string{"X-Api-Key": client.ApiKey})
}
