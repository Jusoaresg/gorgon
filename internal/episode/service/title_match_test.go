package service

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	configRepository "github.com/jusoaresg/gorgon/internal/config/repository"
	configService "github.com/jusoaresg/gorgon/internal/config/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	"github.com/jusoaresg/gorgon/internal/filter"
	filterService "github.com/jusoaresg/gorgon/internal/filter/service"
	seasonModel "github.com/jusoaresg/gorgon/internal/season/model"
	seasonRepository "github.com/jusoaresg/gorgon/internal/season/repository"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	showAliasModel "github.com/jusoaresg/gorgon/internal/show_aliases/model"
	showAliasRepository "github.com/jusoaresg/gorgon/internal/show_aliases/repository"
	showSearchPatternsRepository "github.com/jusoaresg/gorgon/internal/show_search_patterns/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createTitleShow(t *testing.T, db *sqlx.DB, name, premiered, language string, aliases ...string) showModel.Show {
	t.Helper()
	show := testutils.MakeFakeShow()
	show.Name, show.Premiered, show.Language = name, premiered, language
	id, err := showRepository.NewShowRepository(db).Create(show)
	require.NoError(t, err)
	show.ID = id
	aliasRepo := showAliasRepository.NewShowAliasesRepository(db)
	for _, alias := range aliases {
		_, err := aliasRepo.Create(showAliasModel.ShowAlias{ShowID: id, Alias: alias, Source: "user"})
		require.NoError(t, err)
	}
	return show
}

func titleContext(t *testing.T, db *sqlx.DB, show showModel.Show, season, episode int, showType string) filter.Context {
	t.Helper()
	ctx, err := filterService.BuildContext(db, show, season, episode, filterService.EffectiveSettings{
		ShowType: showType, UseAliases: true, OnlyLatin: true,
	})
	require.NoError(t, err)
	return ctx
}

type titleCase struct {
	name string
	want bool
}

