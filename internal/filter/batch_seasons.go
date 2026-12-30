package filter

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// BatchRelease describes what a batch or season pack title says it contains.
type BatchRelease struct {
	IsBatch bool
	// Seasons lists every regular season named by the title, in ascending order.
	// It is empty when the title does not name a season.
	Seasons []int
	// parts holds the parts (cours) named right after a season, as in "S01 + S02 Cour 2".
	// A season that is not here is in the pack as a whole.
	parts map[int][]int
	// AllSeasons is true for titles such as "Complete Series" that name no season number.
	AllSeasons bool
	// StartEp and EndEp hold an explicit episode range (0 when absent). They are never
	// set when the release covers more than one season.
	StartEp int
	EndEp   int
}

// FirstSeason returns the lowest season of the release, or 0 when none is named.
func (b BatchRelease) FirstSeason() int {
	if len(b.Seasons) == 0 {
		return 0
	}
	return b.Seasons[0]
}

// IsMultiSeason reports whether the release names two or more seasons.
func (b BatchRelease) IsMultiSeason() bool { return len(b.Seasons) > 1 }

var (
	// Episode range that names a season on both ends: S01E01-S03E12, S01E01 to S01E12
	crossSeasonEpRangeRe = regexp.MustCompile(`(?i)\bS(\d{1,2})[\s._\-]?E(\d{1,3})(?:\s*[-–—~]\s*|[\s._]+to[\s._]+)S(\d{1,2})[\s._\-]?E(\d{1,3})\b`)

	// First season of a possible range or list: S01, Season 1, Seasons 1
	seasonSetStartRe = regexp.MustCompile(`(?i)\b(?:s|(seasons?)[\s.\-]*)(\d{1,2})\b`)

	// What may follow the previous season number. All of these are anchored to it.
	// "- S03", "~ Season 3", "to S03"
	seasonRangeNamedRe = regexp.MustCompile(`(?i)^(?:\s*[-–—~]\s*|[\s.]+(?:to|thru|through)[\s.]+)(?:s|seasons?[\s.\-]*)(\d{1,2})\b`)
	// "-03", " to 3". A spaced hyphen is left out because "Season 2 - 03" is an episode.
	seasonRangeBareRe = regexp.MustCompile(`(?i)^(?:[-–—~]|[\s.]+(?:to|thru|through)[\s.]+)(\d{1,2})\b`)
	// "Season 1 ~ 3"
	seasonRangeTildeRe = regexp.MustCompile(`^\s*~\s*(\d{1,2})\b`)
	// "Seasons 1 - 3". The plural makes the spaced hyphen safe.
	seasonRangePluralRe = regexp.MustCompile(`^\s*[-–—]\s*(\d{1,2})\b`)
	// "+S02", " S02", ", Season 2", " and Season 2"
	seasonListNamedRe = regexp.MustCompile(`(?i)^(?:[\s.]*[+&,/][\s.]*(?:and[\s.]+)?|[\s.]+(?:and[\s.]+)?)(?:s|seasons?[\s.\-]*)(\d{1,2})\b`)
	// "+2", " & 2", ", 2", " and 2"
	seasonListBareRe = regexp.MustCompile(`(?i)^(?:[\s.]*[+&,][\s.]*(?:and[\s.]+)?|[\s.]+and[\s.]+)(\d{1,2})\b`)
	// A number followed by one of these counts something else: "Season 1 + 2 OVAs"
	notASeasonCountRe = regexp.MustCompile(`(?i)^[\s.\-]*(?:ovas?|oads?|onas?|movies?|films?|specials?|sp|extras?|bonus|ep|eps|episodes?|parts?|cours?|dis[ck]s?|dvds?|bds?|gb|mb|bits?|fps)\b`)

	// An episode range right after a number: "13-24", "13 ~ 24", "13 to 24"
	episodeRangeTailRe = regexp.MustCompile(`(?i)^(?:\s*[-–—~]\s*|[\s.]+(?:to|thru|through)[\s.]+)\d`)
	// The end of a part written in brackets: "(Cour 2)"
	closingBracketRe = regexp.MustCompile(`^\s*[)\]]`)
	// More parts of the same season: "Part 1 & 2", "Cour 1+2"
	morePartsRe = regexp.MustCompile(`^(?:[\s.]*[+&,\-][\s.]*\d{1,2}\b)+`)

	anyNumberRe = regexp.MustCompile(`\d+`)

	// Files and folders that spell the season: "Season Two", "Second Season"
	wordSeasonRe = regexp.MustCompile(`(?i)\bseason[\s._\-]+(one|two|three|four|five|six|seven|eight|nine|ten)\b|\b(first|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth)[\s._\-]+season\b`)
	seasonWords  = map[string]int{
		"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
		"first": 1, "second": 2, "third": 3, "fourth": 4, "fifth": 5, "sixth": 6, "seventh": 7, "eighth": 8, "ninth": 9, "tenth": 10,
	}

	wholeSeriesRe = regexp.MustCompile(`(?i)\bcomplete[\s._\-]*(?:series|collection)\b`)

	bracketTagRe       = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)
	bareEpisodeFileRe  = regexp.MustCompile(`(?i)^(\d{1,3})(?:v\d+)?$`)
	numberedFolderRe   = regexp.MustCompile(`(?:^|[\s._])(?:[2-9]|[1-3]\d)$`)
	mediaPartFolderRe  = regexp.MustCompile(`(?i)\b(?:dis[ck]|dvd|cd|bd|vol|volume|part|pt|cour)[\s._\-]*\d+$`)
	underscoreReplacer = strings.NewReplacer("_", " ")
)

