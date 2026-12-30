package filter

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	// Known media/torrent extensions to strip from release titles without mangling scene names like ".WEB-DL"
	knownReleaseExts = map[string]bool{
		".mkv": true, ".mp4": true, ".avi": true, ".m4v": true, ".ts": true,
		".webm": true, ".mov": true, ".wmv": true,
		".srt": true, ".ass": true, ".ssa": true, ".sub": true, ".vtt": true, ".idx": true,
		".torrent": true, ".nzb": true,
	}

	// Standard season + episode range: S01E01-E12, S01E01-12, S01E01~E12, S01E01~12, S01.E01-E12
	batchSeasonEpRangeRe = regexp.MustCompile(`(?i)\b[sS](\d{1,2})[\s._\-]?[eE](\d{1,3})\s*[-–—~]\s*[eE]?(\d{1,3})\b`)

	// Explicit episode-word range: E01-E12, E01-12, Ep 01-12, Episode 01-12, Episodes 01~12
	batchEpWordRangeRe = regexp.MustCompile(`(?i)\b(?:[eE]|ep\.?|episodes?)[\s._\-]*(\d{1,4})\s*[-–—~]\s*(?:[eE]|ep\.?|episodes?)?[\s._\-]*(\d{1,4})\b`)

	// Bare numeric episode range: 01-12, 01~12, 01 ~ 12, (01 - 12), [01 - 12]
	// Avoid matching unbracketed "Title 3 - 05" where " - " separates title number from single episode number.
	batchBareRangeRe = regexp.MustCompile(`(?:(?:^|[\s._\[\(\-])(\d{1,4})(?:[-–—~]|\s*~\s*)(\d{1,4})(?:$|[\s._\]\)\-])|[\[\(]\s*(\d{1,4})\s*[-–—]\s*(\d{1,4})\s*[\]\)])`)

	// Volume range: Vol.1-3, Vol 01-06, Volume 1-4
	batchVolRangeRe = regexp.MustCompile(`(?i)\bvol(?:ume)?s?\.?[\s._\-]*(\d{1,3})\s*[-–—~]\s*(?:vol(?:ume)?\.?[\s._\-]*)?(\d{1,3})\b`)

	// Explicit batch / pack keywords
	batchKeywordRe = regexp.MustCompile(`(?i)(?:\[\s*batch\s*\]|\(\s*batch\s*\)|\bbatch\b|\bcomplete(?:\s+series|\s+season|\s+collection)?\b|\bseason[\s._\-]*pack\b|\bfull[\s._\-]*season\b|\bbd[\s._\-]*box\b|\bblu-?ray[\s._\-]*box\b|\bbox[\s._\-]*set\b)`)

	// Additional non-episode numeric patterns to strip before checking bare ranges
	bitDepthRe     = regexp.MustCompile(`(?i)\b(?:10|8)[\s._\-]*bit\b`)
	hCodecDotRe    = regexp.MustCompile(`(?i)\b[hx][\s._\-]*(?:264|265)\b`)
	audioChannelRe = regexp.MustCompile(`(?i)\b(?:ddp?|aac|ac3|eac3|dts|flac|opus)?[\s._\-]*(?:5|7|2)[\s._\-](?:1|0)\b`)

	// Extra/special media file patterns
	seasonZeroRe         = regexp.MustCompile(`(?i)\b[sS]00[\s._\-]?[eE]\d{1,3}\b`)
	nonZeroSeasonEpRe    = regexp.MustCompile(`(?i)\b[sS](?:0?[1-9]|[1-9]\d)[\s._\-]?[eE]\d{1,3}\b`)
	alwaysExtraFileRe    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:ncop|nced|creditless|clean[\s._\-]*(?:op|ed|opening|ending)|sample)(?:[\s._\-\]\)\d]|$)`)
	standaloneExtraFileRe = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:(?:op|ed|pv|cm|sp|ova|oad)\d{0,2}|menu\d*|trailer\d*|preview\d*|teaser\d*|specials?|bonus|extras?|recap)(?:[\s._\-\]\)]|$)`)

	extraDirNames = map[string]bool{
		"extra": true, "extras": true,
		"special": true, "specials": true,
		"ncop": true, "nced": true, "op": true, "ed": true, "oped": true, "op-ed": true,
		"bonus": true, "sp": true, "sps": true,
		"ova": true, "ovas": true, "oad": true, "oads": true,
		"menu": true, "menus": true,
		"pv": true, "cm": true, "pvs": true, "cms": true,
		"sample": true, "samples": true,
		"featurette": true, "featurettes": true,
		"trailer": true, "trailers": true,
		"credits": true, "creditless": true,
		"cds": true, "scans": true, "ost": true,
	}
)