var titleShows = []struct {
	name, premiered, language string
	aliases                   []string
	releases                  []titleCase
}{
	// Regular series
	{"Breaking Bad", "2008-01-20", "English", nil, []titleCase{
		{"Breaking.Bad.Complete.Season.1.1080p.BluRay", true},
		{"Breaking.Bad.The.Complete.Season.1.1080p.BluRay", true},
		{"Breaking.Bad.Complete.S01.1080p.BluRay", true},
		{"Breaking.Bad.Complete.S01-S05.1080p.BluRay", true},
		{"Breaking Bad - The Complete Series (S01-S05) 1080p BluRay", true},
		{"Breaking.Bad.BDRip.S01.1080p-GRP", true},
		{"Breaking.Bad.First.Season.Complete.1080p.BluRay", true},
		{"Breaking.Bad.Season.One.1080p.BluRay", true},
		{"Breaking.Bad.Season.One.Episode.5.1080p.BluRay", true},
		{"Breaking.Bad.Season.Two.Episode.5.1080p.BluRay", false},
		{"Breaking.Bad.Wolf.Complete.S01.1080p.BluRay", false},
	}},
	{"The Bad", "2020-01-01", "English", nil, []titleCase{
		{"The.Bad.Batch.S01E01.1080p.WEB-DL-GRP", false},
	}},
	{"Star Wars: The Bad Batch", "2021-05-04", "English", nil, []titleCase{
		{"Star.Wars.The.Bad.Batch.S01E01.1080p.WEB-DL-GRP", true},
		{"Star.Wars.The.Bad.Batch.S01.1080p.WEB-DL-GRP", true},
		{"Star.Wars.The.Bad.Batch.Batch.1080p.WEB-DL-GRP", true},
		{"Star.Wars.The.Bad.Batch.Complete.S01-S03.1080p.WEB-DL-GRP", true},
	}},
	{"Sherlock", "2010-07-25", "English", nil, []titleCase{
		{"Sherlock.Series.2.S02E01.1080p.BluRay", true},
		{"Sherlock.Series.1.Episode.2.1080p.BluRay", true},
		{"Sherlock.Series.2.Episode.1.1080p.BluRay", false},
	}},
	{"11.22.63", "2016-02-15", "English", nil, []titleCase{
		{"11.22.63.S01E01.1080p.BluRay", true},
		{"112263.S01E01.1080p.BluRay", true},
	}},
	{"The Last of Us", "2023-01-15", "English", nil, []titleCase{
		{"The.Last.of.Us.S01E01.1080p.WEB-DL", true},
		{"The.Last.of.USA.S01E01.1080p.WEB-DL", false},
	}},
	{"FBI", "2018-09-25", "English", nil, []titleCase{
		{"FBI.S07E05.1080p.WEB.h264-ETHEL", true},
		{"FBI S07E05 720p HDTV x264-SYNCOPY", true},
		{"FBI.2018.S07E05.1080p.AMZN.WEB-DL.DDP5.1.H.264-NTb", true},
		{"www.UIndex.org    -    FBI S07E05 1080p WEB h264-ETHEL", true},
		{"[ www.Torrenting.com ] - FBI.S07E05.720p.HDTV.x264-SYNCOPY", true},
		{"FBI.7x05.720p.HDTV.x264-GRP", true},
		{"FBI.Most.Wanted.S06E05.1080p.WEB.h264-ETHEL", false},
		{"FBI.International.S04E05.1080p.WEB.h264-ETHEL", false},
		{"The.FBI.Files.S01E05.DVDRip.x264-GRP", false},
		{"FBI  Most Wanted S06E05 1080p WEB h264-ETHEL", false},
	}},
	{"House", "2004-11-16", "English", nil, []titleCase{
		{"House.S01E01.1080p.BluRay.x265-GRP", true},
		{"House.S01-S08.COMPLETE.720p.BluRay.x264-GRP", true},
		{"House.Complete.Series.1080p.BluRay.x265-GRP", true},
		{"House.of.Cards.Complete.S01-S06.1080p.BluRay", false},
		{"House.of.the.Dragon.S01E01.1080p.WEB.H264-CAKES", false},
		{"House.of.Cards.2013.S01E01.1080p.BluRay.x264-GRP", false},
		{"Full.House.S01E01.DVDRip.x264-GRP", false},
	}},
	{"Dark", "2017-12-01", "German", nil, []titleCase{
		{"Dark.S01E02.GERMAN.1080p.NF.WEB-DL-GRP", true},
		{"His.Dark.Materials.S01E02.1080p.WEB.H264-GHOSTS", false},
		{"Dark.Matter.2024.S01E02.1080p.WEB.H264-GRP", false},
		{"Dark.Season.1.1080p.WEB-DL-GRP", true},
		{"[BD] [Dark] One Piece - 05 [1080p]", false},
		{"[1080p][BD][Dark] One Piece - 05", false},
	}},
	{"The Walking Dead", "2010-10-31", "English", nil, []titleCase{
		{"The.Walking.Dead.S01E01.1080p.BluRay.x264-GRP", true},
		{"The Walking Dead (2010) - S01E01 - Days Gone Bye (1080p BluRay x265)", true},
		{"The.Walking.Dead.Daryl.Dixon.S01E01.1080p.WEB.H264-GRP", false},
		{"Fear.the.Walking.Dead.S01E01.1080p.BluRay.x264-GRP", false},
	}},
	{"Law & Order", "1990-09-13", "English", nil, []titleCase{
		{"Law.and.Order.S24E03.1080p.WEB.h264-ETHEL", true},
		{"Law.&.Order.S24E03.720p.HDTV.x264-GRP", true},
		{"Law.Order.S24E03.720p.HDTV.x264-GRP", true},
		{"Law.and.Order.Special.Victims.Unit.S24E03.1080p.WEB.h264-ETHEL", false},
		{"Law.and.Order.Organized.Crime.S04E03.1080p.WEB.h264-ETHEL", false},
	}},
	{"Will & Grace", "1998-09-21", "English", nil, []titleCase{
		{"Will.and.Grace.S09E01.1080p.WEB-DL.DD5.1.H264-GRP", true},
	}},
	{"Love, Death & Robots", "2019-03-15", "English", nil, []titleCase{
		{"Love.Death.and.Robots.S03E01.1080p.NF.WEB-DL-GRP", true},
		{"Love, Death & Robots S03E01 1080p NF WEB-DL-GRP", true},
		{"Love.Death.Robots.S03E01.1080p.WEB.H264-GRP", true},
	}},
	{"Shōgun", "2024-02-27", "English", nil, []titleCase{
		{"Shogun.2024.S01E01.1080p.WEB.H264-GRP", true},
		{"Shōgun.S01E01.2160p.DSNP.WEB-DL-GRP", true},
		{"Shogun.1980.S01E01.1080p.BluRay.x264-GRP", false},
	}},
	{"What If...?", "2021-08-11", "English", nil, []titleCase{
		{"What.If.S01E01.1080p.WEB.H264-GRP", true},
		{"What.If.2021.S01E01.1080p.WEB.H264-GRP", true},
		{"What If...! S01E01 1080p DSNP WEB-DL-GRP", true},
	}},
	{"S.W.A.T.", "2017-11-02", "English", nil, []titleCase{
		{"S.W.A.T.2017.S08E01.1080p.WEB.h264-GRP", true},
		{"SWAT.S08E01.720p.HDTV.x264-GRP", true},
	}},
	{"9-1-1", "2018-01-03", "English", nil, []titleCase{
		{"9-1-1.S08E01.1080p.WEB.h264-ETHEL", true},
		{"911.S08E01.1080p.WEB-DL", true},
		{"911.2018.S08E01.1080p.WEB-DL", true},
		{"9-1-1.Lone.Star.S05E01.1080p.WEB.h264-ETHEL", false},
	}},
	{"24", "2001-11-06", "English", nil, []titleCase{
		{"24.S01E01.1080p.WEB-DL.x264-GRP", true},
		{"24.Season.1.Complete.720p.WEB-DL-GRP", true},
		{"24.Legacy.S01E01.1080p.WEB-DL.x264-GRP", false},
	}},
	{"1923", "2022-12-18", "English", nil, []titleCase{
		{"1923.S01E01.1080p.WEB.H264-GRP", true},
		{"1923.2022.S01E01.1080p.WEB.H264-GRP", true},
		{"1923.Complete.Season.1.1080p.WEB-DL", true},
		{"1883.S01E01.1080p.WEB.H264-GRP", false},
	}},
	{"Space: 1999", "1975-09-04", "English", nil, []titleCase{
		{"Space.1999.S01E01.1080p.BluRay.x264-GRP", true},
		{"Space.S01E01.1080p.WEB.x264-GRP", false},
	}},
	{"This Is Us", "2016-09-20", "English", nil, []titleCase{
		{"This.Is.Us.S01E01.1080p.WEB-DL-GRP", true},
		{"This.Is.UK.S01E01.1080p.WEB-DL-GRP", false},
		{"This.Is.USA.S01E01.1080p.WEB-DL", false},
	}},
	{"Chernobyl", "2019-05-06", "English", nil, []titleCase{
		{"Chernobyl.Part.01.1080p.WEB-DL.x264-GRP.mkv", true},
		{"Chernobyl.The.Lost.Tapes.S01E01.1080p.WEB-DL-GRP", false},
	}},

	// Years and countries
	{"Doctor Who (2005)", "2005-03-26", "English", nil, []titleCase{
		{"Doctor.Who.2005.S01E01.1080p.BluRay.x264-GRP", true},
		{"Doctor.Who.S01E01.1080p.BluRay.x264-GRP", true},
		{"Doctor.Who.1963.S01E01.DVDRip.x264-GRP", false},
	}},
	{"The Office US", "2005-03-24", "English", nil, []titleCase{
		{"The.Office.US.S01E01.1080p.BluRay.x264-GRP", true},
		{"The Office (US) (2005) S01E01 1080p BluRay x265-GRP", true},
		{"The.Office.UK.S01E01.1080p.BluRay.x264-GRP", false},
		{"The.Office.2001.S01E01.1080p.BluRay.x264-GRP", false},
		{"The.Office.S01E01.1080p.BluRay.x264-GRP", false},
		{"The.Office.(US).[US].S01E01.1080p", true},
		{"The Office (US) / The Office (US) S01E01 1080p", true},
		{"The.Office.(US).[UK].S01E01.1080p", false},
	}},
	{"The Office", "2001-07-09", "English", []string{"The Office (UK)"}, []titleCase{
		{"The.Office.UK.S01E01.1080p.BluRay.x264-GRP", true},
		{"The.Office.S01E01.1080p.BluRay.x264-GRP", true},
		{"The.Office.US.S01E01.1080p.BluRay.x264-GRP", false},
	}},
	{"The Office", "2005-03-24", "English", nil, []titleCase{
		{"The.Office.(US).[US].S01E01.1080p", true},
		{"The Office (US) / The Office (US) S01E01 1080p", true},
		{"The.Office.US.2005.S01E01.1080p", true},
		{"The.Office.UK.2001.S01E01.1080p", false},
	}},
	{"RuPaul's Drag Race", "2009-02-02", "English", nil, []titleCase{
		{"RuPauls.Drag.Race.S01E01.1080p.WEB-DL-GRP", true},
	}},
	{"RuPaul's Drag Race UK", "2019-10-03", "English", nil, []titleCase{
		{"RuPauls.Drag.Race.UK.S01E01.1080p.WEB-DL-GRP", true},
		{"RuPauls.Drag.Race.S01E01.1080p.WEB-DL-GRP", false},
	}},
	{"The Good Doctor", "2017-09-25", "English", nil, []titleCase{
		{"The.Good.Doctor.US.S01E01.1080p.WEB-DL-GRP", true},
		{"The.Good.Doctor.KR.S01E01.1080p.WEB-DL-GRP", false},
	}},

	// Anime
	{"Naruto", "2002-10-03", "Japanese", nil, []titleCase{
		{"[Group] Naruto - 105 [1080p].mkv", true},
		{"[Group] Naruto - 001-220 [Batch][1080p]", true},
		{"[Group] Naruto Shippuden - 105 [1080p].mkv", false},
		{"[Group] Naruto - Shippuden - 105 [1080p].mkv", false},
		{"[Naruto] One Piece - 105 [1080p].mkv", false},
		{"[Group] Naruto EP105v2 [1080p].mkv", true},
		{"Naruto Season Two S02E05 1080p WEB-DL-GRP", true},
		{"[Group] Naruto Second Season - 05 [1080p].mkv", false},
	}},
	{"Frieren: Beyond Journey's End", "2023-09-29", "Japanese", []string{"Sousou no Frieren"}, []titleCase{
		{"[SubsPlease] Sousou no Frieren - 12 (1080p) [ABCD1234].mkv", true},
		{"[Erai-raws] Sousou no Frieren - 01 ~ 28 [1080p][Multiple Subtitle]", true},
		{"[Group] Sousou no Frieren / Frieren: Beyond Journey's End - 12 [1080p]", true},
		{"[Group] Sousou no Frieren + Frieren- Beyond Journey's End - 12 [1080p]", true},
		{"[Group] Sousou no Frieren (Frieren Beyond Journeys End) - 12 [1080p]", true},
		{"[Group] Sousou no Frieren - Frieren Beyond Journey's End - 12 [1080p]", true},
		{"[Group] 葬送のフリーレン / Sousou no Frieren - 12 [1080p]", true},
		{"[Nekomoe kissaten][Sousou no Frieren][12][1080p][JPSC]", true},
		{"Frieren.Beyond.Journeys.End.S01E12.1080p.CR.WEB-DL-GRP", true},
		{"[Group] Sousou no Frieren - 12 (S01E12) [1080p]", true},
		{"[Judas] Sousou no Frieren (Season 1) 01-28 (Batch) [1080p]", true},
		{"[Group] Sousou no Frieren BDRip 01-28 [1080p]", true},
		{"[Group] Sousou no Frieren Batch 01-28 [1080p]", true},
		{"[Group] Sousou no Frieren BD 01-28 [1080p]", true},
		{"[Group] Sousou no Frieren BD - 05 [1080p]", true},
		{"[Group] Sousou no Frieren 01-28 Complete S01 [1080p]", true},
		{"[Group] 葬送のフリーレン／Sousou no Frieren - 05 [1080p]", true},
		{"[Group] 葬送のフリーレン｜Sousou no Frieren - 05 [1080p]", true},
		{"[Group] Sousou no Frieren|Frieren: Beyond Journey's End - 05 [1080p]", true},
		{"[Group] Sousou no Frieren - 12v2 (S01E12) [1080p]", true},
		{"[Group] Sousou no Frieren - 12 END (S01E12) [1080p]", true},
		{"[BD] [Group] Sousou no Frieren - 05 [1080p]", true},
		{"[Nekomoe kissaten][Sousou no Frieren][12][1080p] v2", true},
		{"[EMBER] Sousou no Frieren (2023) (Season 1) [1080p] [HEVC]", true},
		{"[Group] Sousou no Frieren 2nd Season - 03 [1080p]", true},
		{"[Group] Sousou no Frieren Season 2 Part 2 - 03 [1080p]", true},
		{"[Group] Sousou no Frieren S2 - 03 [1080p]", true},
		{"[Group] Sousou no Frieren - Marumaru no Mahou - 03 [1080p]", false},
	}},
	{"Mob Psycho 100", "2016-07-12", "Japanese", nil, []titleCase{
		{"[Group] Mob Psycho 100 - 05 [1080p].mkv", true},
		{"[Group] Mob Psycho 100 II - 05 [1080p].mkv", false},
	}},
	{"[Oshi No Ko]", "2023-04-12", "Japanese", nil, []titleCase{
		{"[SubsPlease] Oshi no Ko - 05 (1080p) [ABCD1234].mkv", true},
		{"[Erai-raws] [Oshi no Ko] 2nd Season - 05 [1080p].mkv", true},
		{"[Oshi no Ko] - 05 [1080p].mkv", true},
		{"[BD] [Group] [Oshi no Ko] - 05 [1080p].mkv", true},
		{"[Oshi no Ko] BD 01-11 [1080p]", true},
	}},
	{"Attack on Titan", "2013-04-07", "Japanese", nil, []titleCase{
		{"[Group] 進撃の巨人！／Attack on Titan - 05 [1080p]", true},
		{"[Group] 進撃の巨人／Attack on Titan - 05 [1080p]", true},
		{"[Group] 進撃の巨人！／Attack on Titan Junior High - 05 [1080p]", false},
	}},
	{"Re:Zero", "2016-04-04", "Japanese", []string{"Steins;Gate"}, []titleCase{
		{"Re.Zero.S01E05.1080p.CR.WEB-DL-GRP", true},
		{"[Group] ReZero - 05 [1080p].mkv", true},
		{"Steins.Gate.S01E05.1080p.BluRay-GRP", true},
	}},
	{"Zero", "2021-01-01", "Japanese", nil, []titleCase{
		{"[Group] Fate/Zero - 05 [1080p]", false},
		{"[Group] Fate／Zero - 05 [1080p]", false},
	}},
	{"Fate/Zero", "2011-10-02", "Japanese", nil, []titleCase{
		{"[Group] Fate/Zero - 05 [1080p]", true},
		{"[Group] Fate／Zero - 05 [1080p]", true},
		{"Fate.Zero.S01E05.1080p.BluRay-GRP", true},
	}},
	{"Pokémon", "1997-04-01", "Japanese", nil, []titleCase{
		{"Pokemon.S01E05.1080p.WEB-DL-GRP", true},
		{"[Group] Pokémon - 05 [1080p]", true},
		{"Pokemon.Concierge.S01E01.1080p.NF.WEB-DL-GRP", false},
	}},
	{"葬送のフリーレン", "2023-09-29", "Japanese", nil, []titleCase{
		{"[Group] 葬送のフリーレン - 05 [1080p].mkv", true},
		{"[Group] 薬屋のひとりごと - 05 [1080p].mkv", false},
	}},
}

