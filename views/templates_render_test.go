package views

import (
	"bytes"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	"github.com/jusoaresg/gorgon/internal/downloads/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	filterProfileModel "github.com/jusoaresg/gorgon/internal/filter_profile/model"
	filterSettingsModel "github.com/jusoaresg/gorgon/internal/filter_settings/model"
	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/pkg/schemas/dtos"
)

type renderData struct {
	Items            []service.DownloadItem
	OrphanedTorrents []schema.CheckTorrentResponse
	Summary          service.DownloadsSummary
	ErrorMessage     string
}

func TestRenderDownloadsPage(t *testing.T) {
	tmpl := NewTemplate()

	items := []service.DownloadItem{
		{
			Torrent: schema.CheckTorrentResponse{
				Name:      "My.Show.S01E01.1080p.WEB-DL",
				Hash:      "abc123",
				State:     "downloading",
				Category:  "gorgon",
				Progress:  0.42,
				Size:      734003200,
				Completed: 308281344,
				DlSpeed:   5242880,
				UpSpeed:   1048576,
				NumSeeds:  12,
				NumLeechs: 3,
				Eta:       98,
			},
			Episode: &service.EpisodeInfo{
				EpisodeID: 1,
				ShowID:    1,
				Name:      "Pilot",
				Season:    1,
				Number:    1,
				ShowName:  "Breaking Test",
				ShowImage: "https://example.com/img.jpg",
				InfoUrl:   "https://example.com/release/1",
			},
		},
		{
			Torrent: schema.CheckTorrentResponse{
				Name:     "Some.Other.Torrent",
				Hash:     "xyz",
				State:    "stalledDL",
				Category: "gorgon",
				Progress: 0.0,
				Eta:      -1,
			},
		},
		{
			Torrent: schema.CheckTorrentResponse{
				Name:      "My.Show.S01E02.1080p.WEB-DL",
				Hash:      "donehash",
				State:     "uploading",
				Category:  "gorgon",
				Progress:  1.0,
				Size:      500000000,
				Completed: 500000000,
			},
			Episode: &service.EpisodeInfo{
				EpisodeID: 2,
				ShowID:    1,
				Name:      "Second Episode",
				Season:    1,
				Number:    2,
				Tracking:  "snatched",
				ShowName:  "Breaking Test",
			},
		},
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "download-items", PageData{Data: renderData{Items: items}}); err != nil {
		t.Fatalf("failed to render download-items: %v", err)
	}

	out := buf.String()
	for _, want := range []string{
		"Breaking Test",
		"S01E01",
		"Pilot",
		"42%",
		"Downloading",
		"5.0 MB/s",
		"1.0 MB/s",
		"12 / 3",
		"1m 38s",
		"294.0 MB / 700.0 MB",
		"Some.Other.Torrent",
		"Stalled",
		"Waiting to Import",
		"100%",
		"hx-trigger=\"every 2s\"",
		"download-action-import",
		"title=\"Import Episode Now\"",
		"hx-post=\"/front/downloads/import\"",
		"hx-vals='{\"hash\": \"donehash\"}'",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered output missing %q\n---\n%s", want, out)
		}
	}
}

