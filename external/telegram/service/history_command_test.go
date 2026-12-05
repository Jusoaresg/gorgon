package service

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/external/telegram/schema"
	historyModel "github.com/jusoaresg/gorgon/internal/history/model"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	apiService "github.com/jusoaresg/gorgon/pkg/services"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultBotCommands_IncludesHistory(t *testing.T) {
	cmds := DefaultBotCommands()
	found := false
	for _, c := range cmds {
		if c.Command == "history" {
			found = true
			assert.NotEmpty(t, c.Description)
			break
		}
	}
	assert.True(t, found, "DefaultBotCommands should register /history for Telegram autocomplete")
}

func TestParseHistoryCommandArgs(t *testing.T) {
	tests := []struct {
		rawArg    string
		wantType  string
		wantLabel string
		wantLimit int
	}{
		{"", "", "", 10},
		{"failed", historyModel.EventImportFailed, "Failed", 10},
		{"upgrades", historyModel.EventUpgraded, "Upgrades", 10},
		{"15", "", "", 15},
		{"failed 5", historyModel.EventImportFailed, "Failed", 5},
		{"50 blacklisted", historyModel.EventBlacklisted, "Blacklisted", 25},
		{"deleted 3", historyModel.EventDeleted, "Deleted", 3},
		{"snatched", historyModel.EventSnatched, "Snatched", 10},
		{"imported", historyModel.EventImported, "Imported", 10},
	}

	for _, tt := range tests {
		t.Run(tt.rawArg, func(t *testing.T) {
			gotType, gotLabel, gotLimit := ParseHistoryCommandArgs(tt.rawArg)
			assert.Equal(t, tt.wantType, gotType)
			assert.Equal(t, tt.wantLabel, gotLabel)
			assert.Equal(t, tt.wantLimit, gotLimit)
		})
	}
}

func TestGenerateHistoryText_AndBotCommand(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	histSvc := historyService.NewHistoryService(db, nil)

	histSvc.SetNowFunc(func() time.Time { return now.Add(-20 * time.Minute) })
	_, err := histSvc.RecordUpgraded(1, 10, "Severance", 2, 1, "Old.720p", "Severance.S02E01.2160p", "hash1", "Nyaa", "symlink", 100, 220)
	require.NoError(t, err)

	histSvc.SetNowFunc(func() time.Time { return now.Add(-5 * time.Minute) })
	_, err = histSvc.RecordImportFailed(2, 20, "Dandadan", 1, 4, "[SubsPlease] Dandadan - 04", "hash2", "Nyaa", "file name too long")
	require.NoError(t, err)
	histSvc.SetNowFunc(func() time.Time { return now.Add(-3 * time.Minute) })
	_, err = histSvc.RecordImportFailed(2, 20, "Dandadan", 1, 4, "[SubsPlease] Dandadan - 04", "hash2", "Nyaa", "file name too long")
	require.NoError(t, err)

	// /history (all)
	allText := GenerateHistoryText(db, "", now)
	assert.Contains(t, allText, "Activity History")
	assert.Contains(t, allText, "Dandadan")
	assert.Contains(t, allText, "S01E04")
	assert.Contains(t, allText, "(×2)")
	assert.Contains(t, allText, "file name too long")
	assert.Contains(t, allText, "Severance")
	assert.Contains(t, allText, "S02E01")
	assert.Contains(t, allText, "Score 100 → 220")

	// /history failed
	failedText := GenerateHistoryText(db, "failed", now)
	assert.Contains(t, failedText, "Activity History — Failed")
	assert.Contains(t, failedText, "Dandadan")
	assert.Contains(t, failedText, "file name too long")
	assert.NotContains(t, failedText, "Severance")

	// /history upgrades
	upgText := GenerateHistoryText(db, "upgrades", now)
	assert.Contains(t, upgText, "Activity History — Upgrades")
	assert.Contains(t, upgText, "Severance")
	assert.NotContains(t, upgText, "Dandadan")

	// End-to-end handleBotCommand dispatch for "/history failed"
	var sent schema.SendMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := &TelegramService{
		ApiService: apiService.NewAPIService(server.URL+"/", logger),
		Logger:     logger,
	}

	handleBotCommand(client, "test-token", "12345", "/history failed", db, nil, logger)
	assert.Equal(t, "12345", sent.ChatID)
	assert.Contains(t, sent.Text, "Activity History — Failed")
	assert.Contains(t, sent.Text, "file name too long")
	assert.NotNil(t, sent.ReplyMarkup)
}
