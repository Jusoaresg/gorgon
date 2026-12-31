package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	"github.com/jusoaresg/gorgon/internal/episode_content/model"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/pkg/services"
)

type ErrQBittorrentHostPortNotSet interface {
	Error() string
	IsProwlarrConfigWarn() bool
}
type QBittorrentHostPortNotSet struct{}

func (m *QBittorrentHostPortNotSet) Error() string {
	return "QBittorrent Host or Port not set"
}

func (m *QBittorrentHostPortNotSet) IsProwlarrConfigWarn() bool {
	return true
}

// LoginRefusedError means qBittorrent answered and turned the login down, so
// repeating it with the same details only brings a ban closer.
type LoginRefusedError struct {
	// Banned is true when this address is blocked after too many failed logins.
	Banned bool
	reason string
}

func (e *LoginRefusedError) Error() string {
	return e.reason
}

type addTorrentResponse struct {
	AddedTorrentIds []string `json:"added_torrent_ids"`
	FailureCount    int      `json:"failure_count"`
	PendingCount    int      `json:"pending_count"`
	SuccessCount    int      `json:"success_count"`
}

type qbittorrentSessionKey struct {
	host     string
	port     string
	username string
	password string
}

type qbittorrentSession struct {
	mu         sync.Mutex
	sid        string
	cookieName string
}

var (
	sessionCacheMu sync.Mutex
	sessionCache   = make(map[qbittorrentSessionKey]*qbittorrentSession)
)

func getOrCreateSession(host, port, username, password string) *qbittorrentSession {
	key := qbittorrentSessionKey{
		host:     strings.TrimSpace(host),
		port:     strings.TrimSpace(port),
		username: username,
		password: password,
	}

	sessionCacheMu.Lock()
	defer sessionCacheMu.Unlock()

	if s, ok := sessionCache[key]; ok {
		return s
	}

	s := &qbittorrentSession{}
	sessionCache[key] = s
	return s
}

// ResetSessionCache clears all cached qBittorrent sessions.
// Useful for test isolation or forcing re-authentication across instances.
func ResetSessionCache() {
	sessionCacheMu.Lock()
	defer sessionCacheMu.Unlock()
	sessionCache = make(map[qbittorrentSessionKey]*qbittorrentSession)
}

type QBittorrentService struct {
	APIService *services.APIService
	Logger     *slog.Logger

	username       string
	password       string
	DownloadFolder string

	sessionOnce sync.Once
	session     *qbittorrentSession
}

func NewQBittorrentService(logger *slog.Logger) (*QBittorrentService, error) {
	configFile, err := config.LoadConfig()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(configFile.QBittorrentPort) == "" {
		return nil, &QBittorrentHostPortNotSet{}
	}
	return NewQBittorrentServiceFromConfig(*configFile, logger)
}

// NewQBittorrentServiceFromConfig uses a configuration snapshot and shares its authenticated session.
func NewQBittorrentServiceFromConfig(cfg schemas.ConfigFile, logger *slog.Logger) (*QBittorrentService, error) {
	host := strings.TrimRight(strings.TrimSpace(cfg.QBittorrentHost), "/")
	if host == "" {
		return nil, &QBittorrentHostPortNotSet{}
	}
	if !strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://") {
		host = "http://" + host
	}
	baseURL, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("invalid qBittorrent host: %w", err)
	}
	if port := strings.TrimSpace(cfg.QBittorrentPort); port != "" && baseURL.Port() == "" {
		baseURL.Host = net.JoinHostPort(baseURL.Hostname(), port)
	}
	if logger == nil {
		logger = slog.Default()
	}

	return &QBittorrentService{
		APIService:     services.NewAPIService(baseURL.String(), logger),
		Logger:         logger,
		username:       cfg.QBittorrentUsername,
		password:       cfg.QBittorrentPassword,
		DownloadFolder: cfg.QBittorrentDownloadFolder,
		session:        getOrCreateSession(cfg.QBittorrentHost, cfg.QBittorrentPort, cfg.QBittorrentUsername, cfg.QBittorrentPassword),
	}, nil
}

func (q *QBittorrentService) getSession() *qbittorrentSession {
	q.sessionOnce.Do(func() {
		if q.session == nil {
			q.session = &qbittorrentSession{}
		}
	})
	return q.session
}

func (q *QBittorrentService) Name() string {
	return "qBittorrent"
}

