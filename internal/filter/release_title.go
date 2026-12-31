package filter

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
)

// ReleaseTitle is a text of a release name that may be the show title.
type ReleaseTitle struct {
	Full string
	// Parts splits Full in the names it may hold, as in "Name / Other Name" or "Name (Other Name)".
	Parts []string
}

const (
	packWords    = `(?:the[\s.\-]+)?complete(?:[\s.\-]+(?:series|collection|seasons?|pack|box[\s.\-]*set))?|batch|season[\s.\-]*pack|box[\s.\-]*set|full`
	qualityWords = `bd(?:[\s.\-]*box)?|bd-?rip|blu-?ray|web-?dl|web-?rip|hdtv|dvd-?rip|remux|x26[45]|hevc`
)

var (
	titleCharReplacer = strings.NewReplacer("_", " ", "【", "[", "】", "]", "［", "[", "］", "]", "（", "(", "）", ")", "｜", "|", "／", "/")

	// "葬送のフリーレン/Sousou no Frieren" and "進撃の巨人！/Attack on Titan" have two names.
	// "Fate/Zero" is one.
	slashBetweenScriptsRe = regexp.MustCompile(`([\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}ー][！？。、，．：；～〜…・」』〉》☆★♪]*)/|/([\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}])`)

	// "www.site.org - Show.S01E01"
	sitePrefixRe = regexp.MustCompile(`(?i)^[\s\[(]*www\.[a-z0-9\-]+\.[a-z]{2,6}\b[\s.\-\])]*`)
	// "[Group] Show - 05" and "[BD] [Group] Show - 05"
	leadingGroupRe  = regexp.MustCompile(`^\s*\[[^\]]*\]`)
	leadingGroupsRe = regexp.MustCompile(`^(?:\s*\[[^\]]*\])+`)

	// Season and episode markers that never belong to a title. "Series 1" and "Season One" are
	// here, but not "Series 2" or "Season Two", because MatchEpisode reads them as season 1.
	titleSeasonMarkerRe = regexp.MustCompile(`(?i)\bS\d{1,2}[\s.\-]?E\d{1,3}|\bS\d{1,2}\b|\b\d{1,2}x\d{1,3}\b|\bseasons?[\s.\-]*\d{1,2}\b|\b\d{1,2}(?:st|nd|rd|th)[\s.\-]*season\b|\bE\d{1,4}(?:v\d+)?\b|\b(?:ep|eps|episodes?)[\s.\-]*\d{1,4}(?:v\d+)?\b|\bseries[\s.\-]*0?1\b|\bseason[\s.\-]+one\b|\bfirst[\s.\-]+season\b`)
	// "Show 2 Season". The group catches "24 Season 1", where the number belongs to the title.
	titleBareSeasonRe = regexp.MustCompile(`(?i)\b\d{1,2}[\s.\-]*season\b(?:[\s.\-]*(\d))?`)
	// "Series 2" only counts when the release also has S02E01
	titleSeriesRe = regexp.MustCompile(`(?i)\bseries[\s.\-]*\d{1,2}\b`)
	// What follows an episode number when the release also names the season: "Show - 29 (S02E05)",
	// "Show - 12v2 (S01E12)", "Show 01-28 Complete S01"
	titleNumberTailRe = regexp.MustCompile(`(?i)^(?:v\d+)?\s*(?:(?:end|final)\b\s*)?(?:[\[(]|[-–—]\s|$|(?:` + packWords + `|` + qualityWords + `)\b)`)
	// Words that end the title of a pack with no season or episode number
	titlePackMarkerRe = regexp.MustCompile(`(?i)\b(?:` + packWords + `|` + qualityWords + `|web|dvd)\b`)
	// One of those words right before a marker: "Show The Complete Season 1", "Show BDRip 01-28"
	trailingPackWordRe    = regexp.MustCompile(`(?i)(?:^|[\s.\-\[(]+)(?:` + packWords + `|` + qualityWords + `)[\s.\-\[\]()]*$`)
	trailingQualityWordRe = regexp.MustCompile(`(?i)(?:^|[\s.\-\[(]+)(?:` + qualityWords + `)[\s.\-\[\]()]*$`)

	titleBracketRe   = regexp.MustCompile(`[\[\]()]`)
	titleSeparatorRe = regexp.MustCompile(`(?i)\s+[/+]\s+|\s*\|\s*|[\s.]+a\.?k\.?a\.?[\s.]+`)
)

