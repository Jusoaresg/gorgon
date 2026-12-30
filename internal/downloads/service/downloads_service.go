package service

import (
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/external/qbittorrent/schema"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	"github.com/jusoaresg/gorgon/internal/filter"
	filterService "github.com/jusoaresg/gorgon/internal/filter/service"
	"github.com/jusoaresg/gorgon/utils"
)

const gorgonCategory = "gorgon"

var finishedStates = map[string]bool{
	"uploading":       true,
	"stalledUP":       true,
	"queuedUP":        true,
	"pausedUP":        true,
	"stoppedUP":       true,
	"forcedUP":        true,
	"forcedUploading": true,
	"checkingUP":      true,
}

type BatchEpisodeStatus struct {
	EpisodeID int64
	Season    int
	Number    int
	Name      string
	Tracking  string
	Progress  float64
	Imported  bool
}

func (b BatchEpisodeStatus) ProgressPercent() int {
	if b.Imported || b.Progress >= 1.0 {
		return 100
	}
	if b.Progress <= 0 {
		return 0
	}
	pct := int(b.Progress * 100)
	if pct > 100 {
		return 100
	}
	return pct
}

type EpisodeInfo struct {
	EpisodeID     int64                `db:"episode_id"`
	ShowID        int64                `db:"show_id"`
	Name          string               `db:"name"`
	Season        int                  `db:"season"`
	Number        int                  `db:"number"`
	Tracking      string               `db:"tracking"`
	ShowName      string               `db:"show_name"`
	ShowImage     string               `db:"show_image"`
	Hash          string               `db:"hash"`
	Title         string               `db:"title"`
	Indexer       string               `db:"indexer"`
	InfoUrl       string               `db:"info_url"`
	IsBatch       bool                 `db:"is_batch"`
	EpisodeCount  int                  `db:"-"`
	ImportedCount int                  `db:"-"`
	EpisodeRange  string               `db:"-"`
	BatchEpisodes []BatchEpisodeStatus `db:"-"`
}

type DownloadItem struct {
	Torrent schema.CheckTorrentResponse
	Episode *EpisodeInfo
}

type DownloadsSummary struct {
	TotalDlSpeed int
	TotalUpSpeed int
	ActiveCount  int
}

type DownloadsService struct {
	db     *sqlx.DB
	logger *slog.Logger
}

func NewDownloadsService(db *sqlx.DB, logger *slog.Logger) *DownloadsService {
	return &DownloadsService{
		db:     db,
		logger: logger,
	}
}

func (s *DownloadsService) BuildDownloads(torrents []schema.CheckTorrentResponse) ([]DownloadItem, error) {
	hashes := make([]string, 0, len(torrents))
	for _, torrent := range torrents {
		if torrent.Category == gorgonCategory && torrent.Hash != "" {
			hashes = append(hashes, strings.ToLower(torrent.Hash))
		}
	}

	episodesByHash, err := s.episodesByHashes(hashes)
	if err != nil {
		return nil, fmt.Errorf("failed to load episodes by torrent hash: %w", err)
	}

	items := make([]DownloadItem, 0, len(torrents))
	for _, torrent := range torrents {
		if torrent.Category != gorgonCategory {
			continue
		}

		var episode *EpisodeInfo
		if info, ok := episodesByHash[strings.ToLower(torrent.Hash)]; ok {
			ep := info
			episode = &ep
		}

		if finishedStates[torrent.State] {
			if episode == nil || episode.Tracking != episodeModel.TrackingSnatched {
				continue
			}
		}

		items = append(items, DownloadItem{
			Torrent: torrent,
			Episode: episode,
		})
	}

	sortDownloads(items)
	return items, nil
}

func (s *DownloadsService) ComputeSummary(items []DownloadItem) DownloadsSummary {
	var summary DownloadsSummary
	for _, item := range items {
		summary.TotalDlSpeed += item.Torrent.DlSpeed
		summary.TotalUpSpeed += item.Torrent.UpSpeed
		if !finishedStates[item.Torrent.State] {
			summary.ActiveCount++
		}
	}
	return summary
}

func sortDownloads(items []DownloadItem) {
	sort.SliceStable(items, func(i, j int) bool {
		iActive := !finishedStates[items[i].Torrent.State]
		jActive := !finishedStates[items[j].Torrent.State]
		if iActive != jActive {
			return iActive
		}
		return items[i].Torrent.AddedOn < items[j].Torrent.AddedOn
	})
}