func TestMatchShowTitle_RealReleases(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	for _, tt := range titleShows {
		show := createTitleShow(t, db, tt.name, tt.premiered, tt.language, tt.aliases...)
		ctx := titleContext(t, db, show, 1, 1, "anime")
		for _, r := range tt.releases {
			t.Run(tt.name+"/"+r.name, func(t *testing.T) {
				assert.Equal(t, r.want, MatchShowTitle(r.name, ctx))
			})
		}
	}
}

// Two versions of the same show in the results, and nothing saved that tells which one is right.
func TestUnknownCountryIsNotGuessed(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	us := schema.SearchResponse{Title: "The.Office.US.S01E01.1080p.WEB-DL-GRP", Seeders: 300}
	uk := schema.SearchResponse{Title: "The.Office.UK.S01E01.1080p.WEB-DL-GRP", Seeders: 12}
	plain := schema.SearchResponse{Title: "The.Office.S01E01.1080p.WEB-DL-GRP", Seeders: 5}
	dated := schema.SearchResponse{Title: "The.Office.UK.2001.S01E01.1080p.WEB-DL-GRP", Seeders: 5}
	all := []schema.SearchResponse{us, uk, plain, dated}

	show := createTitleShow(t, db, "The Office", "2001-07-09", "English")
	ctx := titleContext(t, db, show, 1, 1, "standard")
	assert.ElementsMatch(t, []schema.SearchResponse{plain, dated}, FilterAndScoreResponses(all, nil, ctx))
	assert.Equal(t, 2, SummarizeRejections(all, nil, ctx).RejectedMismatch)
	for _, item := range EvaluateAndSortResponses([]schema.SearchResponse{us, uk}, nil, ctx) {
		assert.False(t, item.PassedFilter)
		assert.Contains(t, item.RejectionReason, "Unclear country")
	}

	// With one version only there is nothing to choose between.
	assert.Len(t, FilterAndScoreResponses([]schema.SearchResponse{uk, plain}, nil, ctx), 2)

	// The alias that the message asks for settles it.
	show = createTitleShow(t, db, "The Office", "2001-07-09", "English", "The Office UK")
	ctx = titleContext(t, db, show, 1, 1, "standard")
	assert.ElementsMatch(t, []schema.SearchResponse{uk, plain, dated}, FilterAndScoreResponses(all, nil, ctx))
}

