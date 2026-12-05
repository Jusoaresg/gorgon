package service

import (
	"testing"
	"time"

	"github.com/jusoaresg/gorgon/internal/history/model"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHistoryService_RecordAllEventTypesAndFilter(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	svc := NewHistoryService(db, nil)
	baseTime := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	step := 0
	svc.SetNowFunc(func() time.Time {
		step++
		return baseTime.Add(time.Duration(step) * time.Minute)
	})

	_, err := svc.RecordSnatched(1, 101, "Severance", 2, 1, "Severance.S02E01.1080p.WEB-DL", "aaaa1111bbbb2222", "Nyaa", 120, false)
	require.NoError(t, err)

	_, err = svc.RecordImported(1, 101, "Severance", 2, 1, "Severance.S02E01.1080p.WEB-DL", "aaaa1111bbbb2222", "Nyaa", "hardlink", 120)
	require.NoError(t, err)

	_, err = svc.RecordUpgraded(1, 101, "Severance", 2, 1, "Severance.S02E01.720p", "Severance.S02E01.2160p.WEB-DL", "cccc3333dddd4444", "TorrentLeech", "symlink", 120, 240)
	require.NoError(t, err)

	_, err = svc.RecordBlacklisted(2, 201, "Dandadan", 1, 3, "[SubsPlease] Dandadan - 03", "eeee5555ffff6666", "Nyaa", "stalled download timeout (stalledDL)", false)
	require.NoError(t, err)

	_, err = svc.RecordImportFailed(2, 202, "Dandadan", 1, 4, "[SubsPlease] Dandadan - 04", "1111222233334444", "Nyaa", "file name too long")
	require.NoError(t, err)

	_, err = svc.RecordDeleted(1, 102, "Severance", 2, 2, "Severance.S02E02.1080p", "9999888877776666", "TorrentLeech", "user", "deleted by user")
	require.NoError(t, err)

	// List all: newest first
	all, total, err := svc.List(model.ListFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 6, total)
	require.Len(t, all, 6)
	assert.Equal(t, model.EventDeleted, all[0].EventType)
	assert.Equal(t, model.EventImportFailed, all[1].EventType)
	assert.Equal(t, model.EventBlacklisted, all[2].EventType)
	assert.Equal(t, model.EventUpgraded, all[3].EventType)
	assert.Equal(t, model.EventImported, all[4].EventType)
	assert.Equal(t, model.EventSnatched, all[5].EventType)

	// Verify parsed details on upgrade
	upgDetails := all[3].ParsedDetails()
	assert.Equal(t, 120, upgDetails.OldScore)
	assert.Equal(t, 240, upgDetails.NewScore)
	assert.Equal(t, "Severance.S02E01.720p", upgDetails.OldReleaseTitle)
	assert.Equal(t, "symlink", upgDetails.LinkMode)
	assert.Equal(t, "S02E01", all[3].EpisodeCode())

	// Filter by event type
	failed, failedTotal, err := svc.List(model.ListFilter{EventType: model.EventImportFailed})
	require.NoError(t, err)
	assert.Equal(t, 1, failedTotal)
	require.Len(t, failed, 1)
	assert.Equal(t, "file name too long", failed[0].ParsedDetails().Error)

	// Filter by show ID
	dandadan, dandadanTotal, err := svc.List(model.ListFilter{ShowID: 2})
	require.NoError(t, err)
	assert.Equal(t, 2, dandadanTotal)
	require.Len(t, dandadan, 2)

	// Search by error text in details
	searched, searchTotal, err := svc.List(model.ListFilter{Search: "too long"})
	require.NoError(t, err)
	assert.Equal(t, 1, searchTotal)
	require.Len(t, searched, 1)
	assert.Equal(t, int64(202), searched[0].EpisodeID)

	// Pagination
	page1, page1Total, err := svc.List(model.ListFilter{Limit: 2, Offset: 0})
	require.NoError(t, err)
	assert.Equal(t, 6, page1Total)
	require.Len(t, page1, 2)

	page2, page2Total, err := svc.List(model.ListFilter{Limit: 2, Offset: 2})
	require.NoError(t, err)
	assert.Equal(t, 6, page2Total)
	require.Len(t, page2, 2)
	assert.NotEqual(t, page1[0].ID, page2[0].ID)

	// Distinct shows sorted alphabetically
	shows, err := svc.ListDistinctShows()
	require.NoError(t, err)
	require.Len(t, shows, 2)
	assert.Equal(t, "Dandadan", shows[0].ShowName)
	assert.Equal(t, "Severance", shows[1].ShowName)
}

func TestHistoryService_ImportFailedDeduplication(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	svc := NewHistoryService(db, nil)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	svc.SetNowFunc(func() time.Time { return now })

	// 1. First failure
	id1, err := svc.RecordImportFailed(1, 50, "My Show", 1, 1, "My.Show.S01E01", "DEAD1234BEEF", "Nyaa", "no importable media files")
	require.NoError(t, err)

	// 2. Same episode + case-insensitive hash + same error 30s later -> deduplicates
	now = now.Add(30 * time.Second)
	id2, err := svc.RecordImportFailed(1, 50, "My Show", 1, 1, "My.Show.S01E01", "dead1234beef", "Nyaa", "no importable media files")
	require.NoError(t, err)
	assert.Equal(t, id1, id2, "duplicate import_failed should update existing row")

	// 3. Same episode + same hash + DIFFERENT error -> new row
	now = now.Add(30 * time.Second)
	id3, err := svc.RecordImportFailed(1, 50, "My Show", 1, 1, "My.Show.S01E01", "dead1234beef", "Nyaa", "file name too long")
	require.NoError(t, err)
	assert.NotEqual(t, id1, id3, "different error message should create a new row")

	// 4. Same episode + DIFFERENT hash + same error -> new row
	now = now.Add(30 * time.Second)
	id4, err := svc.RecordImportFailed(1, 50, "My Show", 1, 1, "My.Show.S01E01.REPACK", "CAFE5678BABE", "Nyaa", "file name too long")
	require.NoError(t, err)
	assert.NotEqual(t, id3, id4, "different torrent hash should create a new row")

	events, total, err := svc.List(model.ListFilter{EventType: model.EventImportFailed})
	require.NoError(t, err)
	assert.Equal(t, 3, total)
	require.Len(t, events, 3)

	// Verify occurrence counts
	byID := make(map[int64]model.ActivityEvent, len(events))
	for _, ev := range events {
		byID[ev.ID] = ev
	}
	assert.Equal(t, 2, byID[id1].Occurrences)
	assert.Equal(t, byID[id1].CreatedAt+30, byID[id1].LastOccurredAt)
	assert.Equal(t, 1, byID[id3].Occurrences)
	assert.Equal(t, 1, byID[id4].Occurrences)
}

func TestHistoryService_Prune(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()

	svc := NewHistoryService(db, nil)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Insert an old event (40 days ago)
	svc.SetNowFunc(func() time.Time { return now.Add(-40 * 24 * time.Hour) })
	_, err := svc.RecordSnatched(1, 1, "Old Show", 1, 1, "Old.S01E01", "hash0", "Nyaa", 10, false)
	require.NoError(t, err)

	// Insert 4 recent events
	for i := 1; i <= 4; i++ {
		ts := now.Add(time.Duration(i) * time.Minute)
		svc.SetNowFunc(func() time.Time { return ts })
		_, err := svc.RecordImported(1, int64(i+1), "Recent Show", 1, i, "Recent.S01E0X", "hash", "Nyaa", "symlink", 50)
		require.NoError(t, err)
	}

	// Prune events older than 30 days and keep at most 2 rows
	svc.SetNowFunc(func() time.Time { return now.Add(10 * time.Minute) })
	require.NoError(t, svc.Prune(2, 30*24*time.Hour))

	remaining, total, err := svc.List(model.ListFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	require.Len(t, remaining, 2)
	assert.Equal(t, "Recent Show", remaining[0].ShowName)
}
