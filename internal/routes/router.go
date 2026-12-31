package routes

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/docs"
	"github.com/jusoaresg/gorgon/internal/app"
	"github.com/jusoaresg/gorgon/internal/artwork"
	backupRouter "github.com/jusoaresg/gorgon/internal/backup/web"
	blacklistRouter "github.com/jusoaresg/gorgon/internal/blacklist/web"
	downloadsRouter "github.com/jusoaresg/gorgon/internal/downloads/web"
	episodeRouter "github.com/jusoaresg/gorgon/internal/episode/web"
	healthRouter "github.com/jusoaresg/gorgon/internal/health/web"
	historyRouter "github.com/jusoaresg/gorgon/internal/history/web"
	logsRouter "github.com/jusoaresg/gorgon/internal/logs/web"
	showRouter "github.com/jusoaresg/gorgon/internal/show/web"
	todayRouter "github.com/jusoaresg/gorgon/internal/today/web"
	gorgonMiddleware "github.com/jusoaresg/gorgon/pkg/middleware"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

const basePath = "/api/v1/"

func NewServer(deps *app.Dependencies) *echo.Echo {
	e := echo.New()
	e.Use(middleware.Recover())
	e.Use(middleware.RequestLogger())
	InitializeRoutes(e, deps)
	return e
}

func InitializeRoutes(e *echo.Echo, deps *app.Dependencies) {
	logger := config.GetLogger().WithGroup("routes").With("name", "initializeRoutes")

	e.Renderer = views.NewTemplate()

	staticFS, err := fs.Sub(views.FrontStaticFS, "static")
	if err != nil {
		panic(fmt.Errorf("error loading static files"))
	}
	e.Group("/static", staticCacheHeaders(), staticGzip()).StaticFS("/", staticFS)
	e.FileFS("/favicon.ico", "brand/favicon.ico", staticFS)

	e.Use(protectBrowserRequests, gorgonMiddleware.AuthMiddleware(config.GetAppConfig))

	docs.SwaggerInfo.BasePath = basePath
	logger.Info("Initializing routes", slog.String("basePath", basePath))

	artwork.RegisterRoutes(e, deps.Artwork)

	showRouter.RegisterShowRoutes(e, deps.Show)
	logger.Debug("Show web routes initialized successfully")

	if deps.Show != nil {
		var histSvc = deps.History.Service
		var healthSvc = deps.Health.Service
		todayRouter.RegisterTodayRoutes(e, deps.DB, &deps.Show.AggregatorService, histSvc, healthSvc)
		logger.Debug("Today web routes initialized successfully")
	}

	episodeRouter.RegisterEpisodeRoutes(e, deps.Episode)
	logger.Debug("Show web routes initialized successfully")

	downloadsRouter.RegisterDownloadsRoutes(e, deps.Downloads)
	logger.Debug("Downloads web routes initialized successfully")

	if deps.Blacklist != nil {
		blacklistRouter.RegisterBlacklistRoutes(e, deps.Blacklist)
		logger.Debug("Blacklist web routes initialized successfully")
	}

	if deps.Backup != nil {
		backupRouter.RegisterBackupRoutes(e, deps.Backup)
		logger.Debug("Backup web routes initialized successfully")
	}

	if deps.Health != nil {
		healthRouter.RegisterHealthRoutes(e, deps.Health)
		logger.Debug("Health web routes initialized successfully")
	}

	historyRouter.RegisterHistoryRoutes(e, deps.History)
	logger.Debug("History web routes initialized successfully")

	logsRouter.RegisterLogsRoutes(e, config.GetLogManager(), config.LogsPath, config.GetAppLocation)
	logger.Debug("Logs web routes initialized successfully")

	v1 := e.Group(basePath)

	SetupTvMazeRouter(v1)
	logger.Debug("TvMaze route initialized successfully")

	SetupDatabaseRouter(v1, deps.Show, deps.Episode, deps.Season, deps.Indexer, deps.ShowAliases, deps.FilterProfile, deps.ShowSettings, deps.FilterSettings)
	logger.Debug("Database route initialized successfully")

	SetupBlacklistRouter(v1, deps.Blacklist)
	logger.Debug("Blacklist API route initialized successfully")

	SetupProwlarrRouter(v1)
	logger.Debug("Prowlarr route initialized successfully")

	SetupQbittorrentRouter(v1)
	logger.Debug("QBittorrent route initialized successfully")

	SetupWebsocketRouter(v1)
	logger.Debug("WebSocket route initialized successfully")

	SetupAppConfigRouter(v1, deps.AppConfig)
	logger.Debug("App Config route initialized successfully")

	SetupAuthRoutes(e, v1, deps.AppConfig)
	logger.Debug("Auth routes initialized successfully")

	SetupBackupRouter(v1, deps.Backup)
	logger.Debug("Backup API routes initialized successfully")

	SetupHealthRouter(v1, deps.Health)
	logger.Debug("Health API routes initialized successfully")

	SetupTelegramRouter(v1)
	logger.Debug("Telegram route initialized successfully")

	e.GET("/swagger.json", func(c echo.Context) error {
		return c.Blob(http.StatusOK, "application/json", docs.SwaggerJSON)
	})

	v1.GET("docs", func(c echo.Context) error {
		return c.Render(http.StatusOK, "docs.html", nil)
	})

	logger.Info("Routes initialized", slog.String("basePath", basePath))
}