// detectSeasonSet finds the first range or list of seasons in a title and returns its regular
// seasons in ascending order, with the parts named for each one. It returns nil when the title
// names fewer than two seasons.
func detectSeasonSet(title string) ([]int, map[int][]int) {
	s := underscoreReplacer.Replace(title)

	for _, idx := range seasonSetStartRe.FindAllStringSubmatchIndex(s, -1) {
		plural := idx[2] != -1 && strings.EqualFold(s[idx[2]:idx[3]], "seasons")
		word := idx[2] != -1
		prevText := s[idx[4]:idx[5]]
		prev, _ := strconv.Atoi(prevText)
		seasons := []int{prev}
		rest := s[idx[1]:]

		parts := make(map[int][]int)
		whole := make(map[int]bool)
		readPart := func() (found bool) {
			named, consumed := partsAfterSeason(rest)
			if len(named) > 0 {
				parts[prev] = append(parts[prev], named...)
			} else {
				whole[prev] = true
			}
			rest = rest[consumed:]
			return consumed > 0
		}
		afterPart := readPart()

		for {
			next, isRange, consumed := nextSeasonInSet(rest, prevText, word, plural, afterPart)
			if consumed == 0 {
				break
			}
			n, _ := strconv.Atoi(next)
			if isRange {
				if n <= prev {
					break
				}
				for v := prev + 1; v <= n; v++ {
					seasons = append(seasons, v)
				}
			} else {
				seasons = append(seasons, n)
			}
			prev, prevText = n, next
			rest = rest[consumed:]
			afterPart = readPart()
		}

		if seasons = regularSeasons(seasons); len(seasons) > 1 {
			for season := range whole {
				delete(parts, season)
			}
			if len(parts) == 0 {
				parts = nil
			}
			return seasons, parts
		}
	}
	return nil, nil
}

// partsAfterSeason reads the parts named right after a season, as in "S02 Cour 2" or
// "S02 (Part 1 & 2)". consumed is 0 when no part follows.
func partsAfterSeason(rest string) (parts []int, consumed int) {
	loc := partRe.FindStringIndex(rest)
	if loc == nil || strings.Trim(rest[:loc[0]], " .,-([") != "" {
		return nil, 0
	}
	if ok, part := extractExplicitPart(rest[loc[0]:loc[1]]); ok {
		parts = append(parts, part)
	}
	more := morePartsRe.FindString(rest[loc[1]:])
	for _, number := range anyNumberRe.FindAllString(more, -1) {
		part, _ := strconv.Atoi(number)
		parts = append(parts, part)
	}
	consumed = loc[1] + len(more)
	if strings.ContainsAny(rest[:loc[0]], "([") {
		consumed += len(closingBracketRe.FindString(rest[consumed:]))
	}
	return parts, consumed
}

// namesSeveralSeasons reports whether a name covers two or more seasons.
func namesSeveralSeasons(name string) bool {
	if seasons, _ := detectSeasonSet(name); seasons != nil {
		return true
	}
	release, ok := detectCrossSeasonRange(name)
	return ok && release.IsMultiSeason()
}

