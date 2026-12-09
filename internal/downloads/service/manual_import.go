package service

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	episodeEvents "github.com/jusoaresg/gorgon/internal/episode/events"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/internal/filter"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	"github.com/jusoaresg/gorgon/utils"
)

var (
	ErrNoImportableMedia = errors.New("torrent contains no importable media files")
	ErrInvalidImportArgs = errors.New("invalid manual import arguments")
)

type ManualImportResult struct {
	ShowID        int64    `json:"show_id"`
	ShowName      string   `json:"show_name"`
	EpisodeID     int64    `json:"episode_id"`
	Season        int      `json:"season"`
	EpisodeNumber int      `json:"episode_number"`
	EpisodeName   string   `json:"episode_name"`
	Hash          string   `json:"hash"`
	FilesImported int      `json:"files_imported"`
	LinkedPaths   []string `json:"linked_paths"`
}

// SuggestShow tries to identify the most likely show for a torrent name using
// normalized title and alias word-boundary matching (longest match wins).
func SuggestShow(torrentName string, shows []showModel.Show, aliasesByShow map[int64][]showAliasModel.ShowAlias) int64 {
	normTorrent := utils.NormalizeTitle(torrentName)
	if normTorrent == "" {
		return 0
	}
	paddedTorrent := " " + normTorrent + " "

	var bestShowID int64
	bestLen := 0
	bestIsPrefix := false

	consider := func(showID int64, candidate string) {
		normCand := utils.NormalizeTitle(candidate)
		if len(normCand) < 2 {
			return
		}
		if !strings.Contains(paddedTorrent, " "+normCand+" ") {
			return
		}
		isPrefix := strings.HasPrefix(normTorrent, normCand)
		if len(normCand) > bestLen || (len(normCand) == bestLen && isPrefix && !bestIsPrefix) {
			bestShowID = showID
			bestLen = len(normCand)
			bestIsPrefix = isPrefix
		}
	}

	for _, sh := range shows {
		consider(sh.ID, sh.Name)
		if aliasesByShow != nil {
			for _, alias := range aliasesByShow[sh.ID] {
				consider(sh.ID, alias.Alias)
			}
		}
	}

	return bestShowID
}

// SuggestEpisode tries to match a torrent name to an episode of a show,
// supporting standard SxxExx notation and anime absolute numbering.
func SuggestEpisode(torrentName string, episodes []episodeModel.Episode, showType string) int64 {
	return SuggestEpisodeWithMappings(torrentName, episodes, showType, nil)
}

// SuggestEpisodeWithMappings tries to match a torrent name to an episode of a show,
// applying optional per-show SeasonMappings before falling back to anime absolute numbering.
func SuggestEpisodeWithMappings(torrentName string, episodes []episodeModel.Episode, showType string, mappings []filter.SeasonMapping) int64 {
	if strings.TrimSpace(torrentName) == "" || len(episodes) == 0 {
		return 0
	}
	if showType == "" {
		showType = showSettingsModel.ShowTypeStandard
	}

	sorted := make([]episodeModel.Episode, len(episodes))
	copy(sorted, episodes)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Season != sorted[j].Season {
			return sorted[i].Season < sorted[j].Season
		}
		return sorted[i].Number < sorted[j].Number
	})

	for _, ep := range sorted {
		if filter.MatchEpisodeWithMappings(torrentName, ep.Season, ep.Number, showType, mappings) {
			return ep.ID
		}
	}

	if showType == showSettingsModel.ShowTypeAnime {
		if absNum, ok := filter.ExtractAbsoluteEpisode(torrentName); ok {
			absIndex := 0
			for _, ep := range sorted {
				if ep.Season <= 0 {
					continue
				}
				absIndex++
				if absIndex == absNum {
					return ep.ID
				}
			}
		}
	}

	return 0
}