func TestManualSearchShowsRejectedTitlesWithReason(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	show := createTitleShow(t, db, "The Office US", "2005-03-24", "English")
	ctx := titleContext(t, db, show, 1, 1, "standard")

	reasons := map[string]string{
		"The.Office.US.S01E01.1080p.WEB-DL-GRP":   "",
		"The.Office.US.S01E02.1080p.WEB-DL-GRP":   "Episode mismatch",
		"The.Office.UK.S01E01.1080p.WEB-DL-GRP":   "Different version of the show (UK)",
		"The.Office.2001.S01E01.1080p.WEB-DL-GRP": "Different version of the show (2001)",
		"The.Office.S01E01.1080p.WEB-DL-GRP":      "Does not say it is the US version",
		"Office.Ladies.S01E01.1080p.WEB-DL-GRP":   "Different show",
	}
	var responses []schema.SearchResponse
	for title := range reasons {
		responses = append(responses, schema.SearchResponse{Title: title, Seeders: 10})
	}
	results := EvaluateAndSortResponses(responses, nil, ctx)
	require.Len(t, results, len(reasons))
	for _, result := range results {
		assert.Equal(t, reasons[result.Title], result.RejectionReason, result.Title)
	}
}

// Prowlarr removes "|" from the file name, so the title is checked too.
func TestDualTitleLostInFileName(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	show := createTitleShow(t, db, "Attack on Titan", "2013-04-07", "Japanese")
	ctx := titleContext(t, db, show, 1, 5, "anime")
	result := EvaluateResponse(schema.SearchResponse{
		Title:    "[Group] Shingeki no Kyojin | Attack on Titan - 05 [1080p]",
		Filename: "[Group] Shingeki no Kyojin  Attack on Titan - 05 [1080p].torrent",
	}, nil, ctx)
	assert.True(t, result.PassedFilter, result.RejectionReason)
}

