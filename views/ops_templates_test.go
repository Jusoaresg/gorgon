package views

import (
	"bytes"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/backup"
	blacklistModel "github.com/jusoaresg/gorgon/internal/blacklist/model"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderOpsTemplates(t *testing.T) {
	tmpl := NewTemplate()

	t.Run("blacklistSettings", func(t *testing.T) {
		season, epNum := 2, 1
		future := time.Now().Add(4 * time.Hour).Unix()
		data := struct {
			Entries        []blacklistModel.BlacklistEntryView
			Shows          []showModel.Show
			ShowID         int64
			Search         string
			IncludeExpired bool
		}{
			Entries: []blacklistModel.BlacklistEntryView{
				{
					ID:            10,
					ShowID:        1,
					ShowName:      "Severance",
					EpisodeSeason: &season,
					EpisodeNumber: &epNum,
					InfoHash:      "ABCDEF1234567890",
					ReleaseTitle:  "Severance.S02E01.1080p",
					Indexer:       "1337x",
					Reason:        "stalledDL",
					CreatedAt:     time.Now().Unix(),
					ExpiresAt:     &future,
				},
			},
			Shows: []showModel.Show{{ID: 1, Name: "Severance"}},
		}

		var buf bytes.Buffer
		require.NoError(t, tmpl.templates.ExecuteTemplate(&buf, "blacklistSettings", data))
		out := buf.String()
		assert.Contains(t, out, "Release Blacklist")
		assert.Contains(t, out, "Severance.S02E01.1080p")
		assert.Contains(t, out, "S02E01")
		assert.Contains(t, out, "ABCDEF12")
		assert.Contains(t, out, "stalledDL")
		assert.Contains(t, out, "Clear Expired")
	})

	t.Run("login", func(t *testing.T) {
		var buf bytes.Buffer
		require.NoError(t, tmpl.templates.ExecuteTemplate(&buf, "login", struct {
			Error string
			Next  string
		}{Error: "Invalid username or password", Next: "/shows"}))
		out := buf.String()
		assert.Contains(t, out, "Sign In")
		assert.Contains(t, out, "Invalid username or password")
		assert.Contains(t, out, `action="/login"`)
	})

	t.Run("securitySettings", func(t *testing.T) {
		cfg := schemas.ConfigFile{
			AuthEnabled:      true,
			AuthUsername:     "admin",
			AuthPasswordHash: "$2a$10$hash",
			AuthApiKey:       "test-api-key-abc",
			AuthPublicHealth: true,
		}
		var buf bytes.Buffer
		require.NoError(t, tmpl.templates.ExecuteTemplate(&buf, "securitySettings", cfg))
		out := buf.String()
		assert.Contains(t, out, "Enable authentication")
		assert.Contains(t, out, "Password configured")
		assert.Contains(t, out, "test-api-key-abc")
		assert.Contains(t, out, "Rotate API Key")
	})

	t.Run("backupSettings", func(t *testing.T) {
		data := struct {
			Backups   []backup.BackupInfo
			BackupDir string
			Config    schemas.ConfigFile
			Message   string
			Error     string
		}{
			Backups: []backup.BackupInfo{
				{Filename: "gorgon-manual-20261205-180000.db", SizeBytes: 204800, CreatedAt: time.Now().Unix()},
			},
			BackupDir: "/configs/backups",
			Config: schemas.ConfigFile{
				AutoBackupEnabled:       true,
				AutoBackupIntervalHours: 24,
				AutoBackupRetention:     7,
			},
		}
		var buf bytes.Buffer
		require.NoError(t, tmpl.templates.ExecuteTemplate(&buf, "backupSettings", data))
		out := buf.String()
		assert.Contains(t, out, "Download Backup")
		assert.Contains(t, out, "gorgon-manual-20261205-180000.db")
		assert.Contains(t, out, "Scheduled Backups")
	})

	t.Run("system and sidebar-health-indicator", func(t *testing.T) {
		healthData := struct {
			OverallStatus   string
			CheckedAt       int64
			Services        []any
			Disks           []any
			Workers         []any
			Alerts          []any
			SnatchedStuck   int
			OrphanCount     int
			ActiveBlacklist int
		}{
			OverallStatus:   "degraded",
			CheckedAt:       time.Now().Unix(),
			SnatchedStuck:   2,
			OrphanCount:     12,
			ActiveBlacklist: 5,
		}

		var buf bytes.Buffer
		require.NoError(t, tmpl.templates.ExecuteTemplate(&buf, "system", PageData{Data: healthData}))
		assert.Contains(t, buf.String(), "System Health")
		assert.Contains(t, buf.String(), "System Degraded")

		buf.Reset()
		require.NoError(t, tmpl.templates.ExecuteTemplate(&buf, "sidebar-health-indicator", PageData{Data: healthData}))
		assert.Contains(t, buf.String(), "system-status-dot degraded")
		assert.Contains(t, buf.String(), "System Degraded")
	})
}
