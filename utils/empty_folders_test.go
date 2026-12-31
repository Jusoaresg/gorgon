package utils

import (
	"os"
	"path/filepath"
	"testing"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTestFile(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, []byte("x"), 0644))
}

func TestDeleteSymlink_RemovesFoldersOnlyAfterLastEpisode(t *testing.T) {
	shows := filepath.Join(t.TempDir(), "shows")
	first := filepath.Join(shows, "My Show", "Season 1", "My Show - S1E1 - A.mkv")
	second := filepath.Join(shows, "My Show", "Season 1", "My Show - S1E2 - B.mkv")
	writeTestFile(t, first)
	writeTestFile(t, second)

	require.NoError(t, DeleteSymlink(shows, "My Show", episodeModel.Episode{Season: 1, Number: 1, Name: "A"}, epContentModel.EpisodeContent{Name: "a.mkv"}))
	assert.NoFileExists(t, first)
	assert.FileExists(t, second)

	require.NoError(t, DeleteSymlink(shows, "My Show", episodeModel.Episode{Season: 1, Number: 2, Name: "B"}, epContentModel.EpisodeContent{Name: "b.mkv"}))
	assert.NoDirExists(t, filepath.Join(shows, "My Show"))
	assert.DirExists(t, shows)
}

func TestRemoveEmptyShowFolders(t *testing.T) {
	shows := filepath.Join(t.TempDir(), "shows")
	poster := filepath.Join(shows, "With Poster", "poster.jpg")
	writeTestFile(t, poster)
	require.NoError(t, os.MkdirAll(filepath.Join(shows, "With Poster", "Season 1"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(shows, "With Poster", "Extras"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(shows, "Empty", "Season 1"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(shows, "Empty", "Season 2"), 0755))

	RemoveEmptyShowFolders(shows, "With Poster")
	RemoveEmptyShowFolders(shows, "Empty")

	assert.FileExists(t, poster)
	assert.NoDirExists(t, filepath.Join(shows, "With Poster", "Season 1"))
	assert.DirExists(t, filepath.Join(shows, "With Poster", "Extras"))
	assert.NoDirExists(t, filepath.Join(shows, "Empty"))
}

func TestRemoveEmptyFolders_StaysInsideLibrary(t *testing.T) {
	base := t.TempDir()
	shows := filepath.Join(base, "shows")
	outside := filepath.Join(base, "shows-other")
	require.NoError(t, os.MkdirAll(shows, 0755))
	require.NoError(t, os.MkdirAll(outside, 0755))

	removeEmptyFolders(shows, shows)
	removeEmptyFolders(shows, outside)
	RemoveEmptyShowFolders(shows, "..")
	RemoveEmptyShowFolders(shows, ".")

	assert.DirExists(t, shows)
	assert.DirExists(t, outside)
}

func TestRemoveEmptyShowFolders_DoesNotFollowSymlinks(t *testing.T) {
	base := t.TempDir()
	shows := filepath.Join(base, "shows")
	other := filepath.Join(base, "other-disk", "Season 1")
	require.NoError(t, os.MkdirAll(shows, 0755))
	require.NoError(t, os.MkdirAll(other, 0755))
	if err := os.Symlink(filepath.Dir(other), filepath.Join(shows, "Linked")); err != nil {
		t.Skip("symlinks are not available")
	}

	RemoveEmptyShowFolders(shows, "Linked")
	require.NoError(t, CleanBrokenSymlinksInSeason(shows, "Linked", 1))
	removeEmptyFolders(shows, filepath.Join(shows, "Linked", "Season 1"))
	assert.DirExists(t, other)
	_, err := os.Lstat(filepath.Join(shows, "Linked"))
	assert.NoError(t, err)
}

func TestRemoveEmptyShowFolders_NamesThatAreNotFolders(t *testing.T) {
	base := t.TempDir()
	shows := filepath.Join(base, "shows")
	inRoot := filepath.Join(shows, "Season 1")
	above := filepath.Join(base, "Season 1")
	require.NoError(t, os.MkdirAll(inRoot, 0755))
	require.NoError(t, os.MkdirAll(above, 0755))

	for _, name := range []string{"", ".", ".."} {
		RemoveEmptyShowFolders(shows, name)
		require.NoError(t, CleanBrokenSymlinksInSeason(shows, name, 1))
	}
	assert.DirExists(t, inRoot)
	assert.DirExists(t, above)
}

func TestCreateMediaLink_WhileFoldersAreCleaned(t *testing.T) {
	base := t.TempDir()
	shows := filepath.Join(base, "shows")
	source := filepath.Join(base, "downloads", "a.mkv")
	writeTestFile(t, source)
	require.NoError(t, os.MkdirAll(shows, 0755))
	dest := filepath.Join(shows, "Show", "Season 1", "a.mkv")

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				RemoveEmptyShowFolders(shows, "Show")
			}
		}
	}()
	for range 300 {
		if !assert.NoError(t, CreateMediaLink(source, dest, LinkModeHardlink)) {
			break
		}
		_ = os.Remove(dest)
	}
	close(stop)
	<-done
}

func TestDeleteSymlink_KeepsFolderThatIsNotOfTheShow(t *testing.T) {
	shows := filepath.Join(t.TempDir(), "shows")
	stored := filepath.Join(shows, "Season 1", "a.mkv")
	own := filepath.Join(shows, "My Show", "S01", "b.mkv")
	writeTestFile(t, stored)
	writeTestFile(t, own)

	ep := episodeModel.Episode{Season: 1, Number: 1}
	require.NoError(t, DeleteSymlink(shows, "My Show", ep, epContentModel.EpisodeContent{Name: "a.mkv", FilePath: stored}))
	assert.NoFileExists(t, stored)
	assert.DirExists(t, filepath.Dir(stored))

	require.NoError(t, DeleteSymlink(shows, "My Show", ep, epContentModel.EpisodeContent{Name: "b.mkv", FilePath: own}))
	assert.NoDirExists(t, filepath.Join(shows, "My Show"))
}