func (q *QBittorrentService) isAuthenticatedLocked(s *qbittorrentSession) bool {
	return s.sid != ""
}

func (q *QBittorrentService) IsAuthenticated() bool {
	s := q.getSession()
	s.mu.Lock()
	defer s.mu.Unlock()

	return q.isAuthenticatedLocked(s)
}

func (q *QBittorrentService) Login(request *schema.QBittorrentLoginRequest) error {
	s := q.getSession()
	s.mu.Lock()
	defer s.mu.Unlock()

	return q.loginLocked(context.Background(), s, request)
}

func (q *QBittorrentService) loginLocked(ctx context.Context, s *qbittorrentSession, request *schema.QBittorrentLoginRequest) error {
	form := url.Values{}
	form.Add("username", request.Username)
	form.Add("password", request.Password)

	headers := map[string]string{
		"Referer": q.APIService.Url,
	}

	resp, err := q.APIService.PostRawContext(
		ctx,
		"/api/v2/auth/login",
		"application/x-www-form-urlencoded",
		strings.NewReader(form.Encode()),
		headers,
	)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return q.loginRefusedError(resp)
	}

	sid, cookieName, ok := extractSessionCookie(resp)
	if !ok {
		// A wrong username or password is a 200 with this body before qBittorrent 5.2.
		if resp.StatusCode == http.StatusOK && responseBodySnippet(resp) == "Fails." {
			return &LoginRefusedError{reason: "invalid credentials"}
		}
		return fmt.Errorf("QBittorrent SID not found (status=%d)", resp.StatusCode)
	}

	q.Logger.Debug("qbittorrent login successful",
		slog.Int("status", resp.StatusCode),
		slog.String("cookie_name", cookieName),
		slog.Int("sid_length", len(sid)),
	)

	s.sid = sid
	s.cookieName = cookieName
	return nil
}

// extractSessionCookie finds the session cookie in a login response. Since
// qBittorrent 5.2 the cookie is named "QBT_SID_<port>" instead of "SID"; both
// forms are accepted. The cookie value must be non-empty.
func extractSessionCookie(resp *http.Response) (sid, cookieName string, ok bool) {
	for _, cookie := range resp.Cookies() {
		if cookie.Value == "" {
			continue
		}
		if strings.HasPrefix(cookie.Name, "SID") || strings.HasPrefix(cookie.Name, "QBT_SID") {
			return cookie.Value, cookie.Name, true
		}
	}
	return "", "", false
}

// loginRefusedError builds an error for a 401 or 403 login response. qBittorrent
// returns 403 when the client IP is banned after too many failed attempts,
// which is a different problem from wrong credentials.
func (q *QBittorrentService) loginRefusedError(resp *http.Response) error {
	snippet := responseBodySnippet(resp)
	if resp.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(snippet), "banned") {
		return &LoginRefusedError{Banned: true, reason: fmt.Sprintf(
			"qbittorrent refused login: this IP is temporarily banned after too many failed authentication attempts; wait for the ban to expire or restart qbittorrent (body=%q)",
			snippet,
		)}
	}
	if snippet == "" {
		return &LoginRefusedError{reason: "invalid credentials"}
	}
	return &LoginRefusedError{reason: fmt.Sprintf("invalid credentials (body=%q)", snippet)}
}

func (q *QBittorrentService) EnsureAuthenticated() error {
	return q.ensureAuthenticated(context.Background())
}

func (q *QBittorrentService) ensureAuthenticated(ctx context.Context) error {
	s := q.getSession()
	s.mu.Lock()
	defer s.mu.Unlock()

	if q.isAuthenticatedLocked(s) {
		return nil
	}

	req := schema.QBittorrentLoginRequest{
		Username: q.username,
		Password: q.password,
	}

	if err := q.loginLocked(ctx, s, &req); err != nil {
		return fmt.Errorf("error while logging on qbittorrent: %w", err)
	}

	return nil
}

func (q *QBittorrentService) Reauthenticate(oldSID string) error {
	return q.reauthenticate(context.Background(), oldSID)
}