func sanitizeTitleForBatch(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(s))
	if knownReleaseExts[ext] {
		s = strings.TrimSuffix(s, filepath.Ext(s))
	}
	s = crcHashRe.ReplaceAllString(s, " ")
	return s
}

func cleanBatchNoise(s string) string {
	cleaned := cleanTokens(s)
	cleaned = bitDepthRe.ReplaceAllString(cleaned, " ")
	cleaned = hCodecDotRe.ReplaceAllString(cleaned, " ")
	cleaned = audioChannelRe.ReplaceAllString(cleaned, " ")
	return cleaned
}

// IsBatchRelease detects whether a release title represents a batch / season pack / multi-episode range.
// Returns:
//   - isBatch: true if the release is a batch or season pack
//   - season: detected season number (0 if not explicitly specified)
//   - startEp, endEp: detected episode range (0, 0 if not an explicit episode range)
//
// It only reports the first season of a pack. Use DetectBatch to get all of them.
func IsBatchRelease(title string) (isBatch bool, season int, startEp int, endEp int) {
	batch := DetectBatch(title)
	return batch.IsBatch, batch.FirstSeason(), batch.StartEp, batch.EndEp
}

// DetectBatch detects whether a release title is a batch, season pack or episode range,
// and which seasons and episodes it covers.
func DetectBatch(title string) BatchRelease {
	sanitized := sanitizeTitleForBatch(title)
	if sanitized == "" {
		return BatchRelease{}
	}

	cleaned := cleanBatchNoise(sanitized)
	hasExplicitSeason, explicitSeason := extractExplicitSeason(cleaned)

	// 1. Standard S01E01-E12 / S01E01-12 / S01E01~12
	if m := batchSeasonEpRangeRe.FindStringSubmatch(sanitized); len(m) > 3 {
		s, _ := strconv.Atoi(m[1])
		ep1, _ := strconv.Atoi(m[2])
		ep2, _ := strconv.Atoi(m[3])
		if ep2 > ep1 {
			return batchOf(s, ep1, ep2)
		}
	}

	// 2. Several seasons: S01E01-S03E12, S01-S03, S01-03, Seasons 1 to 3, S01+S02, Season 1 & 2
	if batch, ok := detectCrossSeasonRange(sanitized); ok {
		return batch
	}
	if seasons, parts := detectSeasonSet(cleaned); seasons != nil {
		return BatchRelease{IsBatch: true, Seasons: seasons, parts: parts}
	}

	// 3. Explicit episode word range: E01-E12, Ep 01-12, Episode 01-12
	if m := batchEpWordRangeRe.FindStringSubmatch(cleaned); len(m) > 2 {
		ep1, _ := strconv.Atoi(m[1])
		ep2, _ := strconv.Atoi(m[2])
		if ep2 > ep1 {
			s := 0
			if hasExplicitSeason {
				s = explicitSeason
			}
			return batchOf(s, ep1, ep2)
		}
	}

	// 4. Volume range: Vol.1-3 (must be checked before bare numeric range so ".1-3" is not treated as E01-E03)
	if m := batchVolRangeRe.FindStringSubmatch(cleaned); len(m) > 2 {
		v1, _ := strconv.Atoi(m[1])
		v2, _ := strconv.Atoi(m[2])
		if v2 > v1 {
			s := 0
			if hasExplicitSeason {
				s = explicitSeason
			}
			return batchOf(s, 0, 0)
		}
	}

	// 5. Bare numeric episode range: 01-12, 01~12, (01-12), [01-12]
	if ep1, ep2, ok := extractBareEpisodeRange(cleaned); ok {
		s := 0
		if hasExplicitSeason {
			s = explicitSeason
		}
		return batchOf(s, ep1, ep2)
	}

	// 6. Explicit batch / pack keywords: [Batch], (Batch), Complete, Season Pack, BD Box, etc.
	if batchKeywordRe.MatchString(sanitized) {
		if hasExplicitSeason {
			return batchOf(explicitSeason, 0, 0)
		}
		batch := batchOf(0, 0, 0)
		batch.AllSeasons = wholeSeriesRe.MatchString(sanitized) && !hasSingleEpisodeIndicator(sanitized, cleaned)
		return batch
	}

	// 7. Standalone season without any single-episode indicator (e.g. "Show.S01.1080p.BluRay", "Show Season 2 [1080p]")
	if hasExplicitSeason && !hasSingleEpisodeIndicator(sanitized, cleaned) {
		return batchOf(explicitSeason, 0, 0)
	}

	return BatchRelease{}
}

