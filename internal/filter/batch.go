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

	// Multi-season range: S01-S02, S01-02, S01~S03, Season 1-3, Seasons 1-3, Season 1 - Season 3
	// Avoid matching "Season 2 - 03" (where " - " separates season from an anime episode number).
	batchMultiSeasonRe = regexp.MustCompile(`(?i)(?:\b[sS](\d{1,2})(?:\s*[-–—~]\s*[sS]|[-–—~])(\d{1,2})\b|\bseasons?[\s._\-]*(\d{1,2})(?:\s*[-–—~]\s*season[\s._\-]*|[-–—~]|\s*~\s*)(\d{1,2})\b)`)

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
func IsBatchRelease(title string) (isBatch bool, season int, startEp int, endEp int) {
	sanitized := sanitizeTitleForBatch(title)
	if sanitized == "" {
		return false, 0, 0, 0
	}

	cleaned := cleanBatchNoise(sanitized)
	hasExplicitSeason, explicitSeason := extractExplicitSeason(cleaned)

	// 1. Standard S01E01-E12 / S01E01-12 / S01E01~12
	if m := batchSeasonEpRangeRe.FindStringSubmatch(sanitized); len(m) > 3 {
		s, _ := strconv.Atoi(m[1])
		ep1, _ := strconv.Atoi(m[2])
		ep2, _ := strconv.Atoi(m[3])
		if ep2 > ep1 {
			return true, s, ep1, ep2
		}
	}

	// 2. Multi-season range: S01-S02, S01-02, Season 1-3
	if m := batchMultiSeasonRe.FindStringSubmatch(cleaned); len(m) > 4 {
		var s1, s2 int
		if m[1] != "" && m[2] != "" {
			s1, _ = strconv.Atoi(m[1])
			s2, _ = strconv.Atoi(m[2])
		} else if m[3] != "" && m[4] != "" {
			s1, _ = strconv.Atoi(m[3])
			s2, _ = strconv.Atoi(m[4])
		}
		if s1 > 0 && s2 > s1 {
			return true, s1, 0, 0
		}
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
			return true, s, ep1, ep2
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
			return true, s, 0, 0
		}
	}

	// 5. Bare numeric episode range: 01-12, 01~12, (01-12), [01-12]
	if ep1, ep2, ok := extractBareEpisodeRange(cleaned); ok {
		s := 0
		if hasExplicitSeason {
			s = explicitSeason
		}
		return true, s, ep1, ep2
	}

	// 6. Explicit batch / pack keywords: [Batch], (Batch), Complete, Season Pack, BD Box, etc.
	if batchKeywordRe.MatchString(sanitized) {
		s := 0
		if hasExplicitSeason {
			s = explicitSeason
		}
		return true, s, 0, 0
	}

	// 7. Standalone season without any single-episode indicator (e.g. "Show.S01.1080p.BluRay", "Show Season 2 [1080p]")
	if hasExplicitSeason && !hasSingleEpisodeIndicator(sanitized, cleaned) {
		return true, explicitSeason, 0, 0
	}

	return false, 0, 0, 0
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
	sanitized := sanitizeTitleForBatch(title)
	if sanitized == "" {
		return false, 0, 0
	}

	if isBatch, _, _, _ := IsBatchRelease(title); isBatch {
		return false, 0, 0
	}

	// 1. Standard SxxExx / 1x02
	if match, s, epStart, epEnd := extractStandardSeasonEp(sanitized); match {
		if epEnd > 0 && epEnd > epStart {
			return false, 0, 0
		}
		return true, s, epStart
	}

	cleaned := cleanBatchNoise(sanitized)
	hasSeason, detectedSeason := extractExplicitSeason(cleaned)
	s := 1
	if hasSeason {
		s = detectedSeason
	}

	// 2. Standard standalone episode (E05, Ep. 05, Episode 05)
	if match, epStart, epEnd := extractStandardEpOnly(cleaned); match {
		if epEnd > 0 && epEnd > epStart {
			return false, 0, 0
		}
		return true, s, epStart
	}

	// 3. Anime-style episode patterns
	if showType == "anime" || showType == "" {
		if m := animeEpisodeHyphenRe.FindStringSubmatch(cleaned); len(m) > 1 {
			if ep, err := strconv.Atoi(m[1]); err == nil && ep > 0 {
				return true, s, ep
			}
		}
		if m := animeEpisodeWordRe.FindStringSubmatch(cleaned); len(m) > 1 {
			if ep, err := strconv.Atoi(m[1]); err == nil && ep > 0 {
				return true, s, ep
			}
		}
		if m := animeEpisodeBracketRe.FindStringSubmatch(cleaned); len(m) > 1 {
			if ep, err := strconv.Atoi(m[1]); err == nil && ep > 0 {
				return true, s, ep
			}
		}
	}

	return false, 0, 0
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
// specified (season, episode). If the basename lacks a season indicator, it extracts ONLY
// an explicit season hint from ancestor directories (e.g. "Season 2") without concatenating
// raw folder names that may contain episode ranges like "01 ~ 12".
func MatchBatchFileToEpisode(filePath string, season, episode int, showType string) bool {
	if MatchEpisode(filePath, season, episode, showType) {
		return true
	}

	normalized := strings.ReplaceAll(filePath, "\\", "/")
	base := filepath.Base(normalized)
	if hasBaseSeason, _ := ExtractExplicitSeason(base); hasBaseSeason {
		return false
	}

	dir := filepath.Dir(normalized)
	for dir != "." && dir != "/" && dir != "" {
		parent := filepath.Base(dir)
		if parent != "" && parent != "." && parent != "/" {
			if hasParentSeason, parentSeason := ExtractExplicitSeason(parent); hasParentSeason {
				if parentSeason != season {
					return false
				}
				combined := fmt.Sprintf("Season %d %s", parentSeason, base)
				return MatchEpisode(combined, season, episode, showType)
			}
		}
		nextDir := filepath.Dir(dir)
		if nextDir == dir {
			break
		}
		dir = nextDir
	}
	return false
}
