package filter

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	// Standard TV patterns: S01E02, S1E2, 1x02, S01.E02, S01E02-E04, S01E02-04
	standardSeasonEpRe = regexp.MustCompile(`(?i)(?:[sS](\d{1,2})[\s._\-]?[eE](\d{1,3})(?:-[eE]?(\d{1,3}))?|(\d{1,2})x(\d{1,3}))`)

	// Universal season patterns: S2, Season 2, Season.2, 2nd Season
	seasonRe = regexp.MustCompile(`(?i)(?:season[.\s_\-]*(\d{1,2})|\b[sS](\d{1,2})\b|(\d{1,2})[.\s_\-]*(?:st|nd|rd|th)?[.\s_\-]*season)`)

	// Explicit cour/part markers: Part 2, Part.2, Pt. 2, Cour 2, 2nd Cour, 2nd Part, Part II
	partRe = regexp.MustCompile(`(?i)(?:\b(?:part|pt|cour)\.?(?:[.\s_\-]*(\d{1,2})|[.\s_\-]+(IV|III|II|V|I))\b|\b(\d{1,2})[.\s_\-]*(?:st|nd|rd|th)[.\s_\-]*(?:part|cour)\b)`)

	// Standard standalone episode patterns (no season prefix): E02, E02-E04, E02-04, Episode 02, Ep. 02
	// Intentionally excludes "Part" so cour markers like "2nd Season Part 2 - 09" are not misread as episode 2.
	standardEpOnlyRe = regexp.MustCompile(`(?i)\b(?:[eE]|ep|episode)[.\s_-]*(\d{1,4})(?:-(?:[eE]|ep|episode)?[.\s_-]*(\d{1,4}))?\b`)

	// Fallback for standard TV miniseries episodes named "Part 01" when no explicit season or other episode marker exists.
	partEpFallbackRe = regexp.MustCompile(`(?i)\bpart[.\s_-]*(\d{1,4})(?:-(?:part)?[.\s_-]*(\d{1,4}))?\b`)

	// Anime episode patterns: " - 12", " - 05v2", " Ep 12", " Episode 12", "[12]"
	// We require a separator like hyphen or "ep"/"episode" before the number to avoid matching years/resolutions.
	animeEpisodeHyphenRe  = regexp.MustCompile(`(?i)(?:[\s_]|^)[-–—]\s*(\d{1,4})(?:v\d+)?(?:\s|\[|\.|\(|$)`)
	animeEpisodeWordRe    = regexp.MustCompile(`(?i)(?:[\s_\[\(]|^)(?:ep|episode)\.?\s*(\d{1,4})(?:v\d+)?(?:\s|\]|\)|\.|\-|$)`)
	animeEpisodeBracketRe = regexp.MustCompile(`\[(\d{1,4})(?:v\d+)?\]`)

	// Strips out bracketed CRC32 hashes like [26EF07AE] or [12345678]
	crcHashRe = regexp.MustCompile(`\[[0-9a-fA-F]{8}\]`)

	// Common non-episode numeric tokens
	resolutionRe = regexp.MustCompile(`(?i)\b(?:2160|1080|720|576|480|360)[pi]\b`)
	yearRe       = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	codecRe      = regexp.MustCompile(`(?i)\b(?:x264|x265|h264|h265|hevc|avc|av1|xvid|10bit|8bit)\b`)
	audioRe      = regexp.MustCompile(`(?i)\b(?:5\.1|7\.1|2\.0|aac|ac3|eac3|dts|flac|opus|mp3)\b`)
)

type parsedRelease struct {
	hasExplicitSeason bool
	season            int
	hasExplicitPart   bool
	part              int
	epStart           int
	epEnd             int
	usedPartAsEp      bool
}

// MatchEpisode checks whether releaseName belongs to the given season and episode.
// If showType is "anime", it supports both standard SxxExx notations and anime notations (e.g. " - 12").
// If no season is specified in the release, it is assumed to be Season 1 only.
func MatchEpisode(releaseName string, season, episode int, showType string) bool {
	return MatchEpisodeWithMappings(releaseName, season, episode, showType, nil)
}

