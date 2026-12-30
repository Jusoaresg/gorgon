package service

import (
	"testing"

	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	"github.com/jusoaresg/gorgon/internal/filter"
	"github.com/stretchr/testify/assert"
)

func TestEvaluateResponse_DetectsBatchFlag(t *testing.T) {
	ctx := filter.Context{
		Show:     "Frieren",
		Season:   1,
		Episode:  5,
		ShowType: "anime",
	}

	batchResp := schema.SearchResponse{
		Title:    "[Erai-raws] Frieren - 01~28 [1080p][Batch]",
		Filename: "[Erai-raws] Frieren - 01~28 [1080p][Batch]",
		InfoHash: "batchhash12345678901234567890123456789012",
	}
	evalBatch := EvaluateResponse(batchResp, nil, ctx)
	assert.True(t, evalBatch.IsBatch)
	assert.Equal(t, 1, evalBatch.BatchStartEp)
	assert.Equal(t, 28, evalBatch.BatchEndEp)

	singleResp := schema.SearchResponse{
		Title:    "[SubsPlease] Frieren - 05 (1080p) [ABCD1234].mkv",
		Filename: "[SubsPlease] Frieren - 05 (1080p) [ABCD1234].mkv",
		InfoHash: "singlehash234567890123456789012345678901",
	}
	evalSingle := EvaluateResponse(singleResp, nil, ctx)
	assert.False(t, evalSingle.IsBatch)
	assert.True(t, evalSingle.EpisodeMatched)
	assert.True(t, evalSingle.PassedFilter)
}

func TestEvaluateResponse_BatchCoverage(t *testing.T) {
	ctx := filter.Context{Show: "Show", Season: 1, Episode: 1, ShowType: "standard"}
	for title, want := range map[string]struct{ label, csv string }{
		"Show S01-S03 1080p":           {"S01-S03", "1,2,3"},
		"Show S01+S03":                 {"S01, S03", "1,3"},
		"Show S01-S03+S05":             {"S01-S03, S05", "1,2,3,5"},
		"Show S02 1080p":               {"S02", "2"},
		"Show Complete Series 1080p":   {"All seasons", ""},
		"Show Batch":                   {"", ""},
		"Show S01E01 1080p WEB-DL.mkv": {"", ""},
	} {
		got := EvaluateResponse(schema.SearchResponse{Title: title, Filename: title}, nil, ctx)
		assert.Equal(t, want.label, got.BatchSeasonsLabel(), title)
		assert.Equal(t, want.csv, got.BatchSeasonsCSV(), title)
	}
}
