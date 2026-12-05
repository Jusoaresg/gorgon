package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/testutils"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type spyTorrentDeleter struct {
	deletedHashes [][]string
}

func (s *spyTorrentDeleter) DeleteTorrent(hash string, deleteFiles bool) error {
	s.deletedHashes = append(s.deletedHashes, []string{hash})
	return nil
}

func (s *spyTorrentDeleter) DeleteTorrents(hashes []string, deleteFiles bool) error {
	s.deletedHashes = append(s.deletedHashes, hashes)
	return nil
}

func TestDeleteDownloadedEpisode_PreservesSharedBatchTorrentUntilLastEpisode(t *testing.T) {
	h, epRepo, showRepo, seasonRepo := newEpisodeTestHandler()

	tmpDir := t.TempDir()
	showsDir := filepath.Join(tmpDir, "shows")
	dlDir := filepath.Join(tmpDir, "downloads")
	require.NoError(t, os.MkdirAll(showsDir, 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(dlDir, "Pack"), 0755))

	ep1File := filepath.Join(dlDir, "Pack", "S01E01.mkv")
	ep2File := filepath.Join(dlDir, "Pack", "S01E02.mkv")
	require.NoError(t, os.WriteFile(ep1File, []byte("ep1"), 0644))
	require.NoError(t, os.WriteFile(ep2File, []byte("ep2"), 0644))

	spy := &spyTorrentDeleter{}
	h.LoadConfig = func() (*schemas.ConfigFile, error) {
		return &schemas.ConfigFile{
			ShowsFolder:               showsDir,
			QBittorrentDownloadFolder: dlDir,
		}, nil
	}
	h.NewTorrentClient = func(_ *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return spy, nil
	}

	show := testutils.MakeFakeShow()
	showID, err := showRepo.Create(show)
	require.NoError(t, err)

	season := testutils.MakeFakeSeason()
	season.ShowID = showID
	season.Number = 1
	seasonID, err := seasonRepo.Create(season)
	require.NoError(t, err)

	ep1 := testutils.MakeFakeEpisode()
	ep1.ShowID = showID
	ep1.SeasonID = seasonID
	ep1.Season = 1
	ep1.Number = 1
	ep1.Tracking = episodeModel.TrackingDownloaded
	ep1ID, err := epRepo.Create(ep1)
	require.NoError(t, err)

	ep2 := testutils.MakeFakeEpisode()
	ep2.ShowID = showID
	ep2.SeasonID = seasonID
	ep2.Season = 1
	ep2.Number = 2
	ep2.Tracking = episodeModel.TrackingDownloaded
	ep2ID, err := epRepo.Create(ep2)
	require.NoError(t, err)

	sharedHash := "sharedbatchhash0123456789abcdef012345678"
	_, err = h.EpisodeTorrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
		EpisodeId: ep1ID,
		Hash:      sharedHash,
		IsBatch:   true,
	})
	require.NoError(t, err)
	_, err = h.EpisodeTorrentRepo.Upsert(episodeTorrentModel.EpisodeTorrent{
		EpisodeId: ep2ID,
		Hash:      sharedHash,
		IsBatch:   true,
	})
	require.NoError(t, err)

	_, err = h.EpisodeContentRepo.Create(epContentModel.EpisodeContent{EpisodeId: ep1ID, Name: "Pack/S01E01.mkv"})
	require.NoError(t, err)
	_, err = h.EpisodeContentRepo.Create(epContentModel.EpisodeContent{EpisodeId: ep2ID, Name: "Pack/S01E02.mkv"})
	require.NoError(t, err)

	// 1. Delete episode 1: torrent MUST NOT be deleted from qBittorrent and download file must stay intact
	e := echo.New()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/database/show/episode/"+strconv.FormatInt(ep1ID, 10), nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(strconv.FormatInt(ep1ID, 10))
	require.NoError(t, h.DeleteDownloadedEpisode(c))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, spy.deletedHashes, "shared batch torrent must not be deleted while another episode uses it")
	_, statErr := os.Stat(ep1File)
	assert.NoError(t, statErr, "underlying batch download file must remain intact while shared")

	// 2. Delete episode 2 (last episode): torrent SHOULD now be deleted from qBittorrent
	req2 := httptest.NewRequest(http.MethodDelete, "/api/v1/database/show/episode/"+strconv.FormatInt(ep2ID, 10), nil)
	rec2 := httptest.NewRecorder()
	c2 := e.NewContext(req2, rec2)
	c2.SetParamNames("id")
	c2.SetParamValues(strconv.FormatInt(ep2ID, 10))
	require.NoError(t, h.DeleteDownloadedEpisode(c2))
	assert.Equal(t, http.StatusOK, rec2.Code)
	require.Len(t, spy.deletedHashes, 1)
	assert.Equal(t, []string{sharedHash}, spy.deletedHashes[0])
}