func (q *QBittorrentService) reauthenticate(ctx context.Context, oldSID string) error {
	s := q.getSession()
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.sid != oldSID {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.sid = ""

	req := schema.QBittorrentLoginRequest{
		Username: q.username,
		Password: q.password,
	}
	return q.loginLocked(ctx, s, &req)
}

func (q *QBittorrentService) cookieHeader() string {
	s := q.getSession()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cookieName != "" {
		return fmt.Sprintf("%s=%s", s.cookieName, s.sid)
	}
	return fmt.Sprintf("SID=%s", s.sid)
}

func (q *QBittorrentService) currentSID() string {
	s := q.getSession()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sid
}

// responseBodySnippet reads up to 512 bytes of an error response body so the
// reason sent by qbittorrent (ban message, validation error, etc.) shows up
// in logs instead of a bare status code.
func responseBodySnippet(resp *http.Response) string {
	if resp.Body == nil {
		return ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return strings.TrimSpace(string(body))
}

func (q *QBittorrentService) CheckConnection() error {
	return q.CheckConnectionContext(context.Background())
}

// CheckConnectionContext verifies the connection with an authenticated version request.
func (q *QBittorrentService) CheckConnectionContext(ctx context.Context) error {
	if q == nil || q.APIService == nil {
		return errors.New("qbittorrent service not configured")
	}
	resp, err := q.doAuthenticatedRequestContext(ctx, func() (*http.Response, error) {
		headers := map[string]string{
			"Cookie":  q.cookieHeader(),
			"Referer": q.APIService.Url,
		}
		return q.APIService.GetWithHeadersRawContext(ctx, "/api/v2/app/version", headers)
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf(
			"qbittorrent connection check failed (status=%d): %s",
			resp.StatusCode,
			responseBodySnippet(resp),
		)
	}
	return nil
}

func (q *QBittorrentService) Logout() error {
	return nil
}

// doAuthenticatedRequest runs an authenticated API call. When the call comes
// back with 403 (expired/invalidated session), it re-authenticates once and
// retries. The request func must return the raw response (it may hold a
// non-OK status); converting statuses into domain errors is done by the
// callers afterwards, otherwise the retry would never be reached.
func (q *QBittorrentService) doAuthenticatedRequest(request func() (*http.Response, error)) (*http.Response, error) {
	return q.doAuthenticatedRequestContext(context.Background(), request)
}

func (q *QBittorrentService) doAuthenticatedRequestContext(ctx context.Context, request func() (*http.Response, error)) (*http.Response, error) {
	if err := q.ensureAuthenticated(ctx); err != nil {
		return nil, err
	}

	oldSID := q.currentSID()

	resp, err := request()
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusForbidden {
		return resp, nil
	}

	resp.Body.Close()

	if err := q.reauthenticate(ctx, oldSID); err != nil {
		return nil, err
	}

	resp, err = request()
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusForbidden {
		defer resp.Body.Close()
		return nil, fmt.Errorf(
			"qbittorrent request failed after re-authentication (status=%d): %s",
			resp.StatusCode,
			responseBodySnippet(resp),
		)
	}

	return resp, nil
}

func normalizeHash(hash string) string {
	return strings.ToLower(strings.TrimSpace(hash))
}

func (q *QBittorrentService) AddTorrent(torrentUrl string) error {
	_, err := q.addTorrentWithOptions(torrentUrl, false)
	return err
}

// AddBatchTorrent adds a batch/season-pack torrent with sequential download and first/last piece
// priority enabled so individual episodes finish in order and can be imported incrementally.
func (q *QBittorrentService) AddBatchTorrent(torrentUrl string) error {
	_, err := q.addTorrentWithOptions(torrentUrl, true)
	return err
}

// EnsureTorrent adds a torrent, with sequential download for batches. created is false
// when the client already had it, so callers know not to delete it if they fail later.
// qBittorrent answers a duplicate and a rejected torrent with the same 409, so the hash
// is looked up before it counts as a duplicate.
func (q *QBittorrentService) EnsureTorrent(torrentUrl, hash string, sequential bool) (created bool, err error) {
	created, err = q.addTorrentWithOptions(torrentUrl, sequential)
	if err != nil || created {
		return created, err
	}
	var existing []schema.CheckTorrentResponse
	if err := q.CheckTorrentsWithHash("all", hash, &existing); err != nil {
		return false, fmt.Errorf("failed to confirm that the torrent is in qBittorrent: %w", err)
	}
	for _, torrent := range existing {
		if hash != "" && normalizeHash(torrent.Hash) == normalizeHash(hash) {
			return false, nil
		}
	}
	return false, errors.New("qBittorrent rejected the torrent")
}

func (q *QBittorrentService) addTorrentWithOptions(torrentUrl string, sequential bool) (created bool, err error) {
	var rawBody string

	resp, err := q.doAuthenticatedRequest(func() (*http.Response, error) {
		rawBody = ""

		var requestBody bytes.Buffer
		writer := multipart.NewWriter(&requestBody)

		writer.WriteField("urls", torrentUrl)
		writer.WriteField("category", "gorgon")
		writer.WriteField("skip_checking", "false")
		writer.WriteField("root_folder", "false")
		writer.WriteField("paused", "false")
		if sequential {
			writer.WriteField("sequentialDownload", "true")
			writer.WriteField("firstLastPiecePrio", "true")
		}
		writer.Close()

		headers := map[string]string{
			"Content-Type": writer.FormDataContentType(),
			"Cookie":       q.cookieHeader(),
			"Referer":      q.APIService.Url,
		}

		return q.APIService.Post("/api/v2/torrents/add", requestBody.Bytes(), &rawBody, headers)
	})
	if err != nil {
		return false, err
	}

	if resp.StatusCode == http.StatusConflict {
		q.Logger.Info("torrent already exists in torrent client", slog.String("url", torrentUrl))
		return false, nil
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return false, fmt.Errorf("failed to add torrent (status=%d)", resp.StatusCode)
	}

	trimmed := strings.TrimSpace(rawBody)
	if trimmed == "Fails." {
		return false, fmt.Errorf("failed to add torrent: qbittorrent rejected the torrent (body=%q)", trimmed)
	}
	if strings.HasPrefix(trimmed, "{") {
		var addResp addTorrentResponse
		if err := json.Unmarshal([]byte(trimmed), &addResp); err != nil {
			return false, fmt.Errorf("failed to decode add torrent response: %w", err)
		}
		if addResp.FailureCount > 0 {
			return false, fmt.Errorf("failed to add torrent (failures=%d)", addResp.FailureCount)
		}
	}

	return true, nil
}

type TorrentDeleter interface {
	DeleteTorrent(hash string, deleteFile bool) error
	DeleteTorrents(hashes []string, deleteFile bool) error
}

func (q *QBittorrentService) DeleteTorrent(hash string, deleteFile bool) error {
	return q.DeleteTorrents([]string{hash}, deleteFile)
}

func (q *QBittorrentService) DeleteTorrents(hashes []string, deleteFile bool) error {
	normalized := make([]string, 0, len(hashes))
	seen := make(map[string]struct{}, len(hashes))
	for _, h := range hashes {
		clean := normalizeHash(h)
		if clean == "" {
			continue
		}
		if _, exists := seen[clean]; exists {
			continue
		}
		seen[clean] = struct{}{}
		normalized = append(normalized, clean)
	}
	if len(normalized) == 0 {
		return nil
	}

	resp, err := q.doAuthenticatedRequest(func() (*http.Response, error) {
		form := url.Values{}
		form.Add("hashes", strings.Join(normalized, "|"))
		form.Add("deleteFiles", fmt.Sprintf("%t", deleteFile))

		headers := map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Cookie":       q.cookieHeader(),
			"Referer":      q.APIService.Url,
		}

		return q.APIService.PostRaw(
			"/api/v2/torrents/delete",
			"application/x-www-form-urlencoded",
			strings.NewReader(form.Encode()),
			headers,
		)
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to delete torrent (status=%d): %s", resp.StatusCode, responseBodySnippet(resp))
	}

	return nil
}

func (q *QBittorrentService) PauseTorrent(hash string) error {
	normalizedHash := normalizeHash(hash)
	if normalizedHash == "" {
		return errors.New("torrent hash is required")
	}

	resp, err := q.doAuthenticatedRequest(func() (*http.Response, error) {
		form := url.Values{}
		form.Add("hashes", normalizedHash)

		headers := map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Cookie":       q.cookieHeader(),
			"Referer":      q.APIService.Url,
		}

		resp, err := q.APIService.PostRaw("/api/v2/torrents/pause", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), headers)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			return q.APIService.PostRaw("/api/v2/torrents/stop", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), headers)
		}
		return resp, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to pause torrent (status=%d): %s", resp.StatusCode, responseBodySnippet(resp))
	}

	return nil
}

