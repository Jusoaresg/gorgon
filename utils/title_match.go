package utils

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Characters that are part of a word, so removing them must not split it: "Grey's", "M*A*S*H".
var joinedPunctuation = strings.NewReplacer(
	"'", "", "’", "", "‘", "", "`", "", "´", "", "ʼ", "", "*", "",
	"™", "", "®", "", "©", "",
	"×", " x ",
)

// Latin letters that Unicode does not split into a plain letter and an accent.
var plainLatinLetters = strings.NewReplacer(
	"ø", "o", "Ø", "O", "ł", "l", "Ł", "L", "đ", "d", "Đ", "D", "ð", "d", "Ð", "D",
	"ı", "i", "ß", "ss", "æ", "ae", "Æ", "AE", "œ", "oe", "Œ", "OE", "þ", "th", "Þ", "Th",
)

// foldAccents removes accents from Latin letters. Marks of other scripts are kept, because
// in Japanese or Hindi they change the letter.
func foldAccents(s string) string {
	var sb strings.Builder
	latin := false
	for _, r := range norm.NFKD.String(plainLatinLetters.Replace(s)) {
		if unicode.IsMark(r) {
			if latin {
				continue
			}
		} else {
			latin = unicode.Is(unicode.Latin, r)
		}
		sb.WriteRune(r)
	}
	return norm.NFC.String(sb.String())
}

// titleWords splits a title in words with plain letters. It uses "and" for "&", drops every other
// symbol, and joins initials, because "S.W.A.T." and "SWAT" are the same title.
func titleWords(title string) []string {
	title = foldAccents(joinedPunctuation.Replace(title))
	title = strings.ReplaceAll(title, "&", " and ")
	words := strings.FieldsFunc(title, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})

	joined := make([]string, 0, len(words))
	inInitials := false
	for _, word := range words {
		initial := len(word) == 1 && unicode.IsLetter(rune(word[0]))
		if initial && inInitials {
			joined[len(joined)-1] += word
		} else {
			joined = append(joined, word)
		}
		inInitials = initial
	}
	return joined
}

// TitleKey returns the form of a show title used to compare it with the title of a release.
// It is stricter than NormalizeTitle about what counts as the same text, and is never stored.
func TitleKey(title string) string {
	return strings.ToLower(strings.Join(titleWords(title), " "))
}

// SearchTitle returns a show title as it should be sent to indexers. Many of them find nothing
// when the query has "&", accents or punctuation, and some read a hyphen as "not this word".
func SearchTitle(title string) string {
	return strings.Join(titleWords(title), " ")
}

// SearchTitles returns the search form of every name, without the empty and repeated ones.
func SearchTitles(names ...string) []string {
	titles := make([]string, 0, len(names))
	seen := make(map[string]bool)
	for _, name := range names {
		title := SearchTitle(name)
		if key := strings.ToLower(title); title != "" && !seen[key] {
			seen[key] = true
			titles = append(titles, title)
		}
	}
	return titles
}
