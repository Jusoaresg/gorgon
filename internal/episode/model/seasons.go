package model

import "slices"

// SeasonNumbers returns the distinct seasons of the given episodes in ascending order.
func SeasonNumbers(episodes []Episode) []int {
	seasons := make([]int, 0, len(episodes))
	for _, ep := range episodes {
		seasons = append(seasons, ep.Season)
	}
	slices.Sort(seasons)
	return slices.Compact(seasons)
}

// RegularSeasonNumbers is SeasonNumbers without season 0, which holds the specials.
func RegularSeasonNumbers(episodes []Episode) []int {
	return slices.DeleteFunc(SeasonNumbers(episodes), func(s int) bool { return s <= 0 })
}

// FilterBySeasons returns the episodes of the given seasons. The episode range (0 means
// open) only applies to a single season, because every season restarts its numbering.
func FilterBySeasons(episodes []Episode, seasons []int, startEp, endEp int) []Episode {
	if len(seasons) > 1 {
		startEp, endEp = 0, 0
	}
	var out []Episode
	for _, ep := range episodes {
		if !slices.Contains(seasons, ep.Season) ||
			(startEp > 0 && ep.Number < startEp) ||
			(endEp > 0 && ep.Number > endEp) {
			continue
		}
		out = append(out, ep)
	}
	return out
}
