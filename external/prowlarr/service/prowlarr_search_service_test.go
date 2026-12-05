package service

import (
	"log/slog"
	"testing"

	"github.com/jusoaresg/gorgon/config"
	configRepo "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewProwlarrSearchService_SharesRateLimiterAndSemaphore(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	repo := configRepo.NewAppConfigRepository(db, false)
	cfgSvc, err := configService.NewConfigService(repo, nil)
	require.NoError(t, err)

	host := "http://localhost"
	port := "9696"
	_, err = cfgSvc.Update(&schemas.UpdateConfigInput{
		ProwlarrHost: &host,
		ProwlarrPort: &port,
	})
	require.NoError(t, err)
	config.SetConfigService(cfgSvc)
	defer config.SetConfigService(nil)

	svc1, err := NewProwlarrSearchService(slog.Default())
	require.NoError(t, err)
	svc2, err := NewProwlarrSearchService(slog.Default())
	require.NoError(t, err)

	assert.Same(t, svc1.limiter, svc2.limiter, "background Prowlarr services must share the same rate limiter")
	assert.Equal(t, defaultSemaphore, svc1.semaphore)
	assert.Equal(t, defaultSemaphore, svc2.semaphore)
}