// ReleaseTitles returns the texts that may be the show title in a release name: what comes
// before the season, episode or batch marker, without the release group.
func ReleaseTitles(release string) []ReleaseTitle {
	name := titleCharReplacer.Replace(sanitizeTitleForBatch(release))
	name = slashBetweenScriptsRe.ReplaceAllString(name, "$1 / $2")
	name = sitePrefixRe.ReplaceAllString(name, "")

	// Brackets at the start are tags, unless that leaves no title. Then the last ones may hold
	// it: "[Group] [Oshi no Ko] - 05", "[Group][Show][12][1080p]", "[Oshi no Ko] - 05".
	withoutTags := name[len(leadingGroupsRe.FindString(name)):]
	if namesEpisode(name[:len(name)-len(withoutTags)]) {
		withoutTags = ""
	}
	for _, text := range []string{withoutTags, leadingGroupRe.ReplaceAllString(name, "")} {
		if titles, startsWithMarker := titlesBeforeMarkers(text); len(titles) > 0 && !startsWithMarker {
			return titles
		}
	}
	titles, _ := titlesBeforeMarkers(name)
	return titles
}

// namesEpisode reports whether the tags at the start of a name hold the episode too.
func namesEpisode(tags string) bool {
	tags = yearRe.ReplaceAllString(tags, " ")
	return titleSeasonMarkerRe.MatchString(tags) || animeEpisodeBracketRe.MatchString(tags) || batchBareRangeRe.MatchString(tags)
}

// titlesBeforeMarkers also reports whether the name starts with a season or episode, with no
// title before it.
func titlesBeforeMarkers(name string) (titles []ReleaseTitle, startsWithMarker bool) {
	// In a pack, "Complete" and "Batch" describe the release. In a single episode they can be
	// part of the title, as in "The Bad Batch S01E01".
	singleEpisode := hasSingleEpisodeIndicator(name, cleanTokens(name))
	isPack := sync.OnceValue(func() bool { return !singleEpisode || DetectBatch(name).EndEp > 0 })
	seen := make(map[string]bool)
	add := func(end int) {
		// Every step is kept, because the word may belong to the title: "The Bad Batch Complete S01"
		for text := strings.TrimSpace(name[:end]); ; {
			if !strings.ContainsFunc(text, isTitleRune) {
				startsWithMarker = true
				return
			}
			if !seen[text] {
				seen[text] = true
				titles = append(titles, ReleaseTitle{Full: text, Parts: splitTitleParts(text)})
			}
			trailingWordRe := trailingQualityWordRe
			if trailingPackWordRe.MatchString(text) && isPack() {
				trailingWordRe = trailingPackWordRe
			}
			short := strings.TrimSpace(trailingWordRe.ReplaceAllString(text, ""))
			if short == text {
				return
			}
			text = short
		}
	}

	markers := titleSeasonMarkerRe.FindAllStringIndex(name, -1)
	for _, m := range titleBareSeasonRe.FindAllStringSubmatchIndex(name, -1) {
		if m[2] == -1 {
			markers = append(markers, m[:2])
		}
	}
	// "Show Second Season - 05" and "Show Series 2 Episode 5" are left alone, because
	// MatchEpisode reads them as season 1.
	numbered, _, _, _ := extractStandardSeasonEp(name)
	if numbered {
		markers = append(markers, titleSeriesRe.FindAllStringIndex(name, -1)...)
	}
	if numbered || !singleEpisode {
		markers = append(markers, wordSeasonRe.FindAllStringIndex(name, -1)...)
	}
	for _, m := range markers {
		add(m[0])
	}

	// Anime numbers and ranges can also be part of a title, so when a season marker exists
	// they only count if nothing else follows them.
	for _, re := range []*regexp.Regexp{animeEpisodeHyphenRe, animeEpisodeBracketRe, batchBareRangeRe, batchVolRangeRe} {
		for _, m := range re.FindAllStringSubmatchIndex(name, -1) {
			if len(markers) > 0 && !titleNumberTailRe.MatchString(name[lastGroupEnd(m):]) {
				continue
			}
			add(m[0])
		}
	}

	extra := []*regexp.Regexp{partRe, partEpFallbackRe, resolutionRe}
	if len(titles) == 0 {
		extra = append(extra, titlePackMarkerRe)
	}
	for _, re := range extra {
		for _, m := range re.FindAllStringIndex(name, -1) {
			add(m[0])
		}
	}

	if len(titles) == 0 {
		add(len(name))
	}
	return titles, startsWithMarker
}

// lastGroupEnd returns where the last number of a match ends.
func lastGroupEnd(match []int) int {
	end := match[0]
	for i := 3; i < len(match); i += 2 {
		end = max(end, match[i])
	}
	return end
}

func splitTitleParts(title string) []string {
	var parts []string
	for _, block := range titleBracketRe.Split(title, -1) {
		for _, part := range titleSeparatorRe.Split(block, -1) {
			if strings.ContainsFunc(part, isTitleRune) {
				parts = append(parts, strings.TrimSpace(part))
			}
		}
	}
	return parts
}

func isTitleRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}