// ManualImportOrphanedTorrent links an orphaned torrent's media files into showsFolder,
// persists episode_torrents and episode_contents, marks the episode DOWNLOADED, and emits WS updates.
func (s *DownloadsService) ManualImportOrphanedTorrent(
	hash string,
	torrentName string,
	episodeID int64,
	rawContents []epContentModel.EpisodeContent,
	showsFolder string,
	downloadFolder string,
	linkMode string,
) (ManualImportResult, error) {
	cleanHash := strings.ToLower(strings.TrimSpace(hash))
	if cleanHash == "" || episodeID <= 0 || strings.TrimSpace(showsFolder) == "" || strings.TrimSpace(downloadFolder) == "" {
		return ManualImportResult{}, ErrInvalidImportArgs
	}

	contents := utils.FilterMediaContents(rawContents)
	hasVideo := false
	for _, c := range contents {
		if utils.IsVideoFile(c.Name) {
			hasVideo = true
			break
		}
	}
	if len(contents) == 0 || !hasVideo {
		return ManualImportResult{}, ErrNoImportableMedia
	}

	epRepo := episodeRepository.NewEpisodeRepository(s.db)
	showRepo := showRepository.NewShowRepository(s.db)
	epContentRepo := epContentRepository.NewEpisodeContentRepository(s.db)
	epTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(s.db)

	episode, err := epRepo.GetByID(episodeID)
	if err != nil {
		return ManualImportResult{}, fmt.Errorf("failed to load episode %d: %w", episodeID, err)
	}

	show, err := showRepo.GetById(episode.ShowID)
	if err != nil {
		return ManualImportResult{}, fmt.Errorf("failed to load show %d: %w", episode.ShowID, err)
	}

	var createdLinks []string
	usedPaths := make(map[string]bool, len(contents))
	cleanupLinks := func() {
		for _, p := range createdLinks {
			_ = os.Remove(p)
		}
	}

	for i := range contents {
		destPath, err := utils.UniqueSymlinkPathForEpisode(showsFolder, show.Name, episode, contents[i], usedPaths)
		if err != nil {
			cleanupLinks()
			return ManualImportResult{}, fmt.Errorf("failed to compute destination path: %w", err)
		}

		sourcePath, err := filepath.Abs(filepath.Join(downloadFolder, contents[i].Name))
		if err != nil {
			cleanupLinks()
			return ManualImportResult{}, fmt.Errorf("failed to resolve source path: %w", err)
		}

		if err := utils.CreateMediaLink(sourcePath, destPath, linkMode); err != nil {
			cleanupLinks()
			return ManualImportResult{}, fmt.Errorf("failed to create media link from %s to %s: %w", sourcePath, destPath, err)
		}

		createdLinks = append(createdLinks, destPath)
		usedPaths[destPath] = true
		contents[i].FilePath = destPath
		contents[i].EpisodeId = episode.ID
	}

	title := strings.TrimSpace(torrentName)
	if title == "" {
		title = filepath.Base(contents[0].Name)
	}

	tx, err := s.db.Beginx()
	if err != nil {
		cleanupLinks()
		return ManualImportResult{}, err
	}
	defer tx.Rollback()

	epTorrent := episodeTorrentModel.EpisodeTorrent{
		EpisodeId:      episode.ID,
		Hash:           cleanHash,
		Title:          title,
		Indexer:        "manual",
		CreatedAt:      time.Now().Unix(),
		LastAmountLeft: -1,
		IsManual:       true,
	}
	if _, err := epTorrentRepo.UpsertTx(tx, epTorrent); err != nil {
		cleanupLinks()
		return ManualImportResult{}, fmt.Errorf("failed to persist episode torrent: %w", err)
	}

	if err := epContentRepo.DeleteByEpisodeIDTx(tx, episode.ID); err != nil {
		cleanupLinks()
		return ManualImportResult{}, fmt.Errorf("failed to clear previous episode contents: %w", err)
	}

	for _, c := range contents {
		if _, err := epContentRepo.CreateTx(tx, c); err != nil {
			cleanupLinks()
			return ManualImportResult{}, fmt.Errorf("failed to persist episode content: %w", err)
		}
	}

	episode.Tracking = episodeModel.TrackingDownloaded
	if err := epRepo.UpdateTx(tx, episode); err != nil {
		cleanupLinks()
		return ManualImportResult{}, fmt.Errorf("failed to update episode tracking: %w", err)
	}

	if err := tx.Commit(); err != nil {
		cleanupLinks()
		return ManualImportResult{}, fmt.Errorf("failed to commit manual import transaction: %w", err)
	}

	if s.logger != nil {
		s.logger.Info("manually imported orphaned torrent",
			slog.String("hash", cleanHash),
			slog.Int64("show_id", show.ID),
			slog.Int64("episode_id", episode.ID),
			slog.Int("files_imported", len(contents)),
		)
	}

	episodeEvents.EmitEpisodeTrackingUpdatedEvent(episode.ID, episodeModel.TrackingDownloaded, "")

	return ManualImportResult{
		ShowID:        show.ID,
		ShowName:      show.Name,
		EpisodeID:     episode.ID,
		Season:        episode.Season,
		EpisodeNumber: episode.Number,
		EpisodeName:   episode.Name,
		Hash:          cleanHash,
		FilesImported: len(contents),
		LinkedPaths:   createdLinks,
	}, nil
}
