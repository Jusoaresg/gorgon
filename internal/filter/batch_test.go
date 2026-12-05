package filter

import "testing"

func TestIsBatchRelease(t *testing.T) {
	tests := []struct {
		name        string
		title       string
		wantBatch   bool
		wantSeason  int
		wantStartEp int
		wantEndEp   int
	}{
		{
			name:        "Anime bracket batch with tilde range",
			title:       "[Erai-raws] Frieren - 01~28 [1080p][Multiple Subtitle][Batch]",
			wantBatch:   true,
			wantSeason:  0,
			wantStartEp: 1,
			wantEndEp:   28,
		},
		{
			name:        "Anime paren batch with hyphen range",
			title:       "[Judas] Jujutsu Kaisen (Season 1) 01-24 (Batch) [1080p]",
			wantBatch:   true,
			wantSeason:  1,
			wantStartEp: 1,
			wantEndEp:   24,
		},
		{
			name:        "Standard S01E01-E12 range",
			title:       "Show.Name.S01E01-E12.1080p.WEB-DL.x264-GRP",
			wantBatch:   true,
			wantSeason:  1,
			wantStartEp: 1,
			wantEndEp:   12,
		},
		{
			name:        "Standard E01-E12 without season",
			title:       "Show.Name.E01-E12.1080p.BluRay",
			wantBatch:   true,
			wantSeason:  0,
			wantStartEp: 1,
			wantEndEp:   12,
		},
		{
			name:        "Episode 01-12 word range",
			title:       "Show Name Episode 01-12 [1080p]",
			wantBatch:   true,
			wantSeason:  0,
			wantStartEp: 1,
			wantEndEp:   12,
		},
		{
			name:        "Standalone S01 season pack",
			title:       "Breaking.Bad.S01.1080p.BluRay.x264-GRP",
			wantBatch:   true,
			wantSeason:  1,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Standalone Season 2 pack",
			title:       "Attack on Titan Season 2 [1080p BD]",
			wantBatch:   true,
			wantSeason:  2,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Multi-season S01-S02",
			title:       "Show.Name.S01-S02.1080p.BluRay.x265-GRP",
			wantBatch:   true,
			wantSeason:  1,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Complete keyword",
			title:       "Breaking.Bad.Complete.Series.1080p.BluRay",
			wantBatch:   true,
			wantSeason:  0,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Volume range Vol.1-3",
			title:       "[Group] Show Name Vol.1-3 [BD 1080p]",
			wantBatch:   true,
			wantSeason:  0,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Single standard episode",
			title:       "Breaking.Bad.S01E05.1080p.WEB-DL.DDP5.1.H.264-GRP.mkv",
			wantBatch:   false,
			wantSeason:  0,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Single anime episode",
			title:       "[SubsPlease] Frieren - 05 (1080p) [1234ABCD].mkv",
			wantBatch:   false,
			wantSeason:  0,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Single anime episode with season number before hyphen",
			title:       "[SubsPlease] KonoSuba 3 - 05 (1080p) [ABCD1234].mkv",
			wantBatch:   false,
			wantSeason:  0,
			wantStartEp: 0,
			wantEndEp:   0,
		},
		{
			name:        "Single anime episode with 2nd Season",
			title:       "[Erai-raws] Show 2nd Season - 03 [1080p][ABCD1234].mkv",
			wantBatch:   false,
			wantSeason:  0,
			wantStartEp: 0,
			wantEndEp:   0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotBatch, gotSeason, gotStart, gotEnd := IsBatchRelease(tc.title)
			if gotBatch != tc.wantBatch || gotSeason != tc.wantSeason || gotStart != tc.wantStartEp || gotEnd != tc.wantEndEp {
				t.Errorf("IsBatchRelease(%q) = (%v, S%d, %d-%d), want (%v, S%d, %d-%d)",
					tc.title, gotBatch, gotSeason, gotStart, gotEnd,
					tc.wantBatch, tc.wantSeason, tc.wantStartEp, tc.wantEndEp)
			}
		})
	}
}

func TestExtractSingleEpisode(t *testing.T) {
	tests := []struct {
		name      string
		title     string
		showType  string
		wantFound bool
		wantS     int
		wantE     int
	}{
		{"Standard S02E07", "Breaking.Bad.S02E07.1080p.WEB-DL.mkv", "standard", true, 2, 7},
		{"Anime hyphen ep", "[SubsPlease] Frieren - 14 (1080p) [ABCD1234].mkv", "anime", true, 1, 14},
		{"Anime season 2", "[Erai-raws] Show Season 2 - 03 [1080p].mkv", "anime", true, 2, 3},
		{"Batch returns not found", "Show.Name.S01.1080p.BluRay.x264", "standard", false, 0, 0},
		{"Anime batch returns not found", "[Judas] Show - 01-12 [Batch][1080p]", "anime", false, 0, 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			found, s, e := ExtractSingleEpisode(tc.title, tc.showType)
			if found != tc.wantFound || s != tc.wantS || e != tc.wantE {
				t.Errorf("ExtractSingleEpisode(%q, %q) = (%v, %d, %d), want (%v, %d, %d)",
					tc.title, tc.showType, found, s, e, tc.wantFound, tc.wantS, tc.wantE)
			}
		})
	}
}

func TestIsExtraMediaFile(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"Show S01/Extras/NCOP1.mkv", true},
		{"Show S01/Specials/Special 01.mkv", true},
		{"Show S01/[Group] Show - NCED01 [1080p].mkv", true},
		{"Show S01/[Group] Show - OP01 [1080p].mkv", true},
		{"Show S01/[Group] Show - OVA 01 [1080p].mkv", true},
		{"Show S01/Show.S00E01.Special.1080p.mkv", true},
		{"Show S01/Sample/show.sample.mkv", true},
		{"Show S01/Show.S01E05.A.Special.Day.1080p.mkv", false},
		{"Show S01/[SubsPlease] Frieren - 05 (1080p).mkv", false},
	}

	for _, tc := range tests {
		if got := IsExtraMediaFile(tc.path); got != tc.want {
			t.Errorf("IsExtraMediaFile(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
