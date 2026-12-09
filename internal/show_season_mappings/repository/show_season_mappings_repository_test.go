package repository

import (
	"testing"

	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/internal/show_season_mappings/model"
	"github.com/jusoaresg/gorgon/testutils"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShowSeasonMappingsRepository_ReplaceAndGet(t *testing.T) {
	db := testutils.GetTestDB()
	showRepo := showRepository.NewShowRepository(db)
	showID, err := showRepo.Create(testutils.MakeFakeShow())
	require.NoError(t, err)

	repo := NewShowSeasonMappingsRepository(db)

	initial, err := repo.GetByShowID(showID)
	require.NoError(t, err)
	assert.Empty(t, initial)

	input := []model.ShowSeasonMapping{
		{
			TVMazeSeason:        2,
			StartEpisode:        13,
			EndEpisode:          24,
			ReleaseSeason:       2,
			ReleasePart:         2,
			ReleaseStartEpisode: 1,
			SearchPattern:       "{alias} 2nd Season Part 2 - {episode:00}",
		},
		{
			TVMazeSeason:  3,
			StartEpisode:  0, // should default to 1
			ReleaseSeason: 1,
			ReleasePart:   3,
		},
	}

	require.NoError(t, repo.Replace(showID, input))

	stored, err := repo.GetByShowID(showID)
	require.NoError(t, err)
	require.Len(t, stored, 2)

	assert.Equal(t, 2, stored[0].TVMazeSeason)
	assert.Equal(t, 13, stored[0].StartEpisode)
	assert.Equal(t, 24, stored[0].EndEpisode)
	assert.Equal(t, 2, stored[0].ReleaseSeason)
	assert.Equal(t, 2, stored[0].ReleasePart)
	assert.Equal(t, 1, stored[0].ReleaseStartEpisode)
	assert.Equal(t, "{alias} 2nd Season Part 2 - {episode:00}", stored[0].SearchPattern)
	assert.Equal(t, 0, stored[0].Position)

	assert.Equal(t, 3, stored[1].TVMazeSeason)
	assert.Equal(t, 1, stored[1].StartEpisode)
	assert.Equal(t, 0, stored[1].EndEpisode)
	assert.Equal(t, 1, stored[1].ReleaseSeason)
	assert.Equal(t, 3, stored[1].ReleasePart)
	assert.Equal(t, 1, stored[1].Position)

	// Replace with empty list clears mappings
	require.NoError(t, repo.Replace(showID, nil))
	cleared, err := repo.GetByShowID(showID)
	require.NoError(t, err)
	assert.Empty(t, cleared)
}