// MatchEpisodeWithMappings checks whether releaseName belongs to the given TVMaze (season, episode),
// taking optional per-show SeasonMappings (for split-cour / Part 2 / remapped seasons) into account.
func MatchEpisodeWithMappings(releaseName string, season, episode int, showType string, mappings []SeasonMapping) bool {
	parsed, ok := parseReleaseEpisode(releaseName, showType)
	if !ok {
		return false
	}

	epEnd := parsed.epEnd
	if epEnd <= 0 {
		epEnd = parsed.epStart
	}

	// 1. If a mapping covers the target TVMaze (season, episode), check against the mapped release coordinates.
	if m, hasMapping := FindMappingForEpisode(mappings, season, episode); hasMapping {
		expSeason, _, expEp := m.MapEpisodeToRelease(episode)
		seasonOK := parsed.season == expSeason && (parsed.hasExplicitSeason || expSeason == 1)
		partOK := mappingMatchesReleasePart(mappings, m, parsed.part)
		epOK := expEp > 0 && expEp >= parsed.epStart && expEp <= epEnd
		if seasonOK && partOK && epOK {
			return true
		}
		// Fall through to canonical TVMaze matching so releases using canonical SxxExx numbering
		// (e.g. "Show.S02E21.1080p.WEB-DL.mkv") still match even when a Part 2 rule is configured.
	}

	// 2. Ownership protection: reject if another mapping claims this release for a different TVMaze episode.
	if isReleaseClaimedByOtherMapping(mappings, season, episode, parsed.season, parsed.part, parsed.epStart, epEnd) {
		return false
	}

	// 3. Canonical match against TVMaze (season, episode).
	if !parsed.hasExplicitSeason && season != 1 {
		return false
	}
	if parsed.season != season {
		return false
	}
	return episode >= parsed.epStart && episode <= epEnd
}

func parseReleaseEpisode(releaseName string, showType string) (parsedRelease, bool) {
	cleanName := sanitizeReleaseName(releaseName)
	if cleanName == "" {
		return parsedRelease{}, false
	}

	// 1. Try standard SxxExx / 1x02 match
	if match, s, epStart, epEnd, matchStart := extractStandardSeasonEpWithIndex(cleanName); match {
		prefix := cleanTokens(cleanName[:matchStart])
		hasPart, part := extractExplicitPart(prefix)
		return parsedRelease{
			hasExplicitSeason: true,
			season:            s,
			hasExplicitPart:   hasPart,
			part:              part,
			epStart:           epStart,
			epEnd:             epEnd,
		}, true
	}

	// Clean out resolutions, codecs, audio tokens, years so numbers are not confused
	cleaned := cleanTokens(cleanName)

	// 2. Check for explicit season in release name (e.g. "Season 2", "S2", "2nd Season")
	hasExplicitSeason, detectedSeason := extractExplicitSeason(cleaned)
	season := 1
	if hasExplicitSeason {
		season = detectedSeason
	}

	// 3. Try unambiguous standalone episode patterns (E05, Ep. 05, Episode 05 — without "Part")
	if match, epStart, epEnd, matchStart := extractStandardEpOnlyWithIndex(cleaned); match {
		hasPart, part := extractExplicitPart(cleaned[:matchStart])
		return parsedRelease{
			hasExplicitSeason: hasExplicitSeason,
			season:            season,
			hasExplicitPart:   hasPart,
			part:              part,
			epStart:           epStart,
			epEnd:             epEnd,
		}, true
	}

	// 4. Anime episode patterns (" - 12", "Ep 12", "[12]")
	if showType == "anime" {
		if ep, matchStart, ok := extractAnimeEpisodeWithIndex(cleaned); ok {
			hasPart, part := extractExplicitPart(cleaned[:matchStart])
			return parsedRelease{
				hasExplicitSeason: hasExplicitSeason,
				season:            season,
				hasExplicitPart:   hasPart,
				part:              part,
				epStart:           ep,
			}, true
		}
		return parsedRelease{}, false
	}

	// 5. Standard TV miniseries fallback: "Chernobyl.Part.01.1080p.mkv" (only when no explicit season)
	if !hasExplicitSeason {
		if match, epStart, epEnd := extractPartEpFallback(cleaned); match {
			return parsedRelease{
				hasExplicitSeason: false,
				season:            1,
				epStart:           epStart,
				epEnd:             epEnd,
				usedPartAsEp:      true,
			}, true
		}
	}

	return parsedRelease{}, false
}

func sanitizeReleaseName(name string) string {
	base := filepath.Base(name)
	ext := filepath.Ext(base)
	if len(ext) > 0 {
		base = strings.TrimSuffix(base, ext)
	}
	// Remove CRC hashes to avoid matching numeric hashes
	base = crcHashRe.ReplaceAllString(base, "")
	return base
}

func cleanTokens(name string) string {
	cleaned := resolutionRe.ReplaceAllString(name, " ")
	cleaned = codecRe.ReplaceAllString(cleaned, " ")
	cleaned = audioRe.ReplaceAllString(cleaned, " ")
	cleaned = yearRe.ReplaceAllString(cleaned, " ")
	return cleaned
}

