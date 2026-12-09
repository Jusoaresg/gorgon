package library

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	episodeEvents "github.com/jusoaresg/gorgon/internal/episode/events"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	"github.com/jusoaresg/gorgon/internal/filter"
	showService "github.com/jusoaresg/gorgon/internal/show/service"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showSeasonMappingsModel "github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	showSeasonMappingsRepository "github.com/jusoaresg/gorgon/internal/show_season_mappings/repository"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
	"github.com/jusoaresg/gorgon/utils"
)

type MatchedFile struct {
	FilePath    string `json:"file_path"`
	FileName    string `json:"file_name"`
	Size        int64  `json:"size"`
	EpisodeID   int64  `json:"episode_id"`
	Season      int    `json:"season"`
	Number      int    `json:"number"`
	EpisodeName string `json:"episode_name"`
	IsSubtitle  bool   `json:"is_subtitle"`
}

type ScanResult struct {
	ShowID          int64         `json:"show_id"`
	ShowName        string        `json:"show_name"`
	ShowFolder      string        `json:"show_folder"`
	FolderFound     bool          `json:"folder_found"`
	DryRun          bool          `json:"dry_run"`
	ScannedFiles    int           `json:"scanned_files"`
	MatchedEpisodes int           `json:"matched_episodes"`
	UpdatedEpisodes int           `json:"updated_episodes"`
	SkippedExisting int           `json:"skipped_existing"`
	MatchedFiles    []MatchedFile `json:"matched_files"`
	UnmatchedFiles  []string      `json:"unmatched_files"`
}

type Scanner struct {
	db                 *sqlx.DB
	logger             *slog.Logger
	aggregator         *showService.ShowAggregatorService
	episodeRepo        episodeRepository.EpisodeRepositoryInterface
	episodeContentRepo epContentRepository.EpisodeContentRepository
}

func NewScanner(db *sqlx.DB, logger *slog.Logger) *Scanner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scanner{
		db:                 db,
		logger:             logger.WithGroup("libraryScanner"),
		aggregator:         showService.NewShowAggregatorServiceWithDb(db),
		episodeRepo:        episodeRepository.NewEpisodeRepository(db),
		episodeContentRepo: epContentRepository.NewEpisodeContentRepository(db),
	}
}

