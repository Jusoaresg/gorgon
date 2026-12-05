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