func TestRenderDownloadsImportButton(t *testing.T) {
	tmpl := NewTemplate()

	tests := []struct {
		name        string
		item        service.DownloadItem
		shouldExist bool
	}{
		{
			name: "renders when episode exists and state is waiting (uploading)",
			item: service.DownloadItem{
				Torrent: schema.CheckTorrentResponse{
					Hash:  "hash-waiting-uploading",
					State: "uploading",
				},
				Episode: &service.EpisodeInfo{
					EpisodeID: 10,
					ShowID:    1,
					Name:      "Importable Ep",
				},
			},
			shouldExist: true,
		},
		{
			name: "renders when episode exists and state is pausedUP",
			item: service.DownloadItem{
				Torrent: schema.CheckTorrentResponse{
					Hash:  "hash-waiting-pausedup",
					State: "pausedUP",
				},
				Episode: &service.EpisodeInfo{
					EpisodeID: 11,
					ShowID:    1,
					Name:      "Importable Ep 2",
				},
			},
			shouldExist: true,
		},
		{
			name: "does not render when torrent is still downloading",
			item: service.DownloadItem{
				Torrent: schema.CheckTorrentResponse{
					Hash:  "hash-downloading",
					State: "downloading",
				},
				Episode: &service.EpisodeInfo{
					EpisodeID: 12,
					ShowID:    1,
					Name:      "Active Ep",
				},
			},
			shouldExist: false,
		},
		{
			name: "does not render when state is waiting but episode is nil",
			item: service.DownloadItem{
				Torrent: schema.CheckTorrentResponse{
					Hash:  "hash-no-episode",
					State: "uploading",
				},
				Episode: nil,
			},
			shouldExist: false,
		},
		{
			name: "does not render when torrent is stalledDL",
			item: service.DownloadItem{
				Torrent: schema.CheckTorrentResponse{
					Hash:  "hash-stalled",
					State: "stalledDL",
				},
				Episode: &service.EpisodeInfo{
					EpisodeID: 13,
					ShowID:    1,
					Name:      "Stalled Ep",
				},
			},
			shouldExist: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tmpl.templates.ExecuteTemplate(&buf, "download-items", PageData{Data: renderData{Items: []service.DownloadItem{tc.item}}}); err != nil {
				t.Fatalf("failed to render download-items: %v", err)
			}
			out := buf.String()
			hasImportBtn := strings.Contains(out, "download-action-import") &&
				strings.Contains(out, "hx-post=\"/front/downloads/import\"") &&
				strings.Contains(out, tc.item.Torrent.Hash)

			if tc.shouldExist && !hasImportBtn {
				t.Errorf("expected import button to be rendered for state %q, but was not found in:\n%s", tc.item.Torrent.State, out)
			}
			if !tc.shouldExist && hasImportBtn {
				t.Errorf("expected import button NOT to be rendered for state %q (episode=%v), but found it in:\n%s", tc.item.Torrent.State, tc.item.Episode != nil, out)
			}
		})
	}
}

func TestRenderDownloadsEmpty(t *testing.T) {
	tmpl := NewTemplate()

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "download-items", PageData{Data: renderData{}}); err != nil {
		t.Fatalf("failed to render empty download-items: %v", err)
	}

	if !bytes.Contains(buf.Bytes(), []byte("The queue is still as stone")) {
		t.Errorf("expected empty state, got:\n%s", buf.String())
	}
	if bytes.Contains(buf.Bytes(), []byte("Orphaned Torrents")) {
		t.Errorf("should not render Orphaned Torrents section when empty")
	}
}

func TestRenderDownloadsOrphanedSection(t *testing.T) {
	tmpl := NewTemplate()

	orphans := []schema.CheckTorrentResponse{
		{
			Name:     "Old.Show.S01E01.1080p",
			Hash:     "orphanhash1",
			State:    "stalledUP",
			Category: "gorgon",
			Size:     1073741824,
			AddedOn:  1700000000,
		},
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "download-items", PageData{Data: renderData{OrphanedTorrents: orphans}}); err != nil {
		t.Fatalf("failed to render download-items with orphans: %v", err)
	}

	out := buf.String()
	for _, want := range []string{
		"Orphaned Torrents",
		"Clean All Orphaned",
		`hx-post="/front/downloads/orphans/clean"`,
		"hx-confirm=",
		"Old.Show.S01E01.1080p",
		"1.0 GB",
		"Completed",
		`data-hash="orphanhash1"`,
		"orphanha",
		`hx-vals='{"hash": "orphanhash1"}'`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered orphaned section missing %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "Waiting to Import") {
		t.Errorf("orphaned torrent should not render misleading 'Waiting to Import' label\n---\n%s", out)
	}
}

func TestRenderFilterSettings(t *testing.T) {
	tmpl := NewTemplate()

	profileID := int64(1)
	data := struct {
		FilterSettings filterSettingsModel.FilterSettings
		Profiles       []filterProfileModel.FilterProfile
	}{
		FilterSettings: filterSettingsModel.FilterSettings{
			DefaultFilterProfileID: &profileID,
			UseAliases:             true,
			OnlyLatin:              true,
		},
		Profiles: []filterProfileModel.FilterProfile{
			{ID: 1, Name: "HD"},
			{ID: 2, Name: "SD"},
		},
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "filterSettings", data); err != nil {
		t.Fatalf("failed to render filterSettings: %v", err)
	}

	for _, want := range []string{
		"Default Filter Profile",
		"HD",
		"SD",
		"Save Profile",
		"only_latin",
		"json-enc-custom",
		"parse-types",
		"empty-as-null",
		"checkbox-box",
		"Placeholder reference",
		"{season:00}",
		"{absolute}",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered output missing %q", want)
		}
	}
}

