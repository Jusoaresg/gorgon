package filter

import (
	"path/filepath"
	"strings"
)

// PackEpisode is a TVMaze episode that a pack may contain.
type PackEpisode struct {
	Season int
	Number int
}

// UnclearSeasonFiles returns the files of a pack whose season cannot be told.
//
// A file that names no season normally belongs to season 1. In a pack with several seasons that
// is a guess, and a wrong one puts the video in the wrong episode, so those files are unclear.
// The pack has several seasons when its title, its episodes or its files say so, as numbered by
// the release. For a complete series, episodes must hold the whole show and not only what the
// user chose.
func UnclearSeasonFiles(files []string, title string, episodes []PackEpisode, mappings []SeasonMapping) map[string]bool {
	seasons := append([]int(nil), DetectBatch(title).Seasons...)
	for _, ep := range episodes {
		season := ep.Season
		if m, ok := FindMappingForEpisode(mappings, ep.Season, ep.Number); ok {
			season = m.EffectiveReleaseSeason()
		}
		seasons = append(seasons, season)
	}

	unclear := make(map[string]bool)
	for _, file := range files {
		if IsExtraMediaFile(file) {
			continue
		}
		season, named := batchFileSeason(file)
		if named {
			seasons = append(seasons, season)
		} else {
			unclear[file] = true
		}
	}
	if len(regularSeasons(seasons)) < 2 {
		return nil
	}
	return unclear
}

// batchFileSeason returns the season written in the file name or in one of its folders.
func batchFileSeason(path string) (season int, named bool) {
	path = strings.ReplaceAll(path, "\\", "/")
	base := filepath.Base(path)
	if ok, s, _, _ := extractStandardSeasonEp(sanitizeReleaseName(base)); ok {
		return s, true
	}
	if ok, s := ExtractExplicitSeason(base); ok {
		return s, true
	}
	season = readBatchFolderSeason(filepath.Dir(path)).season
	return season, season > 0
}
