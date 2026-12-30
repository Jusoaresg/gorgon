package filter

import (
	"path/filepath"
	"strconv"
	"strings"
)

// PackEpisode is a TVMaze episode that a pack was downloaded for.
type PackEpisode struct {
	Season int
	Number int
}

// PackReleaseSeasons returns the seasons of a pack as the release numbers them. It joins the
// seasons named by the title with those of the episodes the pack was downloaded for.
func PackReleaseSeasons(title string, episodes []PackEpisode, mappings []SeasonMapping) []int {
	seasons := append([]int(nil), DetectBatch(title).Seasons...)
	for _, ep := range episodes {
		season := ep.Season
		if m, ok := FindMappingForEpisode(mappings, ep.Season, ep.Number); ok && season > 0 {
			season = m.EffectiveReleaseSeason()
		}
		seasons = append(seasons, season)
	}
	return regularSeasons(seasons)
}

// UnclearSeasonFiles returns the files of a pack whose season cannot be told.
//
// A file that names no season normally belongs to season 1. In a pack with several seasons
// that is a wrong guess when its folder carries the number of another season of the pack
// ("Show 2/Show - 05.mkv"), or when two folders have a video for the same episode number.
func UnclearSeasonFiles(videos, subtitles []string, releaseSeasons []int) map[string]bool {
	unclear := make(map[string]bool)
	if len(releaseSeasons) < 2 {
		return unclear
	}

	filesByNumber := make(map[int][]string)
	for _, name := range videos {
		if IsExtraMediaFile(name) || namesSeason(name) {
			continue
		}
		if inNumberedSeasonFolder(name, releaseSeasons) {
			unclear[name] = true
			continue
		}
		if parsed, ok := parseReleaseEpisode(filepath.Base(slashPath(name)), "anime"); ok {
			filesByNumber[parsed.epStart] = append(filesByNumber[parsed.epStart], name)
		}
	}
	for _, names := range filesByNumber {
		if !inSameFolder(names) {
			for _, name := range names {
				unclear[name] = true
			}
		}
	}

	// Subtitles often live in their own folder, so repeated numbers mean nothing for them.
	for _, name := range subtitles {
		if !namesSeason(name) && inNumberedSeasonFolder(name, releaseSeasons) {
			unclear[name] = true
		}
	}
	return unclear
}

func slashPath(path string) string { return strings.ReplaceAll(path, "\\", "/") }

// namesSeason reports whether the file name or one of its folders says the season.
func namesSeason(path string) bool {
	path = slashPath(path)
	return HasExplicitSeason(filepath.Base(path)) || readBatchFolderSeason(filepath.Dir(path)).season > 0
}

// inNumberedSeasonFolder reports whether a folder above the file ends with the number of a
// season of the pack after the first, as in "Show 2".
func inNumberedSeasonFolder(path string, releaseSeasons []int) bool {
	for _, folder := range strings.Split(filepath.Dir(slashPath(path)), "/") {
		number := folderNumber(cleanTokens(folder))
		for _, season := range releaseSeasons {
			if season > 1 && season == number {
				return true
			}
		}
	}
	return false
}

// folderNumber returns the number at the end of a folder name such as "Show 2 [1080p]", or 0.
// "Disc 2" and "Part 2" count something other than seasons.
func folderNumber(folder string) int {
	name := strings.TrimSpace(bracketTagRe.ReplaceAllString(folder, " "))
	if mediaPartFolderRe.MatchString(name) {
		return 0
	}
	number, _ := strconv.Atoi(strings.Trim(numberedFolderRe.FindString(name), " \t._"))
	return number
}

func inSameFolder(paths []string) bool {
	for _, path := range paths[1:] {
		if filepath.Dir(slashPath(path)) != filepath.Dir(slashPath(paths[0])) {
			return false
		}
	}
	return true
}