func TestRenderTelegramSettings(t *testing.T) {
	tmpl := NewTemplate()

	data := schemas.ConfigFile{
		TelegramBotApiKey:           "test-token-123",
		TelegramChatID:              "987654321",
		TelegramDailySummaryEnabled: true,
		TelegramDailySummaryTime:    "08:00",
		TelegramNotifyEmptySummary:  false,
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "telegramSettings", data); err != nil {
		t.Fatalf("failed to render telegramSettings: %v", err)
	}

	for _, want := range []string{
		"Telegram",
		"Bot API Token",
		"telegramBotApiKey",
		"test-token-123",
		"Chat ID",
		"telegramChatID",
		"987654321",
		"Auto-Detect",
		"/api/v1/telegram/detect-chat-id",
		"Daily Summary",
		"telegramDailySummaryEnabled",
		"telegramDailySummaryTime",
		"telegramNotifyEmptySummary",
		"Test Notification",
		"/summary",
		"/today",
		"Save Changes",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered output missing %q", want)
		}
	}
}

func TestRenderGorgonSettings(t *testing.T) {
	tmpl := NewTemplate()

	data := schemas.ConfigFile{
		ShowsFolder:               "/data/shows",
		DefaultShowInfoFolder:     "shows",
		QBittorrentDownloadFolder: "downloads",
		EpisodeNamingTemplate:     "{show} - S{season:02}E{episode:02} - {title}",
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "gorgonSettings", data); err != nil {
		t.Fatalf("failed to render gorgonSettings: %v", err)
	}

	for _, want := range []string{
		"Media & Library Paths",
		"showsFolder",
		"/data/shows",
		"qBittorrentDownloadFolder",
		"episodeNamingPreset",
		"episodeNamingTemplate",
		"episodeNamingPreview",
		"{show} - S{season:02}E{episode:02} - {title}",
		"Save Storage Paths",
		"Localization & Timezone",
		"timezone",
		"Save Timezone",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered gorgonSettings missing %q", want)
		}
	}

	for _, notWant := range []string{
		"System & Instance",
		"Automated Schedulers",
		"defaultShowInfoFolder",
	} {
		if bytes.Contains(buf.Bytes(), []byte(notWant)) {
			t.Errorf("rendered gorgonSettings should not contain %q", notWant)
		}
	}
}

func TestRenderTorrentSettings(t *testing.T) {
	tmpl := NewTemplate()

	data := schemas.ConfigFile{
		QBittorrentHost:           "http://localhost",
		QBittorrentPort:           "9191",
		QBittorrentUsername:       "admin",
		QBittorrentPassword:       "secretpassword",
		AutoCleanOrphanedTorrents: true,
		OrphanCleanupAgeHours:     48,
		AutoRemoveSeededTorrents:  true,
		SeedRatioLimit:            1.5,
		SeedTimeMinutes:           1440,
		LinkMode:                  "symlink",
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "torrentSettings", data); err != nil {
		t.Fatalf("failed to render torrentSettings: %v", err)
	}

	for _, want := range []string{
		"qBittorrent Client",
		"qbittorrentHost",
		"http://localhost",
		"qbittorrentPort",
		"9191",
		"qbittorrentUsername",
		"admin",
		"qbittorrentPassword",
		"secretpassword",
		"Save Client Settings",
		"Orphaned Torrents Cleanup",
		"auto_clean_orphaned_torrents",
		"orphan_cleanup_age_hours",
		"48",
		"Save Cleanup Settings",
		"Post-Import Seed Cleanup",
		"auto_remove_seeded_torrents",
		"seed_ratio_limit",
		"1.5",
		"seed_time_minutes",
		"1440",
		"deleteFiles=false",
		"Save Seed Cleanup Settings",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered torrentSettings missing %q", want)
		}
	}
}