type recordingDownloader struct {
	EpisodeDownloaderInterface
	downloaded []string
}

func (d *recordingDownloader) DownloadEpisode(_ model.Episode, response schema.SearchResponse, _ ...int) error {
	d.downloaded = append(d.downloaded, response.Title)
	return nil
}

// startFakeProwlarr answers each query with the given function and records the queries.
func startFakeProwlarr(t *testing.T, db *sqlx.DB, answer func(query string) []schema.SearchResponse) func() []string {
	t.Helper()
	var mu sync.Mutex
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" {
			_, _ = w.Write([]byte(`[{"id": 1, "name": "Fake", "enable": true}]`))
			return
		}
		query := r.URL.Query().Get("query")
		mu.Lock()
		queries = append(queries, query)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(answer(query))
	}))
	t.Cleanup(server.Close)

	address, err := url.Parse(server.URL)
	require.NoError(t, err)
	host, port := "http://"+address.Hostname(), address.Port()
	service, err := configService.NewConfigService(configRepository.NewAppConfigRepository(db, false), nil)
	require.NoError(t, err)
	_, err = service.Update(&schemas.UpdateConfigInput{ProwlarrHost: &host, ProwlarrPort: &port})
	require.NoError(t, err)
	config.SetConfigService(service)
	t.Cleanup(func() { config.SetConfigService(nil) })
	config.ProwlarrCooldownCache.Clear()
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), queries...)
	}
}

