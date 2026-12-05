package routes

import (
	"net/http"
	"testing"

	"github.com/jusoaresg/gorgon/internal/episode"
	"github.com/jusoaresg/gorgon/internal/filter_profile"
	"github.com/jusoaresg/gorgon/internal/filter_settings"
	"github.com/jusoaresg/gorgon/internal/indexer"
	"github.com/jusoaresg/gorgon/internal/season"
	"github.com/jusoaresg/gorgon/internal/show"
	"github.com/jusoaresg/gorgon/internal/show_aliases"
	"github.com/jusoaresg/gorgon/internal/show_settings"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

func TestSetupDatabaseRouter_IndexerGetRoute(t *testing.T) {
	e := echo.New()
	v1 := e.Group("/api/v1/")

	SetupDatabaseRouter(
		v1,
		&show.Dependencies{},
		&episode.Dependencies{},
		&season.Dependencies{},
		&indexer.Dependencies{},
		&show_aliases.Dependencies{},
		&filter_profile.Dependencies{},
		&show_settings.Dependencies{},
		&filter_settings.Dependencies{},
	)

	var foundCorrect, foundBroken bool
	for _, r := range e.Routes() {
		if r.Method == http.MethodGet && r.Path == "/api/v1/database/indexer/:id" {
			foundCorrect = true
		}
		if r.Method == http.MethodGet && r.Path == "/api/v1/database/indexer:id" {
			foundBroken = true
		}
	}

	assert.True(t, foundCorrect, "expected GET /api/v1/database/indexer/:id route to be registered")
	assert.False(t, foundBroken, "did not expect malformed GET /api/v1/database/indexer:id route")
}
