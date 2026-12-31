package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTitleKey(t *testing.T) {
	for title, want := range map[string]string{
		"Law & Order":          "law and order",
		"Love, Death & Robots": "love death and robots",
		"Shōgun":               "shogun",
		"Pokémon":              "pokemon",
		"What If...?":          "what if",
		"Grey's Anatomy":       "greys anatomy",
		"Grey’s Anatomy":       "greys anatomy",
		"S.W.A.T.":             "swat",
		"M*A*S*H":              "mash",
		"Hunter x Hunter":      "hunter x hunter",
		"SPY×FAMILY":           "spy x family",
		"ＳＰＹ ＦＡＭＩＬＹ":           "spy family",
		"Smørrebrød":           "smorrebrod",
		"葬送のフリーレン":             "葬送のフリーレン",
		"ガンダム":                 "ガンダム",
		"오징어 게임":               "오징어 게임",
		"Й":                    "й",
		"???":                  "",
	} {
		assert.Equal(t, want, TitleKey(title), title)
	}
	assert.NotEqual(t, TitleKey("が"), TitleKey("か"), "marks of other scripts change the letter")
}

func TestSearchTitle(t *testing.T) {
	for title, want := range map[string]string{
		"Law & Order":                      "Law and Order",
		"Shōgun":                           "Shogun",
		"What If...?":                      "What If",
		"Grey's Anatomy":                   "Greys Anatomy",
		"Re:ZERO -Starting Life-":          "Re ZERO Starting Life",
		"Bleach - Thousand-Year Blood War": "Bleach Thousand Year Blood War",
		"S.W.A.T.":                         "SWAT",
		"葬送のフリーレン":                         "葬送のフリーレン",
	} {
		assert.Equal(t, want, SearchTitle(title), title)
	}
}

func TestSearchTitles_DropsEmptyAndRepeated(t *testing.T) {
	assert.Equal(t, []string{"Law and Order", "Shogun"},
		SearchTitles("Law & Order", "law and order", "???", "", "Shōgun", "Shogun"))
}