func createAiredEpisode(t *testing.T, db *sqlx.DB, showID int64, season, number int) model.Episode {
	t.Helper()
	seasonID, err := seasonRepository.NewSeasonRepository(db).Create(seasonModel.Season{ShowID: showID, Number: season})
	require.NoError(t, err)
	episode := model.Episode{
		ShowID: showID, SeasonID: seasonID, Name: "Episode", Season: season, Number: number,
		Tracking: model.TrackingWanted, AirStamp: time.Now().Add(-24 * time.Hour).Unix(),
	}
	episode.ID, err = episodeRepository.NewEpisodeRepository(db).Create(episode)
	require.NoError(t, err)
	return episode
}

func TestAutomaticSearch_PicksRightShowOverMoreSeeders(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	show := createTitleShow(t, db, "FBI", "2018-09-25", "English")
	episode := createAiredEpisode(t, db, show.ID, 6, 5)

	right := "FBI.S06E05.1080p.WEB.h264-ETHEL"
	wrong := "FBI.Most.Wanted.S06E05.1080p.WEB.h264-ETHEL"
	startFakeProwlarr(t, db, func(string) []schema.SearchResponse {
		return []schema.SearchResponse{
			{Title: wrong, InfoHash: "wrong", Seeders: 300},
			{Title: right, InfoHash: "right", Seeders: 12},
		}
	})

	downloader := &recordingDownloader{}
	search := NewEpisodeSearchService(db, slog.Default(), &EpisodeSearcher{}, downloader,
		episodeRepository.NewEpisodeRepository(db), showRepository.NewShowRepository(db))
	require.NoError(t, search.ProcessSingleEpisode(int(episode.ID)))
	assert.Equal(t, []string{right}, downloader.downloaded)

	// Manual search keeps the wrong one in the list, after the right one.
	results, err := (&EpisodeSearcher{}).SearchAliasForEpisode(episode, show, "FBI", db, SearchOptions{SkipCooldown: true})
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, right, results[0].Title)
	assert.True(t, results[0].PassedFilter)
	assert.Equal(t, wrong, results[1].Title)
	assert.False(t, results[1].PassedFilter)
}

