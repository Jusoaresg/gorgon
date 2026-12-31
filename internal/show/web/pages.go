package web

import (
	"log/slog"
	"math"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/config"
	tvMazeService "github.com/jusoaresg/gorgon/external/tvmaze/service"
	"github.com/jusoaresg/gorgon/internal/backup"
	blacklistModel "github.com/jusoaresg/gorgon/internal/blacklist/model"
	blacklistRepository "github.com/jusoaresg/gorgon/internal/blacklist/repository"
	filterProfileModel "github.com/jusoaresg/gorgon/internal/filter_profile/model"
	filterProfileRepository "github.com/jusoaresg/gorgon/internal/filter_profile/repository"
	filterSettingsModel "github.com/jusoaresg/gorgon/internal/filter_settings/model"
	filterSettingsRepository "github.com/jusoaresg/gorgon/internal/filter_settings/repository"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/internal/show/service"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/views"
	"github.com/labstack/echo/v4"
)

type ShowsGrid struct {
	Shows   []service.AggregatedShow
	Filters struct {
		Search string
		Status string
		Sort   string
	}
}

type ShowsGridData struct {
	Data ShowsGrid
}

func (h *Handler) ShowsRoute(c echo.Context) error {
	savedSort, savedStatus := GetShowsPreferences(h.DB)

	hasSortParam := c.QueryParams().Has("sort")
	hasStatusParam := c.QueryParams().Has("status")

	sort := savedSort
	if hasSortParam {
		paramSort := c.QueryParam("sort")
		if isValidSort(paramSort) {
			sort = paramSort
		}
	}

	status := savedStatus
	if hasStatusParam {
		paramStatus := c.QueryParam("status")
		if isValidStatus(paramStatus) {
			status = normalizeStatus(paramStatus)
		}
	}

	if (hasSortParam || hasStatusParam) && (sort != savedSort || status != savedStatus) {
		_ = SaveShowsPreferences(h.DB, sort, status)
	}

	search := c.QueryParam("search")

	shows, err := h.AggregatorService.ListFullShowsFiltered(search, status)
	if err != nil {
		return err
	}
	showsGrid := ShowsGrid{
		Shows: shows,
		Filters: struct {
			Search string
			Status string
			Sort   string
		}{
			Search: search,
			Status: status,
			Sort:   sort,
		},
	}

	SortShows(shows, sort)

	return views.Render(c, views.View{
		Layout:    "layout",
		Default:   "shows",
		Templates: map[string]string{"grid": "shows-grid-htmx"},
		Data:      showsGrid,
		Styles:    []string{"shows.css"},
	})
}

func (h *Handler) ShowRoute(c echo.Context) error {
	showId, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return err
	}

	show, err := h.AggregatorService.GetShowWithRelationsById(showId)
	if err != nil {
		return err
	}

	return views.Render(c, views.View{
		Layout:  "layout",
		Default: "show",
		Data:    show,
		Styles:  []string{"show.css"},
	})
}

func (h *Handler) AddShowRoute(c echo.Context) error {
	return views.Render(c, views.View{
		Layout:  "layout",
		Default: "add-show",
		Data:    nil,
		Styles:  []string{"add-show.css"},
	})
}

func (h *Handler) AddShowConfigRoute(c echo.Context) error {
	id, err := strconv.ParseInt(c.Param("tvmaze-id"), 10, 64)
	if err != nil {
		return err
	}

	show, err := h.TvMazeService.ReuseRecent().SearchByTvMazeId(id)
	if err != nil {
		config.GetLogger().Error("Failed to load show from TVMaze", slog.String("error", err.Error()))
		return views.Render(c, views.View{
			Layout:  "layout",
			Default: "add-show",
			Data:    map[string]any{"Error": tvMazeService.UserMessage(err, "This show could not be loaded. Try again in a few minutes.")},
			Styles:  []string{"add-show.css"},
		})
	}

	return views.Render(c, views.View{
		Layout:  "layout",
		Default: "add-show-config",
		Data:    h.buildAddShowConfigData(show),
		Styles:  []string{"add-show-config.css"},
	})
}