func TestRenderProwlarrSettings(t *testing.T) {
	tmpl := NewTemplate()

	data := schemas.ConfigFile{
		ProwlarrHost:   "http://prowlarr",
		ProwlarrPort:   "9696",
		ProwlarrApiKey: "secret-api-key-123",
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "prowlarrSettings", data); err != nil {
		t.Fatalf("failed to render prowlarrSettings: %v", err)
	}

	for _, want := range []string{
		"Prowlarr Integration",
		"prowlarrHost",
		"http://prowlarr",
		"prowlarrPort",
		"9696",
		"prowlarrApiKey",
		"secret-api-key-123",
		"Save Prowlarr Settings",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered prowlarrSettings missing %q", want)
		}
	}
}

func TestRenderEditShowModal(t *testing.T) {
	tmpl := NewTemplate()

	profileID := int64(1)
	data := struct {
		Show           showModel.Show
		Profiles       []filterProfileModel.FilterProfile
		Settings       showSettingsModel.ShowSettings
		SearchPatterns []string
		SeasonMappings []showSeasonMappingsModel.ShowSeasonMapping
		Aliases        []showAliasModel.ShowAlias
	}{
		Show: showModel.Show{
			ID:   42,
			Name: "Dragon Ball",
		},
		Profiles: []filterProfileModel.FilterProfile{
			{ID: 1, Name: "HD"},
			{ID: 2, Name: "SD"},
		},
		Settings: showSettingsModel.ShowSettings{
			FilterProfileID: &profileID,
			UseAliases:      true,
			OnlyLatin:       true,
		},
		SearchPatterns: []string{
			"{alias} 4k",
			"{alias} 1080p",
		},
		SeasonMappings: []showSeasonMappingsModel.ShowSeasonMapping{
			{
				TVMazeSeason:        2,
				StartEpisode:        13,
				EndEpisode:          24,
				ReleaseSeason:       2,
				ReleasePart:         2,
				ReleaseStartEpisode: 1,
			},
		},
		Aliases: []showAliasModel.ShowAlias{
			{ID: 1, Alias: "DBZ", Source: "user"},
			{ID: 2, Alias: "ドラゴンボール", Source: "tvmaze"},
		},
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "edit-show-modal", data); err != nil {
		t.Fatalf("failed to render edit-show-modal: %v", err)
	}

	for _, want := range []string{
		"Edit Series",
		"Dragon Ball",
		"modal-content modal-lg",
		"modal-layout",
		"modal-sidebar",
		"modal-section-item",
		"data-section=\"filters\"",
		"data-show-id=\"42\"",
		"filter_profile_id",
		"use_aliases",
		"only_latin",
		"Search Patterns",
		"show-search-pattern-rows",
		"addShowSearchPatternRow",
		"data-section=\"mappings\"",
		"Season Mappings",
		"show-season-mapping-rows",
		"addShowSeasonMappingRow",
		"checkbox-box",
		"handleAliasAdded",
		"DBZ",
		"Delete",
		"ドラゴンボール",
		"synced",
		"Custom Aliases",
		"Delete Series",
		"Save Changes",
		"{alias} S{season:00}E{episode:00}",
		"{alias} 4k",
		"{alias} 1080p",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered output missing %q", want)
		}
	}
}

