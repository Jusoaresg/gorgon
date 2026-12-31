package service

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	"github.com/jusoaresg/gorgon/internal/filter"
	"github.com/jusoaresg/gorgon/utils"
)

const reasonDifferentShow = "Different show"

// Country codes that release names add to a title, as in "The.Office.US.S01E01".
var countryCodes = map[string]string{
	"us": "US", "usa": "US", "uk": "UK", "gb": "UK", "au": "AU", "nz": "NZ", "ca": "CA", "ie": "IE",
	"kr": "KR", "jp": "JP",
}

// Languages of the shows made in each country, as TVMaze names them.
var countryLanguages = map[string][]string{
	"US": {"English", "Spanish"}, "UK": {"English"}, "AU": {"English"}, "NZ": {"English"},
	"CA": {"English", "French"}, "IE": {"English", "Irish"},
	"KR": {"Korean"}, "JP": {"Japanese"},
}

var (
	titleYearRe     = regexp.MustCompile(`^(?:19|20)\d{2}$`)
	bracketedYearRe = regexp.MustCompile(`[(\[](?:19|20)\d{2}[)\]]\s*$`)
	titleDashRe     = regexp.MustCompile(`\s[-–—]\s`)
	// The word in "This Is Us", not the country in "The Office US"
	usWordRe = regexp.MustCompile(`\bUs\b`)
)

// titleForm is one way to read a title. "The Office US" can be the whole name, or
// "The Office" from the US.
type titleForm struct {
	key     string
	year    int
	country string
}

// readTitle returns every reading of a title, starting with the one that keeps all the words.
func readTitle(title string) []titleForm {
	words := strings.Fields(utils.TitleKey(title))
	if len(words) == 0 {
		return nil
	}
	form := titleForm{key: strings.Join(words, " ")}
	forms := []titleForm{form}
	for len(words) > 1 {
		last := words[len(words)-1]
		if country := countryCodes[last]; country != "" && (form.country == "" || form.country == country) {
			form.country = country
		} else if titleYearRe.MatchString(last) && form.year == 0 {
			form.year, _ = strconv.Atoi(last)
		} else {
			break
		}
		words = words[:len(words)-1]
		form.key = strings.Join(words, " ")
		forms = append(forms, form)
	}
	return forms
}

