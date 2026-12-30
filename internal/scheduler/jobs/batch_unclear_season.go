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
// imported, because the pack still has several seasons when only one is left to import.
func leaveOutUnclearSeasons(
	rawContents []epContentModel.EpisodeContent,
	title string,
	siblings []episodeTorrentModel.EpisodeTorrent,
	episodeRepo *episodeRepository.EpisodeRepository,
	mappings []filter.SeasonMapping,
) []epContentModel.EpisodeContent {
	episodes := make([]filter.PackEpisode, 0, len(siblings))
	for _, s := range siblings {
		if ep, err := episodeRepo.GetByID(s.EpisodeId); err == nil {
			episodes = append(episodes, filter.PackEpisode{Season: ep.Season, Number: ep.Number})
		}
	}

	videos, subtitles := utils.FilterAllMediaContents(rawContents)
	unclear := filter.UnclearSeasonFiles(
		contentNames(videos),
		contentNames(subtitles),
		filter.PackReleaseSeasons(title, episodes, mappings),
	)
	if len(unclear) == 0 {
		return rawContents
	}

	kept := make([]epContentModel.EpisodeContent, 0, len(rawContents))
	for _, c := range rawContents {
		if unclear[c.Name] {
			config.GetLogger().Debug("Leaving out a pack file because its season is unclear", slog.String("file", c.Name))
			continue
		}
		kept = append(kept, c)
	}
	return kept
}

func contentNames(contents []epContentModel.EpisodeContent) []string {
	names := make([]string, 0, len(contents))
	for _, c := range contents {
		names = append(names, c.Name)
	}
	return names
}
