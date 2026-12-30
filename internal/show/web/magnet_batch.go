package web

import (
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/filter"
)

// applyDetectedBatch prefills the magnet form with the seasons and episodes of a detected batch.
// resp.Season already holds the default season, used when the title does not name one.
func applyDetectedBatch(resp *ParseMagnetResponse, batch filter.BatchRelease, episodes []episodeModel.Episode) {
	resp.Detected = true
	resp.Mode = "batch"
	resp.Seasons = batch.Seasons
	if batch.AllSeasons {
		resp.Seasons = episodeModel.RegularSeasonNumbers(episodes)
	}
	if len(resp.Seasons) == 0 {
		if regular := episodeModel.RegularSeasonNumbers(episodes); resp.Season == 0 && len(regular) > 0 {
			resp.Season = regular[0]
		}
		resp.Seasons = []int{resp.Season}
	}
	resp.Season = resp.Seasons[0]
	resp.StartEp = batch.StartEp
	resp.EndEp = batch.EndEp
}

// selectMagnetBatchEpisodes returns the episodes a batch magnet should be linked to.
// Requests without any season cover the whole show.
func selectMagnetBatchEpisodes(req addMagnetRequest, episodes []episodeModel.Episode) []episodeModel.Episode {
	seasons := req.Seasons
	if len(seasons) == 0 && req.Season > 0 {
		seasons = []int{req.Season}
	}
	if len(seasons) == 0 {
		var out []episodeModel.Episode
		for _, season := range episodeModel.SeasonNumbers(episodes) {
			out = append(out, episodeModel.FilterBySeasons(episodes, []int{season}, req.StartEp, req.EndEp)...)
		}
		return out
	}
	return episodeModel.FilterBySeasons(episodes, seasons, req.StartEp, req.EndEp)
}