// joinInnerPunctuation removes punctuation between letters or numbers: "Re:Zero" is "ReZero" and
// "9-1-1" is "911".
func joinInnerPunctuation(title string) string {
	runes := []rune(title)
	isWord := func(i int) bool {
		return i >= 0 && i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsNumber(runes[i]))
	}
	var sb strings.Builder
	for i, r := range runes {
		if !strings.ContainsRune(":;.-/!", r) || !isWord(i-1) || !isWord(i+1) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// knownForms returns every reading of the names of a show.
func knownForms(ctx filter.Context) []titleForm {
	var forms []titleForm
	for _, name := range ctx.OriginalNames() {
		// Releases also write "Law & Order" as "Law Order", and "Re:Zero" as "ReZero".
		spellings := []string{name, strings.ReplaceAll(name, "&", " "), joinInnerPunctuation(name)}
		for _, spelling := range spellings {
			for _, form := range readTitle(spelling) {
				// "Space: 1999" is a title. "Doctor Who (2005)" is a title and a year.
				if form.year != 0 && !bracketedYearRe.MatchString(name) && !closeYears(form.year, ctx.Year) {
					break
				}
				if form.country == "US" && usWordRe.MatchString(name) {
					break
				}
				if !slices.Contains(forms, form) {
					forms = append(forms, form)
				}
			}
		}
	}
	return forms
}

// closeYears allows one year of difference, because sites disagree on when a show started.
func closeYears(a, b int) bool {
	return a != 0 && b != 0 && a-b <= 1 && b-a <= 1
}

// titleMatch is the result of comparing a release with the names of a show.
type titleMatch struct {
	ok     bool
	reason string
	// country is named by an accepted release when the show data cannot confirm it.
	country string
	// sameYear is true when that release also has the year of the show, give or take one year.
	// exactYear is true when it is the same number.
	sameYear, exactYear bool
}

// inDoubt reports whether an accepted release may be a version from another country.
func (m titleMatch) inDoubt() bool {
	return m.country != "" && !m.exactYear
}

// releaseText is a text of a release name that may be the show title, ready to be compared.
type releaseText struct {
	forms []titleForm
	// names holds the keys of "Name - Other Name". It is empty when the text has one name.
	names []string
}

// readRelease reads the texts of a release name that may be the show title.
func readRelease(release string) []releaseText {
	var texts []releaseText
	for _, title := range filter.ReleaseTitles(release) {
		var year int
		var country string
		// "Name (Other Name) (2019)": the year is about both names.
		for _, part := range title.Parts {
			if y, c, ok := onlyYearOrCountry(part); ok {
				year = max(year, y)
				if country == "" {
					country = c
				} else if c != "" && c != country {
					country += "/" + c
				}
			}
		}
		for i, text := range append([]string{title.Full}, title.Parts...) {
			read := releaseText{forms: readTitle(text)}
			for j := range read.forms {
				form := &read.forms[j]
				if i > 0 && form.year == 0 {
					form.year = year
				}
				if i > 0 && form.country == "" {
					form.country = country
				}
			}
			if names := titleDashRe.Split(text, -1); len(names) > 1 {
				for _, name := range names {
					read.names = append(read.names, utils.TitleKey(name))
				}
			}
			texts = append(texts, read)
		}
	}
	return texts
}

// matchTexts compares a release with the names of the show. The titles must be equal, so "FBI"
// does not accept "FBI.Most.Wanted.S01E01".
func matchTexts(texts []releaseText, known []titleForm, ctx filter.Context) titleMatch {
	if len(known) == 0 {
		return titleMatch{ok: true}
	}

	best := titleMatch{reason: reasonDifferentShow}
	for _, text := range texts {
		for _, form := range text.forms {
			for _, name := range known {
				if name.key != form.key {
					continue
				}
				match := compareVersions(form, name, known, ctx)
				if match.ok && match.country == "" {
					return match
				}
				if match.ok || !best.ok {
					best = match
				}
			}
		}
		if isListOfNames(text.names, known) {
			return titleMatch{ok: true}
		}
	}
	return best
}

// compareVersions decides if a release and a name with the same title are the same version of
// the show, using the year and the country each one gives.
func compareVersions(release, name titleForm, known []titleForm, ctx filter.Context) titleMatch {
	sameYear := closeYears(release.year, name.year) || closeYears(release.year, ctx.Year)
	if release.year != 0 && (name.year != 0 || ctx.Year != 0) && !sameYear {
		return titleMatch{reason: fmt.Sprintf("Different version of the show (%d)", release.year)}
	}

	// "RuPaul's Drag Race UK" and "RuPaul's Drag Race" are two shows.
	if name.country != "" && release.country == "" {
		return titleMatch{reason: fmt.Sprintf("Does not say it is the %s version", name.country)}
	}
	if release.country == "" || release.country == name.country {
		return titleMatch{ok: true}
	}

	differentCountry := titleMatch{reason: fmt.Sprintf("Different version of the show (%s)", release.country)}
	// The name may end with its own country: "The Office US UK" is not "The Office US".
	ownCountry := countryCodes[name.key[strings.LastIndex(name.key, " ")+1:]]
	if name.country != "" || (ownCountry != "" && ownCountry != release.country) {
		return differentCountry
	}
	countryKnown := false
	for _, other := range known {
		if other.key == name.key && other.country != "" {
			if other.country == release.country {
				return titleMatch{ok: true}
			}
			countryKnown = true
		}
	}
	if countryKnown || (ctx.Language != "" && !slices.Contains(countryLanguages[release.country], ctx.Language)) {
		return differentCountry
	}
	if ctx.CountryDoubt == filter.CountryUnknown || (ctx.CountryDoubt == filter.CountryNeedsYear && !sameYear) {
		return titleMatch{reason: "Unclear country. Add an alias with the country"}
	}
	exactYear := release.year != 0 && (release.year == name.year || release.year == ctx.Year)
	return titleMatch{ok: true, country: release.country, sameYear: sameYear, exactYear: exactYear}
}

// onlyYearOrCountry reads a part such as "(2005)" or "(US)".
func onlyYearOrCountry(part string) (year int, country string, ok bool) {
	key := utils.TitleKey(part)
	if titleYearRe.MatchString(key) {
		year, _ = strconv.Atoi(key)
		return year, "", true
	}
	country = countryCodes[key]
	return 0, country, country != ""
}

// isListOfNames accepts "Name - Other Name" when the show has both names. One known name is
// not enough, because "Naruto - Shippuden" is another show.
func isListOfNames(keys []string, known []titleForm) bool {
	for _, key := range keys {
		if !slices.Contains(known, titleForm{key: key}) {
			return false
		}
	}
	return len(keys) > 0
}

// MatchShowTitle checks whether the title of a release is the canonical show title or any configured alias.
func MatchShowTitle(release string, ctx filter.Context) bool {
	return matchTexts(readRelease(release), knownForms(ctx), ctx).ok
}

// ParsedRelease is a search response with its title already read, to compare it with many shows.
type ParsedRelease struct {
	response schema.SearchResponse
	// texts come from the release name and titleTexts from the title. They differ because
	// Prowlarr removes characters such as "|" from the file name.
	texts, titleTexts []releaseText
}

// ParseReleases reads the title of every release.
func ParseReleases(responses []schema.SearchResponse) []ParsedRelease {
	releases := make([]ParsedRelease, len(responses))
	for i, response := range responses {
		name := releaseName(response)
		releases[i] = ParsedRelease{response: response, texts: readRelease(name)}
		if response.Title != "" && response.Title != name {
			releases[i].titleTexts = readRelease(response.Title)
		}
	}
	return releases
}

// match checks the release name and then the title.
func (r ParsedRelease) match(known []titleForm, ctx filter.Context) titleMatch {
	match := matchTexts(r.texts, known, ctx)
	if !match.ok && len(r.titleTexts) > 0 {
		if byTitle := matchTexts(r.titleTexts, known, ctx); byTitle.ok {
			return byTitle
		}
	}
	return match
}

func matchResponseTitle(response schema.SearchResponse, ctx filter.Context) titleMatch {
	return ParseReleases([]schema.SearchResponse{response})[0].match(knownForms(ctx), ctx)
}

// withCountryCheck looks for versions from different countries in the results, such as "The
// Office US" and "The Office UK", when the show data does not tell which one is right. Choosing
// by seeders would be a guess, so only a release with the year of the show is accepted.
func withCountryCheck(releases []ParsedRelease, known []titleForm, ctx filter.Context) filter.Context {
	countries := make(map[string]bool)
	withYear := make(map[string]bool)
	for _, release := range releases {
		match := release.match(known, ctx)
		if match.country == "" {
			continue
		}
		countries[match.country] = true
		if match.sameYear {
			withYear[match.country] = true
		}
	}
	if len(withYear) > 1 {
		ctx.CountryDoubt = filter.CountryUnknown
	} else if len(countries) > 1 {
		ctx.CountryDoubt = filter.CountryNeedsYear
	}
	return ctx
}

// FilterByShow returns the releases that belong to the show. The country check needs all the
// releases of the show, so call it before splitting them by episode.
func FilterByShow(releases []ParsedRelease, ctx filter.Context) []schema.SearchResponse {
	known := knownForms(ctx)
	ctx = withCountryCheck(releases, known, ctx)
	var matched []schema.SearchResponse
	for _, release := range releases {
		if release.match(known, ctx).ok {
			matched = append(matched, release.response)
		}
	}
	return matched
}