func extractStandardSeasonEp(name string) (bool, int, int, int) {
	ok, s, epStart, epEnd, _ := extractStandardSeasonEpWithIndex(name)
	return ok, s, epStart, epEnd
}

func extractStandardSeasonEpWithIndex(name string) (bool, int, int, int, int) {
	matches := standardSeasonEpRe.FindAllStringSubmatchIndex(name, -1)
	if len(matches) == 0 {
		return false, 0, 0, 0, 0
	}

	// Use the last match if multiple (usually filename at the end is most specific)
	idx := matches[len(matches)-1]
	matchStart := idx[0]
	group := func(n int) string {
		if idx[2*n] == -1 || idx[2*n+1] == -1 {
			return ""
		}
		return name[idx[2*n]:idx[2*n+1]]
	}

	if g1, g2 := group(1), group(2); g1 != "" && g2 != "" {
		s, _ := strconv.Atoi(g1)
		epStart, _ := strconv.Atoi(g2)
		epEnd := 0
		if g3 := group(3); g3 != "" {
			epEnd, _ = strconv.Atoi(g3)
		}
		return true, s, epStart, epEnd, matchStart
	} else if g4, g5 := group(4), group(5); g4 != "" && g5 != "" {
		s, _ := strconv.Atoi(g4)
		ep, _ := strconv.Atoi(g5)
		return true, s, ep, 0, matchStart
	}

	return false, 0, 0, 0, 0
}

// ExtractExplicitSeason extracts an explicit season indicator (e.g. "Season 2", "S02", "2nd Season")
// from a release or directory name after stripping common media tokens.
func ExtractExplicitSeason(name string) (bool, int) {
	cleaned := cleanTokens(sanitizeReleaseName(name))
	return extractExplicitSeason(cleaned)
}

func extractExplicitSeason(name string) (bool, int) {
	seasonMatches := seasonRe.FindAllStringSubmatch(name, -1)
	for _, sm := range seasonMatches {
		for i := 1; i <= 3; i++ {
			if sm[i] != "" {
				s, err := strconv.Atoi(sm[i])
				if err == nil && s > 0 {
					return true, s
				}
			}
		}
	}
	return false, 0
}

// ExtractExplicitPart extracts an explicit cour/part indicator (e.g. "Part 2", "Cour 2", "2nd Cour",
// "Pt. 2", "Part II") from the portion of a release name before any episode marker.
func ExtractExplicitPart(name string) (bool, int) {
	cleanName := sanitizeReleaseName(name)
	if cleanName == "" {
		return false, 0
	}
	if match, _, _, _, matchStart := extractStandardSeasonEpWithIndex(cleanName); match {
		return extractExplicitPart(cleanTokens(cleanName[:matchStart]))
	}
	cleaned := cleanTokens(cleanName)
	if match, _, _, matchStart := extractStandardEpOnlyWithIndex(cleaned); match {
		return extractExplicitPart(cleaned[:matchStart])
	}
	if _, matchStart, ok := extractAnimeEpisodeWithIndex(cleaned); ok {
		return extractExplicitPart(cleaned[:matchStart])
	}
	return extractExplicitPart(cleaned)
}

// ExtractExplicitPartFromPath checks if a path or folder name contains an explicit cour/part
// marker such as "Part 2", "Cour 2", or "2nd Cour".
func ExtractExplicitPartFromPath(name string) (int, bool) {
	if ok, p := extractExplicitPart(cleanTokens(name)); ok {
		return p, true
	}
	return 0, false
}

// HasExplicitPart reports whether releaseName specifies an explicit cour/part marker.
func HasExplicitPart(releaseName string) bool {
	ok, _ := ExtractExplicitPart(releaseName)
	return ok
}

func extractExplicitPart(name string) (bool, int) {
	partMatches := partRe.FindAllStringSubmatch(name, -1)
	for _, pm := range partMatches {
		if pm[1] != "" {
			if p, err := strconv.Atoi(pm[1]); err == nil && p > 0 {
				return true, p
			}
		}
		if pm[2] != "" {
			if p := parseRomanPart(pm[2]); p > 0 {
				return true, p
			}
		}
		if pm[3] != "" {
			if p, err := strconv.Atoi(pm[3]); err == nil && p > 0 {
				return true, p
			}
		}
	}
	return false, 0
}

func parseRomanPart(roman string) int {
	switch strings.ToUpper(strings.TrimSpace(roman)) {
	case "I":
		return 1
	case "II":
		return 2
	case "III":
		return 3
	case "IV":
		return 4
	case "V":
		return 5
	default:
		return 0
	}
}

