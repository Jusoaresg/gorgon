package web

import (
	"log/slog"
	"slices"

	"github.com/jusoaresg/gorgon/config"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/filter"
)

// batchSelection is what the user asked to download from a pack.
type batchSelection struct {
	Title   string
	Seasons []int // seasons picked in the dialog
	Season  int   // single season sent by older requests
	StartEp int
	EndEp   int
}

// selectBatchEpisodes returns the episodes a pack should be linked to. Without a season in the
// request, the title decides, and the season of the clicked episode is the last resort.
func selectBatchEpisodes(sel batchSelection, clicked episodeModel.Episode, episodes []episodeModel.Episode, mappings []filter.SeasonMapping) []episodeModel.Episode {
	seasons, startEp, endEp := sel.Seasons, sel.StartEp, sel.EndEp
	if len(seasons) == 0 && sel.Season > 0 {
		seasons = []int{sel.Season}
	}
	if len(seasons) == 0 && endEp == 0 {
		batch := filter.ResolveBatchRelease(sel.Title, mappings)
		seasons = batch.Seasons
		if batch.AllSeasons {
			seasons = episodeModel.RegularSeasonNumbers(episodes)
		}
		if batch.EndEp > 0 || batch.StartEp > 1 {
			startEp, endEp = batch.StartEp, batch.EndEp
		}
	}
	if len(seasons) == 0 {
		seasons = []int{clicked.Season}
	}

	targets := episodeModel.FilterBySeasons(episodes, seasons, startEp, endEp)
	if len(targets) == 0 && (len(sel.Seasons) == 0 || slices.Contains(sel.Seasons, clicked.Season)) {
		return []episodeModel.Episode{clicked}
	}
	return targets
}

// showSeasonNumbers lists the seasons of the episode's show. The clicked episode's own season
// is always available, even if the list cannot be loaded.
func (h *Handler) showSeasonNumbers(episode episodeModel.Episode) []int {
	episodes, err := h.EpisodeRepo.ListByShowID(episode.ShowID)
	if err != nil {
		config.GetLogger().Warn("failed to list show seasons for interactive search",
			slog.Int64("show_id", episode.ShowID), slog.String("error", err.Error()))
	}
	return episodeModel.SeasonNumbers(append(episodes, episode))
}
