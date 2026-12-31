package filter

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var ErrPartNotSet = errors.New("placeholder {part} used but part is not set")

const (
	DefaultSearchPattern                   = "{alias} S{season:00}E{episode:00}"
	DefaultAnimeSearchPattern              = "{alias} - {episode:00}"
	DefaultAnimeSeasonSearchPattern        = "{alias} S{season} - {episode:00}"
	DefaultAnimeOrdinalSeasonSearchPattern = "{alias} {season:ord} Season - {episode:00}"
)

type BlacklistedRelease struct {
	InfoHash     string
	ReleaseTitle string
	Reason       string
}

// Context carries the information used to expand placeholders in a pattern.
// Names should already be normalized before being passed in.
type Context struct {
	Show           string
	Aliases        []string
	Season         int
	Part           int
	Episode        int
	ShowType       string
	Blacklist      []BlacklistedRelease
	SeasonMappings []SeasonMapping
	// Titles holds the show name and the aliases as they were saved. NormalizeTitle loses
	// punctuation that tells how a title is split in words, as in "Re:Zero".
	Titles []string
	// Year is when the show premiered and Language is its original language. Both may be empty.
	Year     int
	Language string
	// CountryDoubt is set when the results hold versions of the show from different countries.
	CountryDoubt CountryDoubt
}

// CountryDoubt tells how much a release must say to be accepted when it names a country that
// the show data cannot confirm.
type CountryDoubt int

const (
	// NoCountryDoubt accepts the release, because no other version was found.
	NoCountryDoubt CountryDoubt = iota
	// CountryNeedsYear accepts it only when it also has the year of the show.
	CountryNeedsYear
	// CountryUnknown never accepts it, because versions from different countries have that year.
	CountryUnknown
)

// OriginalNames returns the show name and the aliases as they were saved, or the normalized
// names when the original ones are not set.
func (c Context) OriginalNames() []string {
	if len(c.Titles) > 0 {
		return c.Titles
	}
	return c.names()
}

// AllNames returns the canonical show name followed by every alias.
func (c Context) AllNames() []string {
	return c.names()
}

var placeholderRe = regexp.MustCompile(`\{([a-zA-Z]+)(?::([a-zA-Z0-9]+))?\}`)

// Compile expands placeholders in pattern against ctx and returns the
// compiled case-insensitive regexp used to match release filenames.
//
// Supported placeholders:
//   - {alias}      any known name (canonical show name or any alias)
//   - {show}       only the canonical show name
//   - {season}     season number, no padding
//   - {season:00}  season number zero-padded to the given width
//   - {season:ord} ordinal season number (1st, 2nd, 3rd, 4th...)
//   - {part}       cour/part number, no padding (requires ctx.Part > 0)
//   - {part:00}    cour/part number zero-padded
//   - {part:ord}   ordinal cour/part number (1st, 2nd, 3rd...)
//   - {episode}    episode number, no padding
//   - {episode:00} episode number zero-padded to the given width
//
// Letters and separators around placeholders are literal (e.g. the "S" and
// "E" in "S{season:00}E{episode:00}").
func Compile(pattern string, ctx Context) (*regexp.Regexp, error) {
	var sb strings.Builder
	sb.WriteString("(?i)")

	index := 0
	for _, match := range placeholderRe.FindAllStringSubmatchIndex(pattern, -1) {
		start, end := match[0], match[1]
		if start > index {
			sb.WriteString(regexp.QuoteMeta(pattern[index:start]))
		}

		name := pattern[match[2]:match[3]]
		spec := ""
		if match[4] != -1 {
			spec = pattern[match[4]:match[5]]
		}

		expansion, err := expandPlaceholder(name, spec, ctx)
		if err != nil {
			return nil, err
		}
		sb.WriteString(expansion)

		index = end
	}

	if index < len(pattern) {
		sb.WriteString(regexp.QuoteMeta(pattern[index:]))
	}

	re, err := regexp.Compile(sb.String())
	if err != nil {
		return nil, fmt.Errorf("failed to compile pattern %q: %w", pattern, err)
	}
	return re, nil
}

func expandPlaceholder(name string, spec string, ctx Context) (string, error) {
	switch name {
	case "alias":
		if spec != "" {
			return "", fmt.Errorf("unsupported format specifier %q for {alias}", spec)
		}
		names := ctx.names()
		if len(names) == 0 {
			return "", fmt.Errorf("{alias} used but no names available")
		}
		parts := make([]string, 0, len(names))
		for _, n := range names {
			parts = append(parts, regexp.QuoteMeta(n))
		}
		return "(?:" + strings.Join(parts, "|") + ")", nil
	case "show":
		if spec != "" {
			return "", fmt.Errorf("unsupported format specifier %q for {show}", spec)
		}
		return regexp.QuoteMeta(ctx.Show), nil
	case "season":
		return formatNumberSpec(ctx.Season, spec, "season")
	case "part":
		if ctx.Part <= 0 {
			return "", ErrPartNotSet
		}
		return formatNumberSpec(ctx.Part, spec, "part")
	case "episode", "ep":
		return formatNumberSpec(ctx.Episode, spec, name)
	case "absolute":
		return "", fmt.Errorf("placeholder {absolute} is reserved but not implemented yet")
	default:
		return "", fmt.Errorf("unknown placeholder {%s}", name)
	}
}

func formatNumberSpec(n int, spec string, field string) (string, error) {
	if spec == "" {
		return strconv.Itoa(n), nil
	}
	if strings.EqualFold(spec, "ord") {
		return formatOrdinal(n), nil
	}
	for i := 0; i < len(spec); i++ {
		if spec[i] < '0' || spec[i] > '9' {
			return "", fmt.Errorf("invalid format specifier %q for {%s}", spec, field)
		}
	}
	return formatNumber(n, len(spec)), nil
}

func formatOrdinal(n int) string {
	abs := n
	if abs < 0 {
		abs = -abs
	}
	suffix := "th"
	if mod100 := abs % 100; mod100 < 11 || mod100 > 13 {
		switch abs % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

func formatNumber(n int, width int) string {
	s := strconv.Itoa(n)
	if width > len(s) {
		return strings.Repeat("0", width-len(s)) + s
	}
	return s
}

func (c Context) names() []string {
	names := make([]string, 0, len(c.Aliases)+1)
	if c.Show != "" {
		names = append(names, c.Show)
	}
	for _, alias := range c.Aliases {
		if alias == "" || alias == c.Show {
			continue
		}
		names = append(names, alias)
	}
	return names
}