func TestSearchQueries_SameForAutomaticAndManual(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	queries := startFakeProwlarr(t, db, func(string) []schema.SearchResponse { return nil })
	searcher := &EpisodeSearcher{}

	for name, want := range map[string]string{
		"Law & Order":                      "Law and Order S01E02",
		"Shōgun":                           "Shogun S01E02",
		"What If...?":                      "What If S01E02",
		"Re:Zero":                          "Re Zero S01E02",
		"The X-Files":                      "The X Files S01E02",
		"S.W.A.T.":                         "SWAT S01E02",
		"Agents of S.H.I.E.L.D.":           "Agents of SHIELD S01E02",
		"Bleach - Thousand-Year Blood War": "Bleach Thousand Year Blood War S01E02",
	} {
		show := createTitleShow(t, db, name, "2020-01-01", "English")
		episode := createAiredEpisode(t, db, show.ID, 1, 2)

		before := len(queries())
		_, err := searcher.SearchEpisodeAliases(episode, show, db, SearchOptions{})
		require.NoError(t, err)
		assert.Equal(t, []string{want}, queries()[before:], "automatic: "+name)

		before = len(queries())
		_, err = searcher.SearchAliasForEpisode(episode, show, name, db, SearchOptions{SkipCooldown: true})
		require.NoError(t, err)
		assert.Equal(t, []string{want}, queries()[before:], "manual: "+name)
	}
}

func TestSearchQueries_NoRepeatedOrEmpty(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	queries := startFakeProwlarr(t, db, func(string) []schema.SearchResponse { return nil })
	show := createTitleShow(t, db, "Re:Zero", "2016-04-04", "Japanese", "Re Zero", "Starting Life", "???")
	patternsRepo := showSearchPatternsRepository.NewShowSearchPatternsRepository(db)
	require.NoError(t, patternsRepo.Replace(show.ID, []string{"{show} 1080p"}))
	episode := createAiredEpisode(t, db, show.ID, 1, 2)

	_, err := (&EpisodeSearcher{}).SearchEpisodeAliases(episode, show, db, SearchOptions{SkipCooldown: true})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"Re Zero S01E02", "Re Zero 1080p", "Starting Life S01E02"}, queries())
}

// The US version has better quality and more seeders, but the UK one has the year of the show.
func TestUnknownCountry_YearSettlesIt(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	show := createTitleShow(t, db, "The Office", "2001-07-09", "English")
	ctx := titleContext(t, db, show, 1, 1, "standard")
	us := schema.SearchResponse{Title: "The.Office.US.S01E01.1080p.WEB-DL-GRP", Seeders: 300}
	uk := schema.SearchResponse{Title: "The.Office.UK.2001.S01E01.720p.WEB-DL-GRP", Seeders: 12}
	assert.Equal(t, []schema.SearchResponse{uk}, FilterAndScoreResponses([]schema.SearchResponse{us, uk}, nil, ctx))

	// Two versions that started within a year of each other: the year settles nothing.
	show = createTitleShow(t, db, "The Traitors", "2022-11-29", "English")
	ctx = titleContext(t, db, show, 1, 1, "standard")
	assert.Empty(t, FilterAndScoreResponses([]schema.SearchResponse{
		{Title: "The.Traitors.UK.2022.S01E01.1080p.WEB-DL-GRP", Seeders: 12},
		{Title: "The.Traitors.US.2023.S01E01.1080p.WEB-DL-GRP", Seeders: 300},
	}, nil, ctx))
}

