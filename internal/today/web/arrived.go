package web

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	historyModel "github.com/jusoaresg/gorgon/internal/history/model"
)

const (
	arrivedWindow   = 7 * 24 * time.Hour
	arrivedMaxCards = 6
	// arrivedMaxEvents is per event type, high enough for several season packs in one week.
	arrivedMaxEvents = 500
)

// ArrivedItem is one card on the Today page: the episodes of a show that arrived on the same day.
type ArrivedItem struct {
	ShowID        int64
	ShowName      string
	EpisodeCode   string
	EpisodeName   string // only for a single episode
	EpisodeCount  int
	BackdropURL   string
	PosterURL     string
	ArrivedAtText string
	Upgraded      bool // every episode in the card was an upgrade

	firstEpisodeID int64
}

type arrivedKey struct {
	showID int64
	day    string
}

type episodeKey struct {
	showID int64
	season int
	number int
}

func arrivedRank(ev historyModel.ActivityEvent) int {
	if ev.EventType == historyModel.EventUpgraded {
		return 0
	}
	return 1
}

// groupArrived turns import and upgrade events into cards, newest first. Episodes of the
// same show that arrived on the same day share a card, so a season pack takes one slot.
func groupArrived(events []historyModel.ActivityEvent, now time.Time) []ArrivedItem {
	events = slices.Clone(events)
	slices.SortStableFunc(events, func(a, b historyModel.ActivityEvent) int {
		if c := cmp.Compare(b.EffectiveTimestamp(), a.EffectiveTimestamp()); c != 0 {
			return c
		}
		// In the same second the upgrade is the later step, so it comes first.
		return cmp.Compare(arrivedRank(a), arrivedRank(b))
	})

	cutoff := now.Add(-arrivedWindow).Unix()
	seenEpisodes := make(map[episodeKey]bool)
	groups := make(map[arrivedKey][]historyModel.ActivityEvent)
	var order []arrivedKey
	for _, ev := range events {
		ts := ev.EffectiveTimestamp()
		if ts < cutoff {
			break
		}
		episode := episodeKey{showID: ev.ShowID, season: ev.Season, number: ev.EpisodeNumber}
		if seenEpisodes[episode] {
			continue
		}
		seenEpisodes[episode] = true
		key := arrivedKey{showID: ev.ShowID, day: time.Unix(ts, 0).In(now.Location()).Format(time.DateOnly)}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], ev)
	}

	if len(order) > arrivedMaxCards {
		order = order[:arrivedMaxCards]
	}
	items := make([]ArrivedItem, 0, len(order))
	for _, key := range order {
		group := groups[key]
		newest := group[0]
		items = append(items, ArrivedItem{
			ShowID:        newest.ShowID,
			ShowName:      newest.ShowName,
			EpisodeCode:   arrivedEpisodeCode(group),
			EpisodeCount:  len(group),
			ArrivedAtText: formatHumanTime(newest.EffectiveTimestamp(), now),
			Upgraded: !slices.ContainsFunc(group, func(ev historyModel.ActivityEvent) bool {
				return ev.EventType != historyModel.EventUpgraded
			}),
			firstEpisodeID: newest.EpisodeID,
		})
	}
	return items
}

// arrivedEpisodeCode returns S01E05 for one episode, S01E01-E08 for a run without gaps,
// S01 when episodes in between are missing, and S01-S03 across seasons.
func arrivedEpisodeCode(group []historyModel.ActivityEvent) string {
	if len(group) == 1 {
		return group[0].EpisodeCode()
	}

	minSeason, maxSeason := group[0].Season, group[0].Season
	numbers := make([]int, 0, len(group))
	for _, ev := range group {
		minSeason = min(minSeason, ev.Season)
		maxSeason = max(maxSeason, ev.Season)
		numbers = append(numbers, ev.EpisodeNumber)
	}
	if minSeason != maxSeason {
		return fmt.Sprintf("S%02d-S%02d", minSeason, maxSeason)
	}

	first, last := slices.Min(numbers), slices.Max(numbers)
	if last-first+1 != len(numbers) {
		return fmt.Sprintf("S%02d", minSeason)
	}
	return fmt.Sprintf("S%02dE%02d-E%02d", minSeason, first, last)
}
