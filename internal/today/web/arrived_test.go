package web

import (
	"testing"
	"time"

	historyModel "github.com/jusoaresg/gorgon/internal/history/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var arrivedNow = time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC)

func arrivedEvent(showID, episodeID int64, season, number int, ago time.Duration) historyModel.ActivityEvent {
	return historyModel.ActivityEvent{
		EventType:      historyModel.EventImported,
		ShowID:         showID,
		EpisodeID:      episodeID,
		Season:         season,
		EpisodeNumber:  number,
		LastOccurredAt: arrivedNow.Add(-ago).Unix(),
	}
}

func TestGroupArrived_SeasonPackTakesOneCard(t *testing.T) {
	var events []historyModel.ActivityEvent
	for i := 1; i <= 10; i++ {
		events = append(events, arrivedEvent(1, int64(i), 2, i, time.Hour))
	}
	events = append(events, arrivedEvent(2, 50, 1, 3, 2*time.Hour))

	items := groupArrived(events, arrivedNow)

	require.Len(t, items, 2)
	assert.Equal(t, "S02E01-E10", items[0].EpisodeCode)
	assert.Equal(t, 10, items[0].EpisodeCount)
	assert.Equal(t, "S01E03", items[1].EpisodeCode)
	assert.Equal(t, 1, items[1].EpisodeCount)
}

func TestGroupArrived_DifferentDaysStaySeparate(t *testing.T) {
	items := groupArrived([]historyModel.ActivityEvent{
		arrivedEvent(1, 1, 1, 1, 30*time.Hour),
		arrivedEvent(1, 2, 1, 2, time.Hour),
	}, arrivedNow)

	require.Len(t, items, 2)
	assert.Equal(t, "S01E02", items[0].EpisodeCode, "newest first, whatever the input order")
	assert.Equal(t, "S01E01", items[1].EpisodeCode)
}

func TestGroupArrived_UsesTheLocalDay(t *testing.T) {
	// 23:00 and 01:00 UTC are two UTC days but the same evening at UTC-3.
	events := []historyModel.ActivityEvent{
		arrivedEvent(1, 1, 1, 1, 17*time.Hour),
		arrivedEvent(1, 2, 1, 2, 19*time.Hour),
	}
	assert.Len(t, groupArrived(events, arrivedNow), 2)
	assert.Len(t, groupArrived(events, arrivedNow.In(time.FixedZone("BRT", -3*3600))), 1)
}

func TestGroupArrived_CountsAnUpgradedEpisodeOnce(t *testing.T) {
	upgrade := arrivedEvent(1, 1, 1, 1, time.Hour)
	upgrade.EventType = historyModel.EventUpgraded
	items := groupArrived([]historyModel.ActivityEvent{upgrade, arrivedEvent(1, 1, 1, 1, 3*time.Hour)}, arrivedNow)

	require.Len(t, items, 1)
	assert.Equal(t, 1, items[0].EpisodeCount)
	assert.True(t, items[0].Upgraded)

	mixed := groupArrived([]historyModel.ActivityEvent{upgrade, arrivedEvent(1, 2, 1, 2, 3*time.Hour)}, arrivedNow)
	require.Len(t, mixed, 1)
	assert.False(t, mixed[0].Upgraded)
}

func TestGroupArrived_LimitsCardsAndAge(t *testing.T) {
	events := []historyModel.ActivityEvent{arrivedEvent(99, 99, 1, 1, 8*24*time.Hour)}
	assert.Empty(t, groupArrived(events, arrivedNow))

	for i := int64(1); i <= 9; i++ {
		events = append(events, arrivedEvent(i, i, 1, 1, time.Hour))
	}
	assert.Len(t, groupArrived(events, arrivedNow), arrivedMaxCards)
}

func TestArrivedEpisodeCode_GapsAndSeveralSeasons(t *testing.T) {
	assert.Equal(t, "S01", arrivedEpisodeCode([]historyModel.ActivityEvent{
		arrivedEvent(1, 1, 1, 1, 0), arrivedEvent(1, 4, 1, 4, 0),
	}))
	assert.Equal(t, "S01-S03", arrivedEpisodeCode([]historyModel.ActivityEvent{
		arrivedEvent(1, 30, 3, 1, 0), arrivedEvent(1, 1, 1, 1, 0),
	}))
}

func TestGroupArrived_UpgradeWinsInTheSameSecond(t *testing.T) {
	imported := arrivedEvent(1, 1, 1, 1, time.Hour)
	upgraded := imported
	upgraded.EventType = historyModel.EventUpgraded

	items := groupArrived([]historyModel.ActivityEvent{imported, upgraded}, arrivedNow)

	require.Len(t, items, 1)
	assert.True(t, items[0].Upgraded)
}

func TestGroupArrived_CountsRepeatedEpisodesWithoutIDOnce(t *testing.T) {
	items := groupArrived([]historyModel.ActivityEvent{
		arrivedEvent(1, 0, 1, 1, time.Hour),
		arrivedEvent(1, 0, 1, 1, 2*time.Hour),
		arrivedEvent(1, 0, 1, 3, 3*time.Hour),
	}, arrivedNow)

	require.Len(t, items, 1)
	assert.Equal(t, 2, items[0].EpisodeCount)
	assert.Equal(t, "S01", items[0].EpisodeCode)
}