func extractStandardEpOnly(name string) (bool, int, int) {
	ok, epStart, epEnd, _ := extractStandardEpOnlyWithIndex(name)
	return ok, epStart, epEnd
}

func extractStandardEpOnlyWithIndex(name string) (bool, int, int, int) {
	matches := standardEpOnlyRe.FindAllStringSubmatchIndex(name, -1)
	if len(matches) == 0 {
		return false, 0, 0, 0
	}

	// Use the last match if multiple
	idx := matches[len(matches)-1]
	matchStart := idx[0]
	if idx[2] != -1 && idx[3] != -1 {
		epStart, _ := strconv.Atoi(name[idx[2]:idx[3]])
		epEnd := 0
		if idx[4] != -1 && idx[5] != -1 {
			epEnd, _ = strconv.Atoi(name[idx[4]:idx[5]])
		}
		return true, epStart, epEnd, matchStart
	}

	return false, 0, 0, 0
}

func extractPartEpFallback(name string) (bool, int, int) {
	matches := partEpFallbackRe.FindAllStringSubmatch(name, -1)
	if len(matches) == 0 {
		return false, 0, 0
	}

	match := matches[len(matches)-1]
	if match[1] != "" {
		epStart, _ := strconv.Atoi(match[1])
		epEnd := 0
		if match[2] != "" {
			epEnd, _ = strconv.Atoi(match[2])
		}
		return true, epStart, epEnd
	}
	return false, 0, 0
}

func extractAnimeEpisodeWithIndex(name string) (int, int, bool) {
	// 1. Try " - 12" style (most common in Erai-raws, SubsPlease, HorribleSubs, etc.)
	if idx := animeEpisodeHyphenRe.FindStringSubmatchIndex(name); len(idx) >= 4 && idx[2] != -1 {
		if ep, err := strconv.Atoi(name[idx[2]:idx[3]]); err == nil {
			return ep, idx[0], true
		}
	}

	// 2. Try "Episode 12" or "Ep. 12" style
	if idx := animeEpisodeWordRe.FindStringSubmatchIndex(name); len(idx) >= 4 && idx[2] != -1 {
		if ep, err := strconv.Atoi(name[idx[2]:idx[3]]); err == nil {
			return ep, idx[0], true
		}
	}

	// 3. Try "[12]" style
	if idx := animeEpisodeBracketRe.FindStringSubmatchIndex(name); len(idx) >= 4 && idx[2] != -1 {
		if ep, err := strconv.Atoi(name[idx[2]:idx[3]]); err == nil {
			return ep, idx[0], true
		}
	}

	return 0, 0, false
}

// ExtractExplicitSeasonFromPath checks if a path or folder name contains an explicit season
// marker such as "Season 2", "S02", or "2nd Season".
func ExtractExplicitSeasonFromPath(name string) (int, bool) {
	if ok, s := extractExplicitSeason(name); ok {
		return s, true
	}
	return 0, false
}

// HasExplicitSeason checks whether releaseName already specifies a season (via SxxExx or Season X).
func HasExplicitSeason(releaseName string) bool {
	cleanName := sanitizeReleaseName(releaseName)
	if cleanName == "" {
		return false
	}
	if ok, _, _, _ := extractStandardSeasonEp(cleanName); ok {
		return true
	}
	cleaned := cleanTokens(cleanName)
	ok, _ := extractExplicitSeason(cleaned)
	return ok
}

// ExtractAbsoluteEpisode extracts an absolute episode number from an anime-style filename
// when no explicit season or cour/part >= 2 is present (e.g. "Naruto - 105.mkv" -> 105).
func ExtractAbsoluteEpisode(releaseName string) (int, bool) {
	cleanName := sanitizeReleaseName(releaseName)
	if cleanName == "" {
		return 0, false
	}
	if ok, _, _, _ := extractStandardSeasonEp(cleanName); ok {
		return 0, false
	}
	cleaned := cleanTokens(cleanName)
	if hasSeason, _ := extractExplicitSeason(cleaned); hasSeason {
		return 0, false
	}

	if ok, epStart, epEnd, matchStart := extractStandardEpOnlyWithIndex(cleaned); ok && epStart > 0 && epEnd == 0 {
		if hasPart, part := extractExplicitPart(cleaned[:matchStart]); hasPart && part >= 2 {
			return 0, false
		}
		return epStart, true
	}
	if ep, matchStart, ok := extractAnimeEpisodeWithIndex(cleaned); ok && ep > 0 {
		if hasPart, part := extractExplicitPart(cleaned[:matchStart]); hasPart && part >= 2 {
			return 0, false
		}
		return ep, true
	}
	return 0, false
}