func extractBareEpisodeRange(cleaned string) (int, int, bool) {
	matches := batchBareRangeRe.FindAllStringSubmatch(cleaned, -1)
	for _, m := range matches {
		if len(m) < 5 {
			continue
		}
		raw1, raw2 := m[1], m[2]
		if raw1 == "" && raw2 == "" {
			raw1, raw2 = m[3], m[4]
		}
		ep1, err1 := strconv.Atoi(raw1)
		ep2, err2 := strconv.Atoi(raw2)
		if err1 != nil || err2 != nil {
			continue
		}
		if ep2 <= ep1 {
			continue
		}
		// Reject implausible ranges (years, resolutions, hashes)
		if ep1 >= 1900 || ep2 >= 1900 || ep2 > 1500 {
			continue
		}
		// Reject common resolution pairs like 720-1080
		if (ep1 == 480 || ep1 == 720 || ep1 == 1080) && (ep2 == 720 || ep2 == 1080 || ep2 == 2160) {
			continue
		}
		return ep1, ep2, true
	}
	return 0, 0, false
}

func hasSingleEpisodeIndicator(sanitized, cleaned string) bool {
	if match, _, _, _ := extractStandardSeasonEp(sanitized); match {
		return true
	}
	if match, _, _ := extractStandardEpOnly(cleaned); match {
		return true
	}
	if animeEpisodeHyphenRe.MatchString(cleaned) {
		return true
	}
	if animeEpisodeWordRe.MatchString(cleaned) {
		return true
	}
	if animeEpisodeBracketRe.MatchString(cleaned) {
		return true
	}
	return false
}

// ExtractSingleEpisode attempts to extract a single (season, episode) pair from a release title.
// Returns found=false if the release appears to be a batch or if no episode number can be detected.
func ExtractSingleEpisode(title string, showType string) (found bool, season int, episode int) {
	return ExtractSingleEpisodeWithMappings(title, showType, nil)
}

// ExtractSingleEpisodeWithMappings extracts a single (season, episode) pair from a release title
// and translates it to TVMaze coordinates when a SeasonMapping matches.
func ExtractSingleEpisodeWithMappings(title string, showType string, mappings []SeasonMapping) (found bool, season int, episode int) {
	sanitized := sanitizeTitleForBatch(title)
	if sanitized == "" {
		return false, 0, 0
	}

	if isBatch, _, _, _ := IsBatchRelease(title); isBatch {
		return false, 0, 0
	}

	effectiveType := showType
	if effectiveType == "" {
		effectiveType = "anime"
	}

	parsed, ok := parseReleaseEpisode(sanitized, effectiveType)
	if !ok && showType == "" {
		// Fall back to standard miniseries Part parsing when showType was unspecified
		parsed, ok = parseReleaseEpisode(sanitized, "standard")
	}
	if !ok {
		return false, 0, 0
	}
	if parsed.epEnd > 0 && parsed.epEnd > parsed.epStart {
		return false, 0, 0
	}
	if parsed.epStart <= 0 {
		return false, 0, 0
	}

	if mappedSeason, mappedEp, mapped := MapReleaseToEpisode(mappings, parsed.season, parsed.part, parsed.epStart); mapped {
		return true, mappedSeason, mappedEp
	}

	return true, parsed.season, parsed.epStart
}