func (s *DownloadsService) episodesByHashes(hashes []string) (map[string]EpisodeInfo, error) {
	if len(hashes) == 0 {
		return map[string]EpisodeInfo{}, nil
	}

	query, args, err := sqlx.In(`
		SELECT e.id AS episode_id, e.show_id, e.name, e.season, e.number, e.tracking,
		       s.name AS show_name, s.image_medium AS show_image,
		       et.hash AS hash, et.title AS title, et.indexer AS indexer, et.info_url AS info_url,
		       et.is_batch AS is_batch
		FROM episodes e
		JOIN shows s ON e.show_id = s.id
		JOIN episode_torrents et ON et.episode_id = e.id
		WHERE LOWER(et.hash) IN (?)
		ORDER BY e.season ASC, e.number ASC
	`, hashes)
	if err != nil {
		return nil, err
	}

	query = s.db.Rebind(query)
	var rows []EpisodeInfo
	if err := s.db.Select(&rows, query, args...); err != nil {
		return nil, err
	}

	grouped := make(map[string][]EpisodeInfo)
	for _, row := range rows {
		key := strings.ToLower(row.Hash)
		grouped[key] = append(grouped[key], row)
	}

	episodesByHash := make(map[string]EpisodeInfo, len(grouped))
	for key, group := range grouped {
		info := group[0]
		info.EpisodeCount = len(group)
		anySnatched := false
		for _, g := range group {
			if g.Tracking == episodeModel.TrackingSnatched {
				anySnatched = true
			}
			if g.IsBatch {
				info.IsBatch = true
			}
		}
		if anySnatched {
			info.Tracking = episodeModel.TrackingSnatched
		}
		if len(group) > 1 {
			info.IsBatch = true
		}
		if info.IsBatch {
			info.EpisodeRange = formatBatchEpisodeRange(group)
			batchEps := make([]BatchEpisodeStatus, 0, len(group))
			importedCount := 0
			for _, g := range group {
				imported := g.Tracking == episodeModel.TrackingDownloaded
				progress := 0.0
				if imported {
					importedCount++
					progress = 1.0
				}
				batchEps = append(batchEps, BatchEpisodeStatus{
					EpisodeID: g.EpisodeID,
					Season:    g.Season,
					Number:    g.Number,
					Name:      g.Name,
					Tracking:  g.Tracking,
					Progress:  progress,
					Imported:  imported,
				})
			}
			info.ImportedCount = importedCount
			info.BatchEpisodes = batchEps
		}
		episodesByHash[key] = info
	}

	return episodesByHash, nil
}

// EnrichBatchProgress populates per-episode download progress for active batch torrents
// by querying qBittorrent file progress and matching files to tracked episodes.
func (s *DownloadsService) EnrichBatchProgress(
	items []DownloadItem,
	getContent func(hash string) ([]epContentModel.EpisodeContent, error),
) {
	if getContent == nil {
		return
	}

	type showMatchConfig struct {
		showType string
		mappings []filter.SeasonMapping
	}
	showCfgCache := make(map[int64]showMatchConfig)
	for i := range items {
		epInfo := items[i].Episode
		if epInfo == nil || !epInfo.IsBatch || len(epInfo.BatchEpisodes) == 0 || items[i].Torrent.Hash == "" {
			continue
		}

		rawContents, err := getContent(items[i].Torrent.Hash)
		if err != nil || len(rawContents) == 0 {
			continue
		}

		showCfg, cached := showCfgCache[epInfo.ShowID]
		if !cached {
			showCfg = showMatchConfig{showType: "standard"}
			if s.db != nil {
				if settings, sErr := filterService.ResolveSettings(s.db, epInfo.ShowID); sErr == nil {
					if settings.ShowType != "" {
						showCfg.showType = settings.ShowType
					}
					showCfg.mappings = settings.SeasonMappings
				}
			}
			showCfgCache[epInfo.ShowID] = showCfg
		}

		videos, _ := utils.FilterAllMediaContents(rawContents)
		videos = s.leaveOutUnclearSeasons(videos, epInfo, showCfg.mappings)
		bestByEp := matchBatchVideoProgress(videos, epInfo.BatchEpisodes, showCfg.showType, showCfg.mappings)
		if len(bestByEp) == 0 && showCfg.showType != "anime" {
			bestByEp = matchBatchVideoProgress(videos, epInfo.BatchEpisodes, "anime", showCfg.mappings)
		}

		for j := range epInfo.BatchEpisodes {
			be := &epInfo.BatchEpisodes[j]
			if be.Imported {
				be.Progress = 1.0
				continue
			}
			if v, ok := bestByEp[be.EpisodeID]; ok {
				be.Progress = v.Progress
			}
		}
	}
}

// leaveOutUnclearSeasons drops the videos the import will not use because their season is unknown.
func (s *DownloadsService) leaveOutUnclearSeasons(videos []epContentModel.EpisodeContent, epInfo *EpisodeInfo, mappings []filter.SeasonMapping) []epContentModel.EpisodeContent {
	episodes := make([]filter.PackEpisode, 0, len(epInfo.BatchEpisodes))
	for _, ep := range epInfo.BatchEpisodes {
		episodes = append(episodes, filter.PackEpisode{Season: ep.Season, Number: ep.Number})
	}
	names := make([]string, 0, len(videos))
	for _, v := range videos {
		names = append(names, v.Name)
	}
	if s.db != nil && filter.DetectBatch(epInfo.Title).AllSeasons {
		var showEpisodes []filter.PackEpisode
		if err := s.db.Select(&showEpisodes, "SELECT season, number FROM episodes WHERE show_id = ?", epInfo.ShowID); err == nil {
			episodes = append(episodes, showEpisodes...)
		}
	}
	unclear := filter.UnclearSeasonFiles(names, nil, epInfo.Title, episodes, mappings)
	return slices.DeleteFunc(videos, func(v epContentModel.EpisodeContent) bool { return unclear[v.Name] })
}