func computeWeekStart(weekParam string, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	now := time.Now().In(loc)
	if weekParam != "" {
		parsed, err := time.ParseInLocation("2006-01-02", weekParam, loc)
		if err == nil {
			return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, loc)
		}
	}
	return mondayOfWeek(now, loc)
}

func mondayOfWeek(now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	nowInLoc := now.In(loc)
	daysSinceMonday := int(nowInLoc.Weekday()+6) % 7
	monday := nowInLoc.AddDate(0, 0, -daysSinceMonday)
	return time.Date(monday.Year(), monday.Month(), monday.Day(), 0, 0, 0, 0, loc)
}

func (h *Handler) computeCalendarData(weekParam string) (CalendarData, error) {
	loc := config.GetAppLocation()
	weekStart := computeWeekStart(weekParam, loc)
	weekEnd := weekStart.AddDate(0, 0, 7)
	today := time.Now().In(loc).Format("2006-01-02")

	var episodes []CalendarEpisode
	err := h.DB.Select(&episodes, `
		SELECT e.id, e.show_id, e.name, e.number, e.season, e.airstamp, e.tracking,
		       s.name AS show_name, s.image_medium AS show_image, s.status AS show_status
		FROM episodes e
		JOIN shows s ON e.show_id = s.id
		WHERE e.airstamp >= ? AND e.airstamp < ?
		ORDER BY e.airstamp ASC
	`, weekStart.Unix(), weekEnd.Unix())
	if err != nil {
		return CalendarData{}, err
	}

	days := make([]CalendarDay, 7)
	for i := range 7 {
		day := weekStart.AddDate(0, 0, i)
		days[i] = CalendarDay{
			Date:        day.Format("2006-01-02"),
			DayName:     day.Format("Monday"),
			DisplayDate: day.Format("2 Jan"),
			IsPast:      day.Format("2006-01-02") < today,
			NowIndex:    -1,
			Episodes:    []CalendarEpisode{},
		}
	}

	now := time.Now().Unix()
	for _, ep := range episodes {
		ep.Aired = ep.AirStamp > 0 && ep.AirStamp <= now
		t := time.Unix(ep.AirStamp, 0).In(loc)
		epDay := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		dayIdx := int(math.Round(epDay.Sub(weekStart).Hours() / 24.0))
		if dayIdx >= 0 && dayIdx < 7 {
			days[dayIdx].Episodes = append(days[dayIdx].Episodes, ep)
		}
	}

	for i := range days {
		if days[i].Date == today {
			days[i].NowIndex = nowLineIndex(days[i].Episodes)
		}
	}

	currentWeekStart := computeWeekStart("", loc)
	isCurrentWeek := weekStart.Equal(currentWeekStart)

	return CalendarData{
		Days:          days,
		WeekStart:     weekStart.Format("Jan 2"),
		WeekEnd:       weekEnd.AddDate(0, 0, -1).Format("Jan 2, 2006"),
		PrevWeek:      weekStart.AddDate(0, 0, -7).Format("2006-01-02"),
		NextWeek:      weekStart.AddDate(0, 0, 7).Format("2006-01-02"),
		Today:         today,
		IsCurrentWeek: isCurrentWeek,
	}, nil
}

func (h *Handler) CalendarRoute(c echo.Context) error {
	data, err := h.computeCalendarData(c.QueryParam("week"))
	if err != nil {
		return err
	}

	return views.Render(c, views.View{
		Layout:    "layout",
		Default:   "calendar",
		Templates: map[string]string{"week": "calendar-week"},
		Data:      data,
		Styles:    []string{"calendar.css"},
	})
}

func (h *Handler) CalendarWeekHTMX(c echo.Context) error {
	data, err := h.computeCalendarData(c.QueryParam("week"))
	if err != nil {
		return err
	}

	return c.Render(200, "calendar-week", views.PageData{Data: data})
}

type SettingType int

const (
	GorgonSettings SettingType = iota
	ProwlarrSettings
	TorrentSettings
	TelegramSettings
	FilterSettings
	BlacklistSettings
	SecuritySettings
	BackupSettings
)

var SettingTypes = map[string]SettingType{
	"gorgon":    GorgonSettings,
	"prowlarr":  ProwlarrSettings,
	"torrent":   TorrentSettings,
	"telegram":  TelegramSettings,
	"filter":    FilterSettings,
	"blacklist": BlacklistSettings,
	"security":  SecuritySettings,
	"backup":    BackupSettings,
}