// ScanShow scans showsFolder (or cfg.ShowsFolder when empty) for media files belonging to showID,
// matches them to episodes in the database, and optionally persists episode_contents + DOWNLOADED tracking.
func (s *Scanner) ScanShow(showID int64, showsFolder string, dryRun bool) (ScanResult, error) {
	agg, err := s.aggregator.GetShowWithRelationsById(showID)
	if err != nil {
		return ScanResult{}, fmt.Errorf("failed to load show %d: %w", showID, err)
	}

	result := ScanResult{
		ShowID:         agg.Show.ID,
		ShowName:       agg.Show.Name,
		DryRun:         dryRun,
		MatchedFiles:   []MatchedFile{},
		UnmatchedFiles: []string{},
	}

	if strings.TrimSpace(showsFolder) == "" {
		cfg, cfgErr := config.LoadConfig()
		if cfgErr != nil || cfg == nil || strings.TrimSpace(cfg.ShowsFolder) == "" {
			return result, nil
		}
		showsFolder = cfg.ShowsFolder
	}

	showFolder, found := FindShowFolder(showsFolder, agg.Show.Name, agg.ShowAliases)
	if !found {
		return result, nil
	}
	result.ShowFolder = showFolder
	result.FolderFound = true

	discovered, err := walkMediaFiles(showFolder)
	if err != nil {
		return result, fmt.Errorf("failed to walk show folder %s: %w", showFolder, err)
	}
	result.ScannedFiles = len(discovered)
	if len(discovered) == 0 {
		return result, nil
	}

	showType := agg.Settings.ShowType
	if showType == "" {
		showType = showSettingsModel.ShowTypeStandard
	}

	var seasonMappings []filter.SeasonMapping
	if s.db != nil {
		mappingsRepo := showSeasonMappingsRepository.NewShowSeasonMappingsRepository(s.db)
		if rows, mErr := mappingsRepo.GetByShowID(agg.Show.ID); mErr == nil {
			seasonMappings = showSeasonMappingsModel.ToFilterMappings(rows)
		}
	}

	episodes := make([]episodeModel.Episode, len(agg.Episodes))
	copy(episodes, agg.Episodes)
	sort.Slice(episodes, func(i, j int) bool {
		if episodes[i].Season != episodes[j].Season {
			return episodes[i].Season < episodes[j].Season
		}
		return episodes[i].Number < episodes[j].Number
	})

	epByID := make(map[int64]episodeModel.Episode, len(episodes))
	absMap := make(map[int]episodeModel.Episode, len(episodes))
	absIndex := 0
	for _, ep := range episodes {
		epByID[ep.ID] = ep
		if ep.Season > 0 {
			absIndex++
			absMap[absIndex] = ep
		}
	}

	filesByEpisode := make(map[int64][]discoveredFile)
	for _, f := range discovered {
		matchedEps := matchFileToEpisodes(f, episodes, absMap, showType, seasonMappings)
		if len(matchedEps) == 0 {
			result.UnmatchedFiles = append(result.UnmatchedFiles, f.relPath)
			continue
		}
		for _, ep := range matchedEps {
			filesByEpisode[ep.ID] = append(filesByEpisode[ep.ID], f)
		}
	}

	sort.Strings(result.UnmatchedFiles)

	// Process episodes in deterministic (season, number) order.
	for _, ep := range episodes {
		candidates, ok := filesByEpisode[ep.ID]
		if !ok || len(candidates) == 0 {
			continue
		}

		rawContents := make([]epContentModel.EpisodeContent, 0, len(candidates))
		for _, c := range candidates {
			rawContents = append(rawContents, epContentModel.EpisodeContent{
				EpisodeId: ep.ID,
				Name:      c.baseName,
				FilePath:  c.absPath,
				Size:      float64(c.size),
			})
		}

		filtered := utils.FilterMediaContents(rawContents)
		if !hasVideoContent(filtered) {
			for _, c := range candidates {
				result.UnmatchedFiles = append(result.UnmatchedFiles, c.relPath)
			}
			continue
		}

		if ep.Tracking == episodeModel.TrackingDownloaded && s.hasValidEpisodeContents(ep.ID) {
			result.SkippedExisting++
			continue
		}

		result.MatchedEpisodes++
		for _, fc := range filtered {
			result.MatchedFiles = append(result.MatchedFiles, MatchedFile{
				FilePath:    fc.FilePath,
				FileName:    fc.Name,
				Size:        int64(fc.Size),
				EpisodeID:   ep.ID,
				Season:      ep.Season,
				Number:      ep.Number,
				EpisodeName: ep.Name,
				IsSubtitle:  utils.IsSubtitleFile(fc.Name),
			})
		}

		if dryRun {
			continue
		}

		if err := s.persistMatchedEpisode(ep, filtered); err != nil {
			s.logger.Error("failed to persist scanned episode",
				slog.Int64("show_id", agg.Show.ID),
				slog.Int64("episode_id", ep.ID),
				slog.String("error", err.Error()),
			)
			return result, err
		}

		result.UpdatedEpisodes++
		episodeEvents.EmitEpisodeTrackingUpdatedEvent(ep.ID, episodeModel.TrackingDownloaded, "")
	}

	sort.Strings(result.UnmatchedFiles)
	return result, nil
}

func (s *Scanner) hasValidEpisodeContents(episodeID int64) bool {
	contents, err := s.episodeContentRepo.ListByEpisodeId(episodeID)
	if err != nil || len(contents) == 0 {
		return false
	}
	for _, c := range contents {
		if c.FilePath != "" && utils.FileExists(c.FilePath) {
			return true
		}
	}
	return false
}

func (s *Scanner) persistMatchedEpisode(ep episodeModel.Episode, contents []epContentModel.EpisodeContent) error {
	tx, err := s.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := s.episodeContentRepo.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
		return err
	}

	for _, c := range contents {
		c.EpisodeId = ep.ID
		if _, err := s.episodeContentRepo.CreateTx(tx, c); err != nil {
			return err
		}
	}

	ep.Tracking = episodeModel.TrackingDownloaded
	if err := s.episodeRepo.UpdateTx(tx, ep); err != nil {
		return err
	}

	return tx.Commit()
}