func TestAutomaticSearch_ChecksOtherAliasesWhenCountryIsInDoubt(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	show := createTitleShow(t, db, "The Office", "2001-07-09", "English", "The Office Original")
	episode := createAiredEpisode(t, db, show.ID, 1, 1)
	queries := startFakeProwlarr(t, db, func(query string) []schema.SearchResponse {
		if query == "The Office S01E01" {
			return []schema.SearchResponse{{Title: "The.Office.US.S01E01.2160p.WEB-DL-GRP", InfoHash: "us", Seeders: 300}}
		}
		return []schema.SearchResponse{{Title: "The.Office.UK.S01E01.1080p.WEB-DL-GRP", InfoHash: "uk", Seeders: 12}}
	})

	downloader := &recordingDownloader{}
	search := NewEpisodeSearchService(db, slog.Default(), &EpisodeSearcher{}, downloader,
		episodeRepository.NewEpisodeRepository(db), showRepository.NewShowRepository(db))
	require.NoError(t, search.ProcessSingleEpisode(int(episode.ID)))
	assert.Len(t, queries(), 2)
	assert.Empty(t, downloader.downloaded)
}

// The US version fits the year of the show only because one year of difference is allowed.
func TestAutomaticSearch_ChecksOtherAliasesWhenYearIsNotExact(t *testing.T) {
	db := testutils.GetTestDB()
	defer db.Close()
	show := createTitleShow(t, db, "The Traitors", "2022-11-29", "English", "The Traitors Original")
	episode := createAiredEpisode(t, db, show.ID, 1, 1)
	queries := startFakeProwlarr(t, db, func(query string) []schema.SearchResponse {
		if query == "The Traitors S01E01" {
			return []schema.SearchResponse{{Title: "The.Traitors.US.2023.S01E01.2160p.WEB-DL-GRP", InfoHash: "us", Seeders: 300}}
		}
		return []schema.SearchResponse{{Title: "The.Traitors.UK.2022.S01E01.1080p.WEB-DL-GRP", InfoHash: "uk", Seeders: 12}}
	})

	downloader := &recordingDownloader{}
	search := NewEpisodeSearchService(db, slog.Default(), &EpisodeSearcher{}, downloader,
		episodeRepository.NewEpisodeRepository(db), showRepository.NewShowRepository(db))
	require.NoError(t, search.ProcessSingleEpisode(int(episode.ID)))
	assert.Len(t, queries(), 2)
	assert.Empty(t, downloader.downloaded)
}

// titleShowContexts returns the context of every show in the table and all its releases.
func titleShowContexts() ([]filter.Context, []schema.SearchResponse) {
	var contexts []filter.Context
	var responses []schema.SearchResponse
	for _, show := range titleShows {
		year, _ := strconv.Atoi(show.premiered[:4])
		contexts = append(contexts, filter.Context{Titles: append([]string{show.name}, show.aliases...), Year: year, Language: show.language})
		for _, release := range show.releases {
			responses = append(responses, schema.SearchResponse{Title: release.name})
		}
	}
	return contexts, responses
}

// The RSS feed reads each release once for all shows, and must decide the same as one by one.
func TestFilterByShow_SameAsOneByOne(t *testing.T) {
	contexts, responses := titleShowContexts()
	releases := ParseReleases(responses)
	for _, ctx := range contexts {
		known := knownForms(ctx)
		checked := withCountryCheck(releases, known, ctx)
		var want []schema.SearchResponse
		for _, response := range responses {
			if matchResponseTitle(response, checked).ok {
				want = append(want, response)
			}
		}
		assert.Equal(t, want, FilterByShow(releases, ctx), ctx.Titles[0])
	}
}

// One RSS poll: 100 releases compared with 100 shows.
func BenchmarkFilterByShow(b *testing.B) {
	contexts, responses := titleShowContexts()
	for len(contexts) < 100 {
		contexts = append(contexts, contexts...)
	}
	b.ReportAllocs()
	for b.Loop() {
		releases := ParseReleases(responses[:100])
		for _, ctx := range contexts[:100] {
			FilterByShow(releases, ctx)
		}
	}
}