func matchBatchVideoProgress(
	videos []epContentModel.EpisodeContent,
	episodes []BatchEpisodeStatus,
	showType string,
	mappings []filter.SeasonMapping,
) map[int64]epContentModel.EpisodeContent {
	bestByEp := make(map[int64]epContentModel.EpisodeContent)
	for _, v := range videos {
		if filter.IsExtraMediaFile(v.Name) {
			continue
		}
		for _, ep := range episodes {
			if filter.MatchBatchFileToEpisodeWithMappings(v.Name, ep.Season, ep.Number, showType, mappings) {
				if existing, ok := bestByEp[ep.EpisodeID]; !ok || v.Size > existing.Size {
					bestByEp[ep.EpisodeID] = v
				}
				break
			}
		}
	}
	return bestByEp
}

func formatBatchEpisodeRange(group []EpisodeInfo) string {
	if len(group) == 0 {
		return ""
	}
	if len(group) == 1 {
		return fmt.Sprintf("S%02dE%02d", group[0].Season, group[0].Number)
	}

	minSeason, maxSeason := group[0].Season, group[0].Season
	for _, g := range group[1:] {
		if g.Season < minSeason {
			minSeason = g.Season
		}
		if g.Season > maxSeason {
			maxSeason = g.Season
		}
	}

	if minSeason != maxSeason {
		return fmt.Sprintf("S%02d-S%02d", minSeason, maxSeason)
	}

	// Single season: check if episode numbers are contiguous
	nums := make([]int, len(group))
	for i, g := range group {
		nums[i] = g.Number
	}
	sort.Ints(nums)

	contiguous := true
	for i := 1; i < len(nums); i++ {
		if nums[i] != nums[i-1]+1 {
			contiguous = false
			break
		}
	}

	if contiguous {
		return fmt.Sprintf("S%02d E%02d-E%02d", minSeason, nums[0], nums[len(nums)-1])
	}
	return fmt.Sprintf("S%02d (%d eps)", minSeason, len(nums))
}

// FindOrphanedTorrents returns torrents in the gorgon category that are not tracked
// by any episode_torrents.hash or episode_torrents.previous_hash, and are at least minAge old.
func (s *DownloadsService) FindOrphanedTorrents(torrents []schema.CheckTorrentResponse, minAge time.Duration, now time.Time) ([]schema.CheckTorrentResponse, error) {
	hashes := make([]string, 0, len(torrents))
	for _, torrent := range torrents {
		if torrent.Category == gorgonCategory && torrent.Hash != "" {
			hashes = append(hashes, strings.ToLower(torrent.Hash))
		}
	}

	if len(hashes) == 0 {
		return []schema.CheckTorrentResponse{}, nil
	}

	tracked, err := s.trackedHashes(hashes)
	if err != nil {
		return nil, fmt.Errorf("failed to load tracked torrent hashes: %w", err)
	}

	orphans := make([]schema.CheckTorrentResponse, 0)
	for _, torrent := range torrents {
		if torrent.Category != gorgonCategory || torrent.Hash == "" {
			continue
		}
		if _, ok := tracked[strings.ToLower(torrent.Hash)]; ok {
			continue
		}
		if minAge > 0 {
			if torrent.AddedOn <= 0 || now.Sub(time.Unix(torrent.AddedOn, 0)) < minAge {
				continue
			}
		}
		orphans = append(orphans, torrent)
	}

	sort.SliceStable(orphans, func(i, j int) bool {
		return orphans[i].AddedOn < orphans[j].AddedOn
	})

	return orphans, nil
}

func (s *DownloadsService) trackedHashes(hashes []string) (map[string]struct{}, error) {
	if len(hashes) == 0 {
		return map[string]struct{}{}, nil
	}

	query, args, err := sqlx.In(`
		SELECT hash, previous_hash
		FROM episode_torrents
		WHERE LOWER(hash) IN (?) OR (previous_hash != '' AND LOWER(previous_hash) IN (?))
	`, hashes, hashes)
	if err != nil {
		return nil, err
	}

	query = s.db.Rebind(query)
	var rows []struct {
		Hash         string `db:"hash"`
		PreviousHash string `db:"previous_hash"`
	}
	if err := s.db.Select(&rows, query, args...); err != nil {
		return nil, err
	}

	tracked := make(map[string]struct{}, len(rows)*2)
	for _, row := range rows {
		if row.Hash != "" {
			tracked[strings.ToLower(row.Hash)] = struct{}{}
		}
		if row.PreviousHash != "" {
			tracked[strings.ToLower(row.PreviousHash)] = struct{}{}
		}
	}

	return tracked, nil
}