func (q *QBittorrentService) ResumeTorrent(hash string) error {
	normalizedHash := normalizeHash(hash)
	if normalizedHash == "" {
		return errors.New("torrent hash is required")
	}

	resp, err := q.doAuthenticatedRequest(func() (*http.Response, error) {
		form := url.Values{}
		form.Add("hashes", normalizedHash)

		headers := map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Cookie":       q.cookieHeader(),
			"Referer":      q.APIService.Url,
		}

		resp, err := q.APIService.PostRaw("/api/v2/torrents/resume", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), headers)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			return q.APIService.PostRaw("/api/v2/torrents/start", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), headers)
		}
		return resp, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to resume torrent (status=%d): %s", resp.StatusCode, responseBodySnippet(resp))
	}

	return nil
}

func (q *QBittorrentService) CheckTorrents(filter string, response *[]schema.CheckTorrentResponse) error {
	return q.CheckTorrentsWithCategory(filter, "", response)
}

func (q *QBittorrentService) CheckTorrentsWithCategory(filter, category string, response *[]schema.CheckTorrentResponse) error {
	resp, err := q.doAuthenticatedRequest(func() (*http.Response, error) {
		headers := map[string]string{
			"Cookie":  q.cookieHeader(),
			"Referer": q.APIService.Url,
		}

		params := url.Values{}
		if filter != "" {
			params.Add("filter", filter)
		}
		if category != "" {
			params.Add("category", category)
		}

		endpoint := fmt.Sprintf("/api/v2/torrents/info?%s", params.Encode())
		q.Logger.Debug("Calling QBittorrent API", slog.String("url", endpoint), slog.String("category", category))

		resp, err := q.APIService.GetWithHeadersRaw(endpoint, headers)
		if err != nil {
			return nil, fmt.Errorf("error while get torrent info: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			return resp, nil
		}

		if err := json.NewDecoder(resp.Body).Decode(response); err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("error decoding torrent info: %w", err)
		}

		resp.Body.Close()

		return resp, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf(
			"failed to get torrent info (status=%d): %s",
			resp.StatusCode,
			responseBodySnippet(resp),
		)
	}

	return nil
}

func (q *QBittorrentService) CheckTorrentsWithHash(filter, hash string, response *[]schema.CheckTorrentResponse) error {
	normalizedHash := normalizeHash(hash)
	if normalizedHash == "" {
		if response != nil {
			*response = []schema.CheckTorrentResponse{}
		}
		return nil
	}

	resp, err := q.doAuthenticatedRequest(func() (*http.Response, error) {
		headers := map[string]string{
			"Cookie":  q.cookieHeader(),
			"Referer": q.APIService.Url,
		}

		params := url.Values{}
		if filter != "" {
			params.Add("filter", filter)
		}
		params.Add("hashes", normalizedHash)
		endpoint := fmt.Sprintf("/api/v2/torrents/info?%s", params.Encode())

		resp, err := q.APIService.GetWithHeadersRaw(endpoint, headers)
		if err != nil {
			return nil, fmt.Errorf("error while get torrent info: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			return resp, nil
		}

		if err := json.NewDecoder(resp.Body).Decode(response); err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("error decoding torrent info: %w", err)
		}

		resp.Body.Close()

		return resp, nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf(
			"failed to get torrent info (status=%d): %s",
			resp.StatusCode,
			responseBodySnippet(resp),
		)
	}

	return nil
}

func (q *QBittorrentService) GetContent(hash string) ([]model.EpisodeContent, error) {
	normalizedHash := normalizeHash(hash)
	if normalizedHash == "" {
		return nil, errors.New("torrent hash is required")
	}

	resp, err := q.doAuthenticatedRequest(func() (*http.Response, error) {
		headers := map[string]string{
			"Cookie":  q.cookieHeader(),
			"Referer": q.APIService.Url,
		}

		endpoint := fmt.Sprintf("/api/v2/torrents/files?hash=%s", url.QueryEscape(normalizedHash))

		resp, err := q.APIService.GetWithHeadersRaw(endpoint, headers)
		if err != nil {
			return nil, err
		}

		return resp, nil
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"failed to get torrent files (status=%d): %s",
			resp.StatusCode,
			responseBodySnippet(resp),
		)
	}

	var files []schema.TorrentContent
	if err := json.NewDecoder(resp.Body).Decode(&files); err != nil {
		return nil, fmt.Errorf("error decoding torrent files: %w", err)
	}

	var content []model.EpisodeContent
	for _, f := range files {
		content = append(content, model.EpisodeContent{
			Name:     f.Name,
			Size:     float64(f.Size),
			Progress: f.Progress,
		})
	}

	return content, nil
}