// nextSeasonInSet reads the season that continues a range or list right after the previous one.
// consumed is 0 when the set ends here. After a part, a bare number could be another part, so
// only a named season continues the set.
func nextSeasonInSet(rest, prevText string, word, plural, afterPart bool) (number string, isRange bool, consumed int) {
	match := func(re *regexp.Regexp) bool {
		m := re.FindStringSubmatchIndex(rest)
		if m == nil {
			return false
		}
		number, consumed = rest[m[2]:m[3]], m[1]
		return true
	}

	if match(seasonRangeNamedRe) || (!afterPart && (match(seasonRangeBareRe) ||
		(word && match(seasonRangeTildeRe)) || (plural && match(seasonRangePluralRe)))) {
		return number, true, consumed
	}
	if match(seasonListNamedRe) {
		return number, false, consumed
	}
	if !afterPart && match(seasonListBareRe) {
		prev, _ := strconv.Atoi(prevText)
		n, _ := strconv.Atoi(number)
		// "Season 2, 05" is an episode, and "Season 1 + 2 OVAs" is one season with extras.
		paddingChanged := strings.HasPrefix(number, "0") && !strings.HasPrefix(prevText, "0")
		if !plural {
			// "S02, 13-24" and "Season 2, 13" name episodes of one season.
			comma := strings.HasPrefix(strings.TrimLeft(rest, " ."), ",")
			if episodeRangeTailRe.MatchString(rest[consumed:]) || (comma && n != prev+1) {
				return "", false, 0
			}
		}
		if n > prev && !paddingChanged && !notASeasonCountRe.MatchString(rest[consumed:]) {
			return number, false, consumed
		}
	}
	return "", false, 0
}