// FindShowFolder locates a show's directory inside showsFolder using ShowFolderPath first,
// then falling back to case-insensitive and normalized-title matching across show name and aliases.
func FindShowFolder(showsFolder, showName string, aliases []showAliasModel.ShowAlias) (string, bool) {
	if strings.TrimSpace(showsFolder) == "" || strings.TrimSpace(showName) == "" {
		return "", false
	}

	// 1. Direct normalized path via utils.ShowFolderPath
	if exactPath, err := utils.ShowFolderPath(showsFolder, showName); err == nil {
		if info, statErr := os.Stat(exactPath); statErr == nil && info.IsDir() {
			return exactPath, true
		}
	}

	// 2. Direct un-normalized path
	if rawPath, err := filepath.Abs(filepath.Join(showsFolder, showName)); err == nil {
		if info, statErr := os.Stat(rawPath); statErr == nil && info.IsDir() {
			return rawPath, true
		}
	}

	entries, err := os.ReadDir(showsFolder)
	if err != nil {
		return "", false
	}

	candidates := make([]string, 0, 2+len(aliases)*2)
	addCandidate := func(name string) {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return
		}
		candidates = append(candidates, trimmed)
		if norm := utils.NormalizeFileName(trimmed); norm != trimmed {
			candidates = append(candidates, norm)
		}
	}
	addCandidate(showName)
	for _, a := range aliases {
		addCandidate(a.Alias)
	}

	// 3. Case-insensitive exact folder name match
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		for _, cand := range candidates {
			if strings.EqualFold(entry.Name(), cand) {
				if abs, absErr := filepath.Abs(filepath.Join(showsFolder, entry.Name())); absErr == nil {
					return abs, true
				}
			}
		}
	}

	// 4. Normalized title match (ignores punctuation/separators/case)
	normCandidates := make(map[string]struct{}, len(candidates))
	for _, cand := range candidates {
		if n := utils.NormalizeTitle(cand); n != "" {
			normCandidates[n] = struct{}{}
		}
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		entryNorm := utils.NormalizeTitle(entry.Name())
		if entryNorm == "" {
			continue
		}
		if _, ok := normCandidates[entryNorm]; ok {
			if abs, absErr := filepath.Abs(filepath.Join(showsFolder, entry.Name())); absErr == nil {
				return abs, true
			}
		}
	}

	return "", false
}

type discoveredFile struct {
	absPath      string
	relPath      string
	baseName     string
	size         int64
	folderSeason int
	folderPart   int
}

func walkMediaFiles(showFolder string) ([]discoveredFile, error) {
	var files []discoveredFile

	err := filepath.WalkDir(showFolder, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != showFolder && strings.EqualFold(strings.TrimSpace(d.Name()), "sample") {
				return filepath.SkipDir
			}
			return nil
		}

		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return nil
		}

		relPath, err := filepath.Rel(showFolder, path)
		if err != nil {
			relPath = d.Name()
		}

		if utils.IsInSampleDir(relPath) {
			return nil
		}

		baseName := d.Name()
		if !utils.IsMediaFile(baseName) {
			return nil
		}
		if utils.IsVideoFile(baseName) && utils.HasSampleToken(baseName) {
			return nil
		}

		absPath, err := filepath.Abs(path)
		if err != nil {
			absPath = path
		}

		folderSeason := 0
		folderPart := 0
		relDir := filepath.Dir(relPath)
		if relDir != "." && relDir != "" {
			if s, ok := filter.ExtractExplicitSeasonFromPath(relDir); ok {
				folderSeason = s
			}
			if p, ok := filter.ExtractExplicitPartFromPath(relDir); ok {
				folderPart = p
			}
		}

		files = append(files, discoveredFile{
			absPath:      absPath,
			relPath:      filepath.ToSlash(relPath),
			baseName:     baseName,
			size:         info.Size(),
			folderSeason: folderSeason,
			folderPart:   folderPart,
		})
		return nil
	})

	return files, err
}

func matchFileToEpisodes(
	f discoveredFile,
	episodes []episodeModel.Episode,
	absMap map[int]episodeModel.Episode,
	showType string,
	mappings []filter.SeasonMapping,
) []episodeModel.Episode {
	var prefixParts []string
	if f.folderSeason > 0 && !filter.HasExplicitSeason(f.baseName) {
		prefixParts = append(prefixParts, fmt.Sprintf("Season %d", f.folderSeason))
	}
	if f.folderPart > 0 && !filter.HasExplicitPart(f.baseName) {
		prefixParts = append(prefixParts, fmt.Sprintf("Part %d", f.folderPart))
	}
	matchName := f.baseName
	if len(prefixParts) > 0 {
		matchName = strings.Join(prefixParts, " ") + " " + f.baseName
	}

	var matched []episodeModel.Episode
	for _, ep := range episodes {
		if filter.MatchEpisodeWithMappings(matchName, ep.Season, ep.Number, showType, mappings) {
			matched = append(matched, ep)
		}
	}
	if len(matched) > 0 {
		return matched
	}

	// Absolute numbering fallback for anime (e.g. "Naruto - 105.mkv" -> Season 2 Ep X)
	if showType == showSettingsModel.ShowTypeAnime && f.folderPart < 2 {
		if absEp, ok := filter.ExtractAbsoluteEpisode(f.baseName); ok {
			if ep, exists := absMap[absEp]; exists {
				return []episodeModel.Episode{ep}
			}
		}
	}

	return nil
}

func hasVideoContent(contents []epContentModel.EpisodeContent) bool {
	for _, c := range contents {
		if utils.IsVideoFile(c.Name) {
			return true
		}
	}
	return false
}
