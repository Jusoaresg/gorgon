package jobs

import (
	"log/slog"

	"github.com/jusoaresg/gorgon/config"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	"github.com/jusoaresg/gorgon/internal/filter"
	"github.com/jusoaresg/gorgon/utils"
)

// leaveOutUnclearSeasons drops the files of a pack whose season cannot be told, so they are not
// imported into the wrong one. It looks at every episode of the torrent, including those already
// imported, because the pack still has several seasons when only one is left to import. For a
// complete series it looks at the whole show, even if the user chose a single season.
func leaveOutUnclearSeasons(
	rawContents []epContentModel.EpisodeContent,
	title string,
	showID int64,
	siblings []episodeTorrentModel.EpisodeTorrent,
	episodeRepo *episodeRepository.EpisodeRepository,
	mappings []filter.SeasonMapping,
) []epContentModel.EpisodeContent {
	var episodes []filter.PackEpisode
	for _, s := range siblings {
		if ep, err := episodeRepo.GetByID(s.EpisodeId); err == nil {
			episodes = append(episodes, filter.PackEpisode{Season: ep.Season, Number: ep.Number})
		}
	}
	if filter.DetectBatch(title).AllSeasons {
		if showEpisodes, err := episodeRepo.ListByShowID(showID); err == nil {
			for _, ep := range showEpisodes {
				episodes = append(episodes, filter.PackEpisode{Season: ep.Season, Number: ep.Number})
			}
		}
	}

	videos, subtitles := utils.FilterAllMediaContents(rawContents)
	unclear := filter.UnclearSeasonFiles(contentNames(videos), contentNames(subtitles), title, episodes, mappings)
	if len(unclear) == 0 {
		return rawContents
	}

	kept := make([]epContentModel.EpisodeContent, 0, len(rawContents))
	for _, c := range rawContents {
		if !unclear[c.Name] {
			kept = append(kept, c)
		}
	}
	config.GetLogger().Info("Leaving out pack files that do not say their season", slog.String("title", title), slog.Int("files", len(unclear)))
	return kept
}

func contentNames(contents []epContentModel.EpisodeContent) []string {
	names := make([]string, 0, len(contents))
	for _, c := range contents {
		names = append(names, c.Name)
	}
	return names
}