// IsExtraMediaFile reports whether a torrent file path represents an extra/bonus/special/creditless/sample
// file that should be ignored when matching numbered episodes in a batch torrent.
func IsExtraMediaFile(path string) bool {
	normalized := strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	if normalized == "" {
		return false
	}

	parts := strings.Split(normalized, "/")
	// Check parent directories
	for i := 0; i < len(parts)-1; i++ {
		dir := strings.ToLower(strings.TrimSpace(parts[i]))
		if extraDirNames[dir] {
			return true
		}
	}

	base := parts[len(parts)-1]
	stem := strings.TrimSuffix(base, filepath.Ext(base))

	// S00Exx is always a special
	if seasonZeroRe.MatchString(stem) {
		return true
	}

	// Unambiguous extra markers (NCOP, NCED, Creditless, Sample)
	if alwaysExtraFileRe.MatchString(stem) {
		return true
	}

	// If the filename has an explicit non-zero SxxExx (e.g. "S01E05 - A Special Day"), do not treat it as an extra
	if nonZeroSeasonEpRe.MatchString(stem) {
		return false
	}

	return standaloneExtraFileRe.MatchString(stem)
}

// MatchBatchFileToEpisode checks whether a file path inside a batch torrent belongs to the
// specified (season, episode). If the basename lacks a season or part indicator, it extracts ONLY
// explicit season/part hints from ancestor directories (e.g. "Season 2", "Part 2") without
// concatenating raw folder names that may contain episode ranges like "01 ~ 12".
func MatchBatchFileToEpisode(filePath string, season, episode int, showType string) bool {
	return MatchBatchFileToEpisodeWithMappings(filePath, season, episode, showType, nil)
}

// MatchBatchFileToEpisodeWithMappings checks whether a file path inside a batch torrent belongs
// to the specified TVMaze (season, episode), applying optional SeasonMappings.
func MatchBatchFileToEpisodeWithMappings(filePath string, season, episode int, showType string, mappings []SeasonMapping) bool {
	normalized := strings.ReplaceAll(filePath, "\\", "/")
	base := numberSeasons(filepath.Base(normalized))
	hasBaseSeason := HasExplicitSeason(base)
	hasBasePart := HasExplicitPart(base)

	parentSeason := 0
	if !hasBaseSeason {
		folder := readBatchFolderSeason(filepath.Dir(normalized))
		if folder.unknown {
			return false
		}
		parentSeason = folder.season
	} else if namesOnlyThePack(base) {
		return false
	}

	parentPart := 0
	if !hasBasePart {
		dir := filepath.Dir(normalized)
		for dir != "." && dir != "/" && dir != "" {
			// The name of a pack with several seasons gives the part of one of them, not of the file.
			folder := filepath.Base(dir)
			if p, hasP := ExtractExplicitPartFromPath(folder); hasP && !namesSeveralSeasons(cleanTokens(folder)) {
				parentPart = p
				break
			}
			dir = filepath.Dir(dir)
		}
	}

	var prefixParts []string
	if !hasBaseSeason && parentSeason > 0 {
		base = expandBareEpisodeFile(base)
		prefixParts = append(prefixParts, fmt.Sprintf("Season %d", parentSeason))
	}
	if !hasBasePart && parentPart > 0 {
		prefixParts = append(prefixParts, fmt.Sprintf("Part %d", parentPart))
	}

	candidate := base
	if len(prefixParts) > 0 {
		candidate = strings.Join(prefixParts, " ") + " " + base
	}

	return MatchEpisodeWithMappings(candidate, season, episode, showType, mappings)
}