type SettingsData struct {
	Type       SettingType
	TypeString string
	Settings   any
}

type FilterSettingsData struct {
	FilterSettings filterSettingsModel.FilterSettings
	Profiles       []filterProfileModel.FilterProfile
}

type BlacklistSettingsData struct {
	Entries        []blacklistModel.BlacklistEntryView
	Shows          []showModel.Show
	ShowID         int64
	Search         string
	IncludeExpired bool
}

type BackupSettingsData struct {
	Backups   []backup.BackupInfo
	BackupDir string
	Config    schemas.ConfigFile
	Message   string
	Error     string
}

func (h *Handler) SettingsRoute(c echo.Context) error {
	return c.Redirect(http.StatusSeeOther, "/settings/gorgon")
}

func (h *Handler) SettingsTypeRoute(c echo.Context) error {
	settingsType := c.Param("type")

	settingType, ok := SettingTypes[settingsType]
	if !ok {
		settingType = GorgonSettings
		settingsType = "gorgon"
	}

	var settings any
	if settingType == FilterSettings {
		settingsRepo := filterSettingsRepository.NewFilterSettingsRepository(h.DB)
		filterSettings, err := settingsRepo.Get()
		if err != nil {
			return err
		}

		profileRepo := filterProfileRepository.NewFilterProfileRepository(h.DB)
		profiles, err := profileRepo.List()
		if err != nil {
			return err
		}

		settings = FilterSettingsData{
			FilterSettings: filterSettings,
			Profiles:       profiles,
		}
	} else if settingType == BlacklistSettings {
		blRepo := blacklistRepository.NewBlacklistRepository(h.DB)
		entries, err := blRepo.ListAll(blacklistModel.BlacklistFilter{}, time.Now().Unix())
		if err != nil {
			return err
		}
		sRepo := showRepository.NewShowRepository(h.DB)
		shows, err := sRepo.List()
		if err != nil {
			return err
		}
		settings = BlacklistSettingsData{
			Entries: entries,
			Shows:   shows,
		}
	} else if settingType == BackupSettings {
		backupDir := filepath.Join(config.ConfigFolder, "backups")
		backupSvc := backup.NewService(h.DB, backupDir, config.GetLogger())
		backups, _ := backupSvc.ListBackups()
		cfg, _ := config.LoadConfig()
		var cfgVal schemas.ConfigFile
		if cfg != nil {
			cfgVal = *cfg
		}
		settings = BackupSettingsData{
			Backups:   backups,
			BackupDir: backupDir,
			Config:    cfgVal,
		}
	} else {
		cfg, err := config.LoadConfig()
		if err != nil {
			return views.Render(c, views.View{
				Layout:  "layout",
				Default: "settings",
				Data:    nil,
				Styles:  []string{"settings.css"},
			})
		}
		settings = cfg
	}

	return views.Render(c, views.View{
		Layout:  "layout",
		Default: "settings",
		Data: SettingsData{
			Type:       settingType,
			TypeString: strings.Join([]string{settingsType, "Settings"}, ""),
			Settings:   settings,
		},
		Styles: []string{"settings.css"},
	})
}

// INFO: Helpers
func SortShows(shows []service.AggregatedShow, sortBy string) {
	switch sortBy {
	case "name":
		sort.Slice(shows, func(i, j int) bool {
			return shows[i].Show.Name < shows[j].Show.Name
		})
	case "next":
		sort.Slice(shows, func(i, j int) bool {
			return nextEpisodeTime(shows[i]) < nextEpisodeTime(shows[j])
		})
	case "added":
		sort.Slice(shows, func(i, j int) bool {
			return shows[i].Show.Updated < shows[j].Show.Updated
		})
	}
}

func nextEpisodeTime(show service.AggregatedShow) int64 {
	var next int64 = 1<<63 - 1 // maior int64 possível
	now := time.Now().Unix()

	for _, ep := range show.Episodes {
		if ep.AirStamp > now && ep.AirStamp < next {
			next = ep.AirStamp
		}
	}
	return next
}