// regularSeasons sorts seasons and drops duplicates and season 0 (specials).
func regularSeasons(seasons []int) []int {
	out := make([]int, 0, len(seasons))
	for _, s := range seasons {
		if s > 0 {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// detectCrossSeasonRange reads ranges such as S01E01-S03E12.
func detectCrossSeasonRange(sanitized string) (BatchRelease, bool) {
	m := crossSeasonEpRangeRe.FindStringSubmatch(sanitized)
	if m == nil {
		return BatchRelease{}, false
	}
	s1, _ := strconv.Atoi(m[1])
	ep1, _ := strconv.Atoi(m[2])
	s2, _ := strconv.Atoi(m[3])
	ep2, _ := strconv.Atoi(m[4])
	switch {
	case s2 == s1 && ep2 > ep1:
		return batchOf(s1, ep1, ep2), true
	case s2 > s1:
		var seasons []int
		for s := s1; s <= s2; s++ {
			seasons = append(seasons, s)
		}
		return BatchRelease{IsBatch: true, Seasons: regularSeasons(seasons)}, true
	}
	return BatchRelease{}, false
}

// batchOf builds a batch with at most one season. Season 0 means no season was named.
func batchOf(season, startEp, endEp int) BatchRelease {
	b := BatchRelease{IsBatch: true, StartEp: startEp, EndEp: endEp}
	if season > 0 {
		b.Seasons = []int{season}
	}
	return b
}

// ResolveBatchRelease detects a batch and translates its seasons to TVMaze seasons using the
// show's mappings. In a pack with several seasons, every season is translated.
func ResolveBatchRelease(title string, mappings []SeasonMapping) BatchRelease {
	batch := DetectBatch(title)
	if !batch.IsBatch || len(mappings) == 0 {
		return batch
	}
	if batch.IsMultiSeason() {
		var seasons []int
		for _, season := range batch.Seasons {
			if parts := batch.parts[season]; len(parts) > 0 {
				seasons = append(seasons, mapReleaseParts(mappings, season, parts)...)
			} else {
				seasons = append(seasons, MapReleaseSeasons(mappings, []int{season})...)
			}
		}
		batch.Seasons = regularSeasons(seasons)
		return batch
	}
	_, part := ExtractExplicitPart(title)
	if s, start, end, ok := MapBatchToEpisodes(mappings, batch.FirstSeason(), part, batch.StartEp, batch.EndEp); ok {
		return batchOf(s, start, end)
	}
	return batch
}

// MapReleaseSeasons returns the TVMaze seasons contained in the given whole release seasons.
// One release season can hold several TVMaze seasons when it is split in parts.
func MapReleaseSeasons(mappings []SeasonMapping, releaseSeasons []int) []int {
	var out []int
	for _, season := range releaseSeasons {
		keepsNumber := true
		for _, m := range mappings {
			relStart, _ := m.ReleaseEpisodeRange()
			if m.EffectiveReleaseSeason() == season {
				out = append(out, m.TVMazeSeason)
				if m.TVMazeSeason != season && m.ReleasePart == 0 && relStart <= 1 {
					keepsNumber = false // the release season is another TVMaze season
				}
			} else if m.TVMazeSeason == season && m.EffectiveStartEpisode() <= 1 && m.EndEpisode <= 0 {
				keepsNumber = false // the TVMaze season comes from another release season
			}
		}
		if keepsNumber {
			out = append(out, season)
		}
	}
	return regularSeasons(out)
}

// mapReleaseParts returns the TVMaze seasons that hold the given parts of a release season.
func mapReleaseParts(mappings []SeasonMapping, releaseSeason int, parts []int) []int {
	var out []int
	for _, part := range parts {
		found := false
		for _, m := range mappings {
			if m.EffectiveReleaseSeason() == releaseSeason && mappingMatchesReleasePart(mappings, m, part) {
				out = append(out, m.TVMazeSeason)
				found = true
			}
		}
		if !found {
			out = append(out, releaseSeason) // no rule for this part, so the season keeps its number
		}
	}
	return out
}

// batchFolderSeason describes what the folders above a file say about its season.
type batchFolderSeason struct {
	season  int  // the season named by the closest folder, 0 when none is named
	unknown bool // the file is in a pack of several seasons and no folder says which one
}

// readBatchFolderSeason looks for the season of a file in its folders, closest first.
// A folder that names several seasons describes the whole pack, never one file.
func readBatchFolderSeason(dir string) batchFolderSeason {
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	numberedFolder := false
	for i := len(parts) - 1; i >= 0; i-- {
		folder := cleanTokens(numberSeasons(parts[i]))
		if namesSeveralSeasons(folder) {
			return batchFolderSeason{unknown: true}
		}
		if ok, season := extractExplicitSeason(folder); ok {
			return batchFolderSeason{season: season}
		}
		// "Complete Series/Show 2/Show - 05.mkv": the number may be a season, so do not guess.
		if numberedFolder && wholeSeriesRe.MatchString(folder) {
			return batchFolderSeason{unknown: true}
		}
		name := strings.TrimSpace(bracketTagRe.ReplaceAllString(folder, " "))
		if numberedFolderRe.MatchString(name) && !mediaPartFolderRe.MatchString(name) {
			numberedFolder = true
		}
	}
	return batchFolderSeason{}
}

// numberSeasons rewrites a season spelled in a file or folder name with its number, so
// "Show Second Season - 05" reads as "Show Season 2 - 05".
func numberSeasons(name string) string {
	spaced := underscoreReplacer.Replace(name)
	if !wordSeasonRe.MatchString(spaced) {
		return name
	}
	return wordSeasonRe.ReplaceAllStringFunc(spaced, func(match string) string {
		m := wordSeasonRe.FindStringSubmatch(match)
		return fmt.Sprintf("Season %d", seasonWords[strings.ToLower(m[1]+m[2])])
	})
}

// namesOnlyThePack reports whether a file repeats the seasons of the pack without its own,
// as in "Show S01-S03 - 05.mkv". "Show S01-S03 S02E05.mkv" does carry its own season.
func namesOnlyThePack(base string) bool {
	name := sanitizeReleaseName(base)
	if hasOwnSeason, _, _, _ := extractStandardSeasonEp(name); hasOwnSeason {
		return false
	}
	seasons, _ := detectSeasonSet(cleanTokens(name))
	return seasons != nil
}

// expandBareEpisodeFile turns a file named only by its number, such as "05.mkv", into "E05.mkv".
func expandBareEpisodeFile(base string) string {
	ext := filepath.Ext(base)
	stem := strings.TrimSpace(bracketTagRe.ReplaceAllString(strings.TrimSuffix(base, ext), " "))
	if m := bareEpisodeFileRe.FindStringSubmatch(stem); m != nil {
		return fmt.Sprintf("E%s%s", m[1], ext)
	}
	return base
}
