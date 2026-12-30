package service

import (
	"fmt"
	"strings"

	"github.com/jusoaresg/gorgon/internal/filter"
)

// BatchCoverage tells which seasons a batch release contains.
type BatchCoverage struct {
	BatchSeasons    []int
	BatchAllSeasons bool // "Complete Series" with no season numbers
}

// applyBatchCoverage fills the seasons of a batch. An episode range makes no sense across
// seasons, so it is cleared for packs with several of them.
func (r *EvaluatedResult) applyBatchCoverage(title string, mappings []filter.SeasonMapping) {
	if !r.IsBatch {
		return
	}
	batch := filter.ResolveBatchRelease(title, mappings)
	r.BatchSeasons = batch.Seasons
	r.BatchAllSeasons = batch.AllSeasons
	if batch.IsMultiSeason() {
		r.BatchSeason, r.BatchStartEp, r.BatchEndEp = batch.FirstSeason(), 0, 0
	}
}

// BatchSeasonsLabel formats the seasons for the results list: "S02", "S01-S03",
// "S01, S03" or "All seasons". It is empty when the season is unknown.
func (c BatchCoverage) BatchSeasonsLabel() string {
	if c.BatchAllSeasons {
		return "All seasons"
	}
	var parts []string
	for i := 0; i < len(c.BatchSeasons); {
		j := i
		for j+1 < len(c.BatchSeasons) && c.BatchSeasons[j+1] == c.BatchSeasons[j]+1 {
			j++
		}
		label := fmt.Sprintf("S%02d", c.BatchSeasons[i])
		if j > i {
			label += fmt.Sprintf("-S%02d", c.BatchSeasons[j])
		}
		parts = append(parts, label)
		i = j + 1
	}
	return strings.Join(parts, ", ")
}

// BatchSeasonsCSV lists the seasons for the download dialog, for example "1,2,3".
func (c BatchCoverage) BatchSeasonsCSV() string {
	parts := make([]string, len(c.BatchSeasons))
	for i, s := range c.BatchSeasons {
		parts[i] = fmt.Sprint(s)
	}
	return strings.Join(parts, ",")
}