func TestRenderDownloadsFullLayout(t *testing.T) {
	tmpl := NewTemplate()

	var buf bytes.Buffer
	err := tmpl.templates.ExecuteTemplate(&buf, "layout", PageData{
		TemplateName: "downloads",
		Styles:       []string{"downloads.css"},
		Data: renderData{
			Items: []service.DownloadItem{
				{
					Torrent: schema.CheckTorrentResponse{
						Name:      "My.Show.S01E01.1080p.WEB-DL",
						Hash:      "abc123",
						State:     "downloading",
						Category:  "gorgon",
						Progress:  0.42,
						Size:      734003200,
						Completed: 308281344,
						DlSpeed:   5242880,
						NumSeeds:  12,
						NumLeechs: 3,
						Eta:       98,
					},
					Episode: &service.EpisodeInfo{
						EpisodeID: 1,
						ShowID:    1,
						Name:      "Pilot",
						Season:    1,
						Number:    1,
						ShowName:  "Breaking Test",
						ShowImage: "https://example.com/img.jpg",
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("failed to render full layout: %v", err)
	}

	for _, want := range []string{
		"href=\"/downloads\"",
		"class=\"sidebar-icon\"",
		"downloads.css",
		"Breaking Test",
		"S01E01",
		"42%",
		"hx-trigger=\"every 2s\"",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered layout missing %q", want)
		}
	}
}

// logsDataTest mirrors internal/logs/web.LogsPageData (cannot be imported here as
// the web package already imports views).
type logsDataTest struct {
	Entries             []logsEntryTest
	Level               string
	Component           string
	Search              string
	Range               string
	ShowID              int64
	EpisodeID           int64
	TraceID             string
	PageSize            int
	TotalEntries        int
	HasMore             bool
	NextBeforeID        int64
	Components          []string
	TotalStored         int64
	DBSize              string
	WarnLast24h         int64
	ErrorLast24h        int64
	RetentionDays       int
	RetentionRows       int
	LegacyCount         int
	LegacySize          string
	ActiveLevel         string
	LevelExpiresSeconds int
}

func (d logsDataTest) BaseQuery(view string) string {
	v := url.Values{}
	if view != "" {
		v.Set("view", view)
	}
	if d.Level != "" {
		v.Set("level", d.Level)
	}
	if d.Component != "" {
		v.Set("component", d.Component)
	}
	if d.Search != "" {
		v.Set("search", d.Search)
	}
	if d.Range != "" {
		v.Set("range", d.Range)
	}
	return v.Encode()
}

func (d logsDataTest) LoadMoreURL() string {
	q := d.BaseQuery("log-more")
	if q != "" {
		q += "&"
	}
	return "/logs?" + q + "before_id=" + strconv.FormatInt(d.NextBeforeID, 10) + "&pageSize=" + strconv.Itoa(d.PageSize)
}

func (d logsDataTest) StreamURL() string {
	q := d.BaseQuery("")
	if q == "" {
		return "/logs/stream"
	}
	return "/logs/stream?" + q
}

func (d logsDataTest) ExportURL(format string) string {
	q := d.BaseQuery("")
	if q != "" {
		q += "&"
	}
	return "/logs/export?" + q + "format=" + url.QueryEscape(format)
}

type logsEntryTest struct {
	Time      string
	Level     string
	Component string
	Message   string
	Context   string
	TraceID   string
}

func TestRenderLogEntriesInfiniteScroll(t *testing.T) {
	tmpl := NewTemplate()

	data := logsDataTest{
		Entries: []logsEntryTest{
			{Time: "2026-08-23 10:00:00", Level: "INFO", Component: "scheduler", Message: "older"},
			{Time: "2026-08-23 11:00:00", Level: "ERROR", Component: "prowlarr", Message: "newer", Context: `{"key":"value"}`},
		},
		PageSize:     100,
		TotalEntries: 250,
		HasMore:      true,
		NextBeforeID: 42,
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "log-entries", PageData{Data: data}); err != nil {
		t.Fatalf("failed to render log-entries: %v", err)
	}

	out := buf.String()
	for _, want := range []string{
		"logs-load-more",
		"data-next-url=",
		"before_id=42",
		"scheduler",
		"prowlarr",
	} {
		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("rendered log-entries missing %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "every 5s") {
		t.Error("log-entries should not use 5s HTMX polling (uses SSE live tail instead)")
	}
}

func TestRenderLogsFullPage(t *testing.T) {
	tmpl := NewTemplate()

	data := logsDataTest{
		Entries:       []logsEntryTest{{Time: "2026-08-23 10:00:00", Level: "INFO", Component: "cron", Message: "ok"}},
		Components:    []string{"cron", "scheduler"},
		PageSize:      100,
		TotalEntries:  1,
		TotalStored:   1,
		DBSize:        "64.0 KB",
		RetentionDays: 14,
		RetentionRows: 150000,
		LegacyCount:   3,
		LegacySize:    "150.0 MB",
		ActiveLevel:   "INFO",
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "logs", PageData{Data: data}); err != nil {
		t.Fatalf("failed to render logs page: %v", err)
	}

	out := buf.String()
	for _, want := range []string{
		`data-stream-url="/logs/stream"`,
		"legacy-logs-banner",
		"150.0 MB",
		"runtime-level-select",
		"/logs/export?format=jsonl",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered logs page missing %q", want)
		}
	}
}

func TestRenderShowSeasonContainer_DownloadedKeepsInteractiveSearch(t *testing.T) {
	tmpl := NewTemplate()

	data := struct {
		Season   seasonModel.Season
		Episodes []episodeModel.Episode
		Torrents map[int64]episodeTorrentModel.EpisodeTorrent
	}{
		Season: seasonModel.Season{ID: 1, Number: 1},
		Episodes: []episodeModel.Episode{
			{ID: 10, Season: 1, Number: 1, Name: "Pilot", Tracking: episodeModel.TrackingDownloaded},
		},
		Torrents: map[int64]episodeTorrentModel.EpisodeTorrent{
			10: {EpisodeId: 10, InfoUrl: "https://indexer.example/10"},
		},
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "show-season-container", data); err != nil {
		t.Fatalf("failed to render show-season-container: %v", err)
	}
	out := buf.String()

	// Automatic search stays hidden for downloaded episodes
	if !strings.Contains(out, `id="automatic-search-10"`) || !strings.Contains(out, `style="display: none"`) {
		t.Errorf("expected automatic search button to remain hidden for downloaded episode, got:\n%s", out)
	}

	// Interactive search button must remain visible (no js-search-actions class and no display: none)
	if !strings.Contains(out, `class="btn-icon-sm btn-interactive"`) {
		t.Errorf("expected interactive search button without js-search-actions class, got:\n%s", out)
	}
	if strings.Contains(out, `class="btn-icon-sm js-search-actions btn-interactive"`) {
		t.Errorf("interactive search button must not have js-search-actions class")
	}
}

func TestRenderDownloadsOrphanImportButtonVisibility(t *testing.T) {
	tmpl := NewTemplate()

	orphans := []schema.CheckTorrentResponse{
		{
			Name:     "Completed.Show.S01E01.1080p",
			Hash:     "completedhash",
			State:    "stalledUP",
			Category: "gorgon",
			Progress: 1.0,
		},
		{
			Name:     "Downloading.Show.S01E02.1080p",
			Hash:     "dlhash",
			State:    "downloading",
			Category: "gorgon",
			Progress: 0.4,
		},
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "download-items", PageData{Data: renderData{OrphanedTorrents: orphans}}); err != nil {
		t.Fatalf("failed to render download-items: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, `hx-get="/front/downloads/orphans/completedhash/modal/import"`) {
		t.Errorf("expected Import / Link button for completed orphan, got:\n%s", out)
	}
	if strings.Contains(out, `hx-get="/front/downloads/orphans/dlhash/modal/import"`) {
		t.Errorf("did not expect Import / Link button for still-downloading orphan, got:\n%s", out)
	}
}

func TestRenderOrphanImportModal(t *testing.T) {
	tmpl := NewTemplate()

	data := struct {
		Hash               string
		TorrentName        string
		Files              []epContentModel.EpisodeContent
		Shows              []showModel.Show
		SuggestedShowID    int64
		Episodes           []episodeModel.Episode
		SuggestedEpisodeID int64
		ErrorMessage       string
	}{
		Hash:        "abc123def456",
		TorrentName: "Fallout.S01E01.1080p.WEB-DL",
		Files: []epContentModel.EpisodeContent{
			{Name: "Fallout.S01E01.1080p.mkv", Size: 1073741824},
		},
		Shows: []showModel.Show{
			{ID: 1, Name: "Breaking Bad"},
			{ID: 2, Name: "Fallout"},
		},
		SuggestedShowID: 2,
		Episodes: []episodeModel.Episode{
			{ID: 10, Season: 1, Number: 1, Name: "The End", Tracking: episodeModel.TrackingWanted},
			{ID: 11, Season: 1, Number: 2, Name: "The Target", Tracking: episodeModel.TrackingWanted},
		},
		SuggestedEpisodeID: 10,
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "orphan-import-modal", data); err != nil {
		t.Fatalf("failed to render orphan-import-modal: %v", err)
	}
	out := buf.String()

	for _, want := range []string{
		"Manual Import",
		"Fallout.S01E01.1080p.WEB-DL",
		"Fallout.S01E01.1080p.mkv",
		"1.0 GB",
		`hx-post="/front/downloads/orphans/import"`,
		`hx-get="/front/downloads/orphans/episodes"`,
		`<option value="2" selected>Fallout</option>`,
		`<option value="10" selected>S01E01 — The End</option>`,
		"Import &amp; Link",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered orphan-import-modal missing %q\n---\n%s", want, out)
		}
	}
}

func TestRenderShowPageScanLibraryButton(t *testing.T) {
	tmpl := NewTemplate()

	data := struct {
		Show        showModel.Show
		Seasons     []seasonModel.Season
		Episodes    []episodeModel.Episode
		ShowAliases []showAliasModel.ShowAlias
		Torrents    map[int64]episodeTorrentModel.EpisodeTorrent
		Settings    showSettingsModel.ShowSettings
	}{
		Show:     showModel.Show{ID: 7, Name: "Severance", Status: "Running"},
		Settings: showSettingsModel.ShowSettings{ShowType: showSettingsModel.ShowTypeStandard},
	}

	var buf bytes.Buffer
	if err := tmpl.templates.ExecuteTemplate(&buf, "show", PageData{Data: data}); err != nil {
		t.Fatalf("failed to render show: %v", err)
	}
	out := buf.String()

	for _, want := range []string{
		`hx-post="/front/shows/7/scan"`,
		"Scan Library",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered show page missing %q", want)
		}
	}
}

func TestRenderAddShowConfig(t *testing.T) {
	tmpl := NewTemplate()
	defaultProfileID := int64(2)

	type addShowConfigViewData struct {
		Show                   *dtos.ShowDto
		Network                string
		ShowPath               string
		HasDiskInfo            bool
		DiskFreeBytes          uint64
		Profiles               []filterProfileModel.FilterProfile
		DefaultFilterProfileID *int64
	}

	t.Run("renders real network, path, disk space and profile selector", func(t *testing.T) {
		data := addShowConfigViewData{
			Show: &dtos.ShowDto{
				TvMazeID:  169,
				Name:      "Breaking Bad",
				Status:    "Ended",
				Premiered: "2008-01-20",
				Language:  "English",
			},
			Network:       "AMC",
			ShowPath:      "/media/shows/Breaking Bad",
			HasDiskInfo:   true,
			DiskFreeBytes: 500 * 1024 * 1024 * 1024,
			Profiles: []filterProfileModel.FilterProfile{
				{ID: 1, Name: "Anime"},
				{ID: 2, Name: "Standard HD"},
			},
			DefaultFilterProfileID: &defaultProfileID,
		}

		var buf bytes.Buffer
		if err := tmpl.templates.ExecuteTemplate(&buf, "add-show-config", PageData{Data: data}); err != nil {
			t.Fatalf("failed to render add-show-config: %v", err)
		}
		out := buf.String()

		for _, want := range []string{
			"Breaking Bad",
			"AMC",
			"/media/shows/Breaking Bad",
			"500.0 GB free",
			`name="filter_profile_id"`,
			"Standard HD (Default)",
			"Anime",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("rendered add-show-config missing %q\n---\n%s", want, out)
			}
		}

		for _, notWant := range []string{
			"HBO",
			"/data/media/tv",
			"/data/media/anime",
			"1.2 TB Free",
			"HD 1080p",
			`name="root_folder"`,
		} {
			if strings.Contains(out, notWant) {
				t.Errorf("rendered add-show-config should not contain fake text %q", notWant)
			}
		}
	})

	t.Run("hides network, disk space and profile selector when absent", func(t *testing.T) {
		data := addShowConfigViewData{
			Show: &dtos.ShowDto{
				TvMazeID: 999,
				Name:     "Unknown Show",
				Status:   "In Development",
			},
		}

		var buf bytes.Buffer
		if err := tmpl.templates.ExecuteTemplate(&buf, "add-show-config", PageData{Data: data}); err != nil {
			t.Fatalf("failed to render add-show-config: %v", err)
		}
		out := buf.String()

		if !strings.Contains(out, "No library folder set yet.") {
			t.Errorf("expected empty destination hint when ShowPath is empty")
		}
		for _, notWant := range []string{
			`<span class="label">Network</span>`,
			`class="storage-info"`,
			`name="filter_profile_id"`,
			"HBO",
			"HD 1080p",
		} {
			if strings.Contains(out, notWant) {
				t.Errorf("rendered add-show-config should not contain %q", notWant)
			}
		}
	})
}
