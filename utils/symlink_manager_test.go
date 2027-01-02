package utils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSymlinkManager_CreateAndCheckBroken(t *testing.T) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")

	_ = os.MkdirAll(downloadDir, 0755)

	targetFile := filepath.Join(downloadDir, "Show.S01E01.mkv")
	err := os.WriteFile(targetFile, []byte("dummy video"), 0644)
	assert.NoError(t, err)

	destFile := filepath.Join(showsDir, "My Show", "Season 1", "My Show - S1E1 - Pilot.mkv")

	err = CreateSymlink(targetFile, destFile)
	assert.NoError(t, err)

	// Verify symlink exists
	info, err := os.Lstat(destFile)
	assert.NoError(t, err)
	assert.True(t, info.Mode()&os.ModeSymlink != 0)

	// Verify symlink is NOT broken
	broken, err := IsSymlinkBroken(destFile)
	assert.NoError(t, err)
	assert.False(t, broken)

	// Remove target file
	err = os.Remove(targetFile)
	assert.NoError(t, err)

	// Verify symlink IS now broken
	broken, err = IsSymlinkBroken(destFile)
	assert.NoError(t, err)
	assert.True(t, broken)
}

func TestSymlinkManager_DeleteSymlink_ExactAndFuzzy(t *testing.T) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")
	_ = os.MkdirAll(downloadDir, 0755)

	targetFile := filepath.Join(downloadDir, "Show.S01E01.mkv")
	_ = os.WriteFile(targetFile, []byte("dummy video"), 0644)

	destFile := filepath.Join(showsDir, "My Show", "Season 1", "My Show - S1E1 - Old Title.mkv")
	err := CreateSymlink(targetFile, destFile)
	assert.NoError(t, err)

	// Episode model has updated title "New Title"
	ep := episodeModel.Episode{
		Season: 1,
		Number: 1,
		Name:   "New Title",
	}
	content := epContentModel.EpisodeContent{
		Name: "Show.S01E01.mkv",
	}

	// DeleteSymlink should delete it even though episode.Name changed!
	err = DeleteSymlink(showsDir, "My Show", ep, content)
	assert.NoError(t, err)

	_, err = os.Lstat(destFile)
	assert.True(t, os.IsNotExist(err), "Symlink should have been deleted")
}

func TestSymlinkManager_CleanBrokenSymlinksInSeason(t *testing.T) {
	tempDir := t.TempDir()
	showsDir := filepath.Join(tempDir, "shows")
	seasonDir := filepath.Join(showsDir, "My Show", "Season 1")
	_ = os.MkdirAll(seasonDir, 0755)

	// Create a broken symlink
	brokenLink := filepath.Join(seasonDir, "My Show - S1E2 - Missing.mkv")
	_ = os.Symlink("/path/to/nonexistent/file.mkv", brokenLink)

	err := CleanBrokenSymlinksInSeason(showsDir, "My Show", 1)
	assert.NoError(t, err)

	_, err = os.Lstat(brokenLink)
	assert.True(t, os.IsNotExist(err), "Broken symlink should have been cleaned up")
}

func TestCreateMediaLink_HardlinkAndStrictErrors(t *testing.T) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")
	_ = os.MkdirAll(downloadDir, 0755)

	targetFile := filepath.Join(downloadDir, "Show.S01E01.mkv")
	err := os.WriteFile(targetFile, []byte("hardlink video payload"), 0644)
	assert.NoError(t, err)

	destFile := filepath.Join(showsDir, "My Show", "Season 1", "My Show - S1E1 - Pilot.mkv")
	err = CreateMediaLink(targetFile, destFile, LinkModeHardlink)
	assert.NoError(t, err)

	info, err := os.Lstat(destFile)
	assert.NoError(t, err)
	assert.True(t, info.Mode().IsRegular(), "Expected regular file for hardlink")
	assert.True(t, info.Mode()&os.ModeSymlink == 0, "Hardlink must not be a symlink")

	// Removing original download file must keep hardlink intact
	assert.NoError(t, os.Remove(targetFile))
	data, err := os.ReadFile(destFile)
	assert.NoError(t, err)
	assert.Equal(t, "hardlink video payload", string(data))

	// Strict error when source does not exist
	missingDest := filepath.Join(showsDir, "My Show", "Season 1", "Missing.mkv")
	err = CreateMediaLink(filepath.Join(downloadDir, "nonexistent.mkv"), missingDest, LinkModeHardlink)
	assert.Error(t, err)
	_, lstatErr := os.Lstat(missingDest)
	assert.True(t, os.IsNotExist(lstatErr))
}

func TestReconcileEpisodeLink_UpgradesSymlinkToHardlinkAndRenames(t *testing.T) {
	t.Run("without stored path", func(t *testing.T) { checkSymlinkUpgrade(t, false) })
	t.Run("registered", func(t *testing.T) { checkSymlinkUpgrade(t, true) })
}

func checkSymlinkUpgrade(t *testing.T, registered bool) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")
	_ = os.MkdirAll(downloadDir, 0755)

	content := epContentModel.EpisodeContent{Name: "Show.S01E01.mkv"}
	targetFile := filepath.Join(downloadDir, content.Name)
	assert.NoError(t, os.WriteFile(targetFile, []byte("video"), 0644))

	oldEp := episodeModel.Episode{Season: 1, Number: 1, Name: "TBA"}
	newEp := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}

	// Initially create a legacy symlink under Old Show Name and "TBA"
	oldDest, err := SymlinkPathForEpisode(showsDir, "Old Show", oldEp, content)
	assert.NoError(t, err)
	assert.NoError(t, CreateSymlink(targetFile, oldDest))

	if registered {
		content.FilePath = oldDest
	}
	// Migrate show folder and reconcile episode link with LinkModeHardlink
	assert.NoError(t, MigrateShowFolder(showsDir, "Old Show", "New Show"))
	newDest, err := ReconcileEpisodeLink(showsDir, downloadDir, "Old Show", "New Show", oldEp, newEp, content, LinkModeHardlink)
	assert.NoError(t, err)

	// Old show folder and old TBA filename should be gone
	_, err = os.Stat(filepath.Join(showsDir, "Old Show"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Lstat(filepath.Join(showsDir, "New Show", "Season 1", "Old Show - S1E1 - TBA.mkv"))
	assert.True(t, os.IsNotExist(err))

	// New file must exist and be promoted to a hardlink (regular file)
	info, err := os.Lstat(newDest)
	assert.NoError(t, err)
	assert.True(t, info.Mode().IsRegular())
	assert.True(t, info.Mode()&os.ModeSymlink == 0)
	assert.Contains(t, newDest, filepath.Join("New Show", "Season 1", "New Show - S1E1 - Pilot.mkv"))

	// DeleteSymlink must also clean up hardlinked episode files
	assert.NoError(t, DeleteSymlink(showsDir, "New Show", newEp, content))
	_, err = os.Lstat(newDest)
	assert.True(t, os.IsNotExist(err))
}

func TestReconcileEpisodeLink_HardlinkSurvivesDeletedSourceOnRename(t *testing.T) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")
	_ = os.MkdirAll(downloadDir, 0755)

	content := epContentModel.EpisodeContent{Name: "Show.S01E01.mkv"}
	targetFile := filepath.Join(downloadDir, content.Name)
	assert.NoError(t, os.WriteFile(targetFile, []byte("persistent video inode"), 0644))

	oldEp := episodeModel.Episode{Season: 1, Number: 1, Name: "TBA"}
	newEp := episodeModel.Episode{Season: 1, Number: 1, Name: "Real Episode Title"}

	oldDest, err := SymlinkPathForEpisode(showsDir, "My Show", oldEp, content)
	assert.NoError(t, err)
	assert.NoError(t, CreateMediaLink(targetFile, oldDest, LinkModeHardlink))

	// The importer records this path. After the download is gone it is the
	// only way to distinguish this link from a user file with the same name.
	content.FilePath = oldDest

	// Simulate torrent deletion from qBittorrent downloads folder before TVMaze updates the title
	assert.NoError(t, os.Remove(targetFile))

	newDest, err := ReconcileEpisodeLink(showsDir, downloadDir, "My Show", "My Show", oldEp, newEp, content, LinkModeHardlink)
	assert.NoError(t, err)

	_, err = os.Lstat(oldDest)
	assert.True(t, os.IsNotExist(err), "Old filename should be renamed")

	data, err := os.ReadFile(newDest)
	assert.NoError(t, err)
	assert.Equal(t, "persistent video inode", string(data))
}

func TestMigrateShowFolder_MergesWhenDestinationExists(t *testing.T) {
	tempDir := t.TempDir()
	showsDir := filepath.Join(tempDir, "shows")

	oldSeasonDir := filepath.Join(showsDir, "Old Title", "Season 1")
	newSeasonDir := filepath.Join(showsDir, "New Title", "Season 1")
	_ = os.MkdirAll(oldSeasonDir, 0755)
	_ = os.MkdirAll(newSeasonDir, 0755)

	ep1File := filepath.Join(oldSeasonDir, "Old Title - S1E1 - Ep1.mkv")
	ep2File := filepath.Join(newSeasonDir, "New Title - S1E2 - Ep2.mkv")
	assert.NoError(t, os.WriteFile(ep1File, []byte("ep1"), 0644))
	assert.NoError(t, os.WriteFile(ep2File, []byte("ep2"), 0644))

	err := MigrateShowFolder(showsDir, "Old Title", "New Title")
	assert.NoError(t, err)

	_, err = os.Stat(filepath.Join(showsDir, "Old Title"))
	assert.True(t, os.IsNotExist(err), "Old show folder should be removed after merge")

	assert.True(t, FileExists(filepath.Join(newSeasonDir, "Old Title - S1E1 - Ep1.mkv")))
	assert.True(t, FileExists(filepath.Join(newSeasonDir, "New Title - S1E2 - Ep2.mkv")))
}

func TestSymlinkPathForEpisode_SanitizesShowFolder(t *testing.T) {
	tempDir := t.TempDir()
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Journey's Beginning: Part 1?"}
	content := epContentModel.EpisodeContent{Name: "release.mkv"}

	destPath, err := SymlinkPathForEpisode(tempDir, "Frieren: Beyond Journey's End?", ep, content)
	assert.NoError(t, err)
	assert.Contains(t, destPath, filepath.Join("Frieren_ Beyond Journey's End_", "Season 1", "Frieren_ Beyond Journey's End_ - S1E1 - Journey's Beginning_ Part 1_.mkv"))
}

func TestMatchesEpisodeCode_NoPrefixCollisionWithMultiDigitEpisodes(t *testing.T) {
	assert.True(t, MatchesEpisodeCode("My Show - S1E1 - Pilot.mkv", 1, 1))
	assert.True(t, MatchesEpisodeCode("My Show - S01E01 - Pilot.mkv", 1, 1))
	assert.False(t, MatchesEpisodeCode("My Show - S1E10 - Episode 10.mkv", 1, 1))
	assert.False(t, MatchesEpisodeCode("My Show - S1E12 - Episode 12.mkv", 1, 1))
	assert.True(t, MatchesEpisodeCode("My Show - S1E12 - Episode 12.mkv", 1, 12))
}

func TestReconcileEpisodeLink_RenamesDiskTBAWhenDBAlreadyHasNewName(t *testing.T) {
	t.Run("without stored path", func(t *testing.T) { checkLegacyTitle(t, false) })
	t.Run("registered", func(t *testing.T) { checkLegacyTitle(t, true) })
}

func checkLegacyTitle(t *testing.T, registered bool) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")
	_ = os.MkdirAll(downloadDir, 0755)

	content := epContentModel.EpisodeContent{Name: "Show.S01E05.mkv"}
	targetFile := filepath.Join(downloadDir, content.Name)
	assert.NoError(t, os.WriteFile(targetFile, []byte("video"), 0644))

	// File on disk was created when episode name was "TBA", while S1E10 also exists in the same folder
	tbaEp := episodeModel.Episode{Season: 1, Number: 5, Name: "TBA"}
	ep10 := episodeModel.Episode{Season: 1, Number: 10, Name: "Ten"}
	tbaPath, _ := SymlinkPathForEpisode(showsDir, "My Show", tbaEp, content)
	ep10Path, _ := SymlinkPathForEpisode(showsDir, "My Show", ep10, epContentModel.EpisodeContent{Name: "Show.S01E10.mkv"})
	assert.NoError(t, CreateSymlink(targetFile, tbaPath))
	if registered {
		content.FilePath = tbaPath
	}
	assert.NoError(t, CreateSymlink(targetFile, ep10Path))

	// Both oldEp and newEp in DB already have "Real Title" from an earlier sync
	dbEp := episodeModel.Episode{Season: 1, Number: 5, Name: "Real Title"}
	newDest, err := ReconcileEpisodeLink(showsDir, downloadDir, "My Show", "My Show", dbEp, dbEp, content, LinkModeSymlink)
	assert.NoError(t, err)

	_, err = os.Lstat(tbaPath)
	assert.True(t, os.IsNotExist(err), "TBA symlink must be replaced")
	_, err = os.Lstat(newDest)
	assert.NoError(t, err, "Renamed symlink must exist")
	_, err = os.Lstat(ep10Path)
	assert.NoError(t, err, "Episode 10 must remain untouched")
}

func TestFilterMediaContents_SkipsSamplesJunkAndPicksLargestVideo(t *testing.T) {
	raw := []epContentModel.EpisodeContent{
		{Name: "Release/README.txt", Size: 1024},
		{Name: "Release/info.nfo", Size: 2048},
		{Name: "Release/cover.jpg", Size: 50000},
		{Name: "Release/archive.rar", Size: 900000000},
		{Name: "Release/Sample/Show.S01E01.sample.mkv", Size: 50000000},
		{Name: "Release/Show.S01E01.sample.mkv", Size: 40000000},
		{Name: "Release/Show.S01E01.extras.mp4", Size: 100000000},
		{Name: "Release/Show.S01E01.1080p.mkv", Size: 1500000000},
		{Name: "Release/Subs/Show.S01E01.eng.srt", Size: 65000},
		{Name: "Release/Subs/Show.S01E01.por.srt", Size: 62000},
	}

	filtered := FilterMediaContents(raw)
	assert.Len(t, filtered, 3)
	assert.Equal(t, "Release/Show.S01E01.1080p.mkv", filtered[0].Name)
	assert.Equal(t, "Release/Subs/Show.S01E01.eng.srt", filtered[1].Name)
	assert.Equal(t, "Release/Subs/Show.S01E01.por.srt", filtered[2].Name)
}

func TestFilterMediaContents_OnlyJunkReturnsEmpty(t *testing.T) {
	raw := []epContentModel.EpisodeContent{
		{Name: "Release/info.nfo", Size: 1024},
		{Name: "Release/archive.zip", Size: 500000},
	}

	filtered := FilterMediaContents(raw)
	assert.Empty(t, filtered)
}

func TestUniqueSymlinkPathForEpisode_DeduplicatesMultipleSubtitles(t *testing.T) {
	tempDir := t.TempDir()
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	used := make(map[string]bool)

	p1, err := UniqueSymlinkPathForEpisode(tempDir, "My Show", ep, epContentModel.EpisodeContent{Name: "Subs/Show.S01E01.eng.srt"}, used)
	assert.NoError(t, err)
	used[p1] = true

	p2, err := UniqueSymlinkPathForEpisode(tempDir, "My Show", ep, epContentModel.EpisodeContent{Name: "Subs/Show.S01E01.por.srt"}, used)
	assert.NoError(t, err)
	used[p2] = true

	p3, err := UniqueSymlinkPathForEpisode(tempDir, "My Show", ep, epContentModel.EpisodeContent{Name: "Subs/Show.S01E01.por.srt"}, used)
	assert.NoError(t, err)
	used[p3] = true

	assert.NotEqual(t, p1, p2)
	assert.NotEqual(t, p2, p3)
	assert.NotEqual(t, p1, p3)
	assert.Contains(t, p2, ".por.srt")
	assert.Contains(t, p3, ".2.srt")
}

func TestCreateMediaLink_LongEpisodeNameDoesNotExceedNameMax(t *testing.T) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")
	assert.NoError(t, os.MkdirAll(downloadDir, 0755))

	targetFile := filepath.Join(downloadDir, "[Erai-raws] Chii Fuyo - 09.mkv")
	assert.NoError(t, os.WriteFile(targetFile, []byte("video"), 0644))

	showName := "The Laid-Off Cheat-Granting Mage Enjoys a Second Lease on Life"
	ep := episodeModel.Episode{
		Season: 1,
		Number: 9,
		Name:   "When I say I'm half-joking, I'm half-joking, but I'm also half-serious, so I'm mostly joking, but I'm still 50% serious... Please don't kick me out...",
	}
	content := epContentModel.EpisodeContent{Name: "[Erai-raws] Chii Fuyo - 09.mkv"}

	destPath, err := SymlinkPathForEpisode(showsDir, showName, ep, content)
	assert.NoError(t, err)
	assert.LessOrEqual(t, len(filepath.Base(destPath)), maxFileNameBytes)

	// Previously failed with ENAMETOOLONG because tmpPath appended .gorgon-tmp-<nanos> to destPath (228 + 31 > 255).
	assert.NoError(t, CreateMediaLink(targetFile, destPath, LinkModeSymlink))
	_, err = os.Lstat(destPath)
	assert.NoError(t, err)
}

func TestSymlinkPathForEpisode_TruncatesOver255BytesUTF8Safe(t *testing.T) {
	tempDir := t.TempDir()
	showName := "Very Long Anime Title"
	// Multi-byte UTF-8 characters exceeding 255 bytes
	ep := episodeModel.Episode{
		Season: 1,
		Number: 12,
		Name:   strings.Repeat("あいうえお", 40),
	}
	content := epContentModel.EpisodeContent{Name: "episode.mkv"}

	destPath, err := SymlinkPathForEpisode(tempDir, showName, ep, content)
	assert.NoError(t, err)

	base := filepath.Base(destPath)
	assert.LessOrEqual(t, len(base), maxFileNameBytes)
	assert.True(t, utf8.ValidString(base))
	assert.True(t, strings.HasPrefix(base, "Very Long Anime Title - S1E12 - "))
	assert.True(t, strings.HasSuffix(base, ".mkv"))

	used := map[string]bool{destPath: true}
	subPath, err := UniqueSymlinkPathForEpisode(tempDir, showName, ep, epContentModel.EpisodeContent{Name: "Subs/ep.por.srt"}, used)
	assert.NoError(t, err)
	assert.LessOrEqual(t, len(filepath.Base(subPath)), maxFileNameBytes)
	assert.True(t, utf8.ValidString(filepath.Base(subPath)))
	assert.True(t, strings.HasSuffix(filepath.Base(subPath), ".srt"))
}

func TestFormatEpisodeFileName_PresetsAndCustomTemplates(t *testing.T) {
	show := "Frieren: Beyond Journey's End"
	title := "Aura/The Guillotine?"

	assert.Equal(t,
		"Frieren_ Beyond Journey's End - S1E9 - Aura_The Guillotine_",
		FormatEpisodeFileName("", show, 1, 9, title),
	)
	assert.Equal(t,
		"Frieren_ Beyond Journey's End - S01E09 - Aura_The Guillotine_",
		FormatEpisodeFileName("{show} - S{season:02}E{episode:02} - {title}", show, 1, 9, title),
	)
	assert.Equal(t,
		"Frieren_ Beyond Journey's End - S01E09",
		FormatEpisodeFileName("{show} - S{season:02}E{episode:02}", show, 1, 9, title),
	)
	assert.Equal(t,
		"S001E009 - Frieren_ Beyond Journey's End",
		FormatEpisodeFileName("S{season:03}E{episode:03} - {show}", show, 1, 9, title),
	)
}

func TestSymlinkPathForEpisodeWithTemplate_UTF8255ByteSafety(t *testing.T) {
	tempDir := t.TempDir()
	ep := episodeModel.Episode{
		Season: 1,
		Number: 9,
		Name:   strings.Repeat("日本語タイトル", 30),
	}
	content := epContentModel.EpisodeContent{Name: "episode.mkv"}

	destPath, err := SymlinkPathForEpisodeWithTemplate(
		tempDir,
		"Anime Show",
		ep,
		content,
		"{show} - S{season:02}E{episode:02} - {title}",
	)
	assert.NoError(t, err)

	base := filepath.Base(destPath)
	assert.LessOrEqual(t, len(base), maxFileNameBytes)
	assert.True(t, utf8.ValidString(base))
	assert.True(t, strings.HasPrefix(base, "Anime Show - S01E09 - "))
	assert.True(t, strings.HasSuffix(base, ".mkv"))
}

func TestResolveStoredLinkPath_AndReconcileAcrossTemplateChange(t *testing.T) {
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "downloads")
	showsDir := filepath.Join(tempDir, "shows")
	assert.NoError(t, os.MkdirAll(downloadDir, 0755))

	sourceFile := filepath.Join(downloadDir, "Show.S01E09.mkv")
	assert.NoError(t, os.WriteFile(sourceFile, []byte("episode bytes"), 0644))

	ep := episodeModel.Episode{Season: 1, Number: 9, Name: "Aura"}
	content := epContentModel.EpisodeContent{Name: "Show.S01E09.mkv"}

	// Create link using old default template (S1E9).
	oldPath, err := SymlinkPathForEpisode(showsDir, "Frieren", ep, content)
	assert.NoError(t, err)
	assert.NoError(t, CreateSymlink(sourceFile, oldPath))
	content.FilePath = oldPath

	// ResolveStoredLinkPath must still resolve the stored legacy path.
	resolved, err := ResolveStoredLinkPath(showsDir, "Frieren", ep, content)
	assert.NoError(t, err)
	assert.Equal(t, oldPath, resolved)

	// Reconcile with the new zero-padded template renames the link cleanly.
	newPath, err := ReconcileEpisodeLinkWithTemplate(
		showsDir,
		downloadDir,
		"Frieren",
		"Frieren",
		ep,
		ep,
		content,
		LinkModeSymlink,
		"{show} - S{season:02}E{episode:02}",
	)
	assert.NoError(t, err)
	assert.Equal(t, "Frieren - S01E09.mkv", filepath.Base(newPath))

	_, err = os.Lstat(oldPath)
	assert.True(t, os.IsNotExist(err), "old link should be replaced")
	_, err = os.Lstat(newPath)
	assert.NoError(t, err, "new template link should exist")
}

func TestReconcileEpisodeLink_LeavesUnregisteredFilesInPlace(t *testing.T) {
	shows, downloads := t.TempDir(), t.TempDir()
	season := filepath.Join(shows, "My Show", "Season 1")
	require.NoError(t, os.MkdirAll(season, 0755))
	files := []string{
		"My Show - S01E01 - Pilot 1080p.mkv",
		"My Show - S01E01 - Pilot 720p.mkv",
		"My Show - S01E01 - Pilot 1080p.en.srt",
		"My Show - S01E01 - Pilot 1080p.pt-BR.srt",
		"My Show - S1E1 - Pilot.mkv",
	}
	for _, name := range files {
		require.NoError(t, os.WriteFile(filepath.Join(season, name), []byte(name), 0644))
	}
	foreign := filepath.Join(season, "My Show - S01E01 - Other.mkv")
	require.NoError(t, os.Symlink(files[1], foreign))
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	for _, name := range []string{"release.mkv", "release.srt"} {
		content := epContentModel.EpisodeContent{Name: name}
		source := filepath.Join(downloads, name)
		require.NoError(t, os.WriteFile(source, []byte(name), 0644))
		hardlink := filepath.Join(season, "My Show - S01E01 - "+name)
		require.NoError(t, os.Link(source, hardlink))
		for range 2 {
			path, err := ReconcileEpisodeLink(shows, downloads, "My Show", "My Show", ep, ep, content, LinkModeSymlink)
			require.NoError(t, err)
			if content.FilePath != "" {
				assert.Equal(t, content.FilePath, path)
			}
			content.FilePath = path
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, name, string(data))
		}
		assert.FileExists(t, hardlink)
	}
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(season, name))
		assert.NoError(t, err)
		assert.Equal(t, name, string(data))
	}
	target, err := os.Readlink(foreign)
	require.NoError(t, err)
	assert.Equal(t, files[1], target)
}

func TestReconcileEpisodeLink_MissingSourceDoesNotAuthorizeRename(t *testing.T) {
	shows, downloads := t.TempDir(), t.TempDir()
	old := episodeModel.Episode{Season: 1, Number: 1, Name: "TBA"}
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	content := epContentModel.EpisodeContent{Name: "release.mkv"}
	path, err := SymlinkPathForEpisode(shows, "My Show", old, content)
	require.NoError(t, err)
	writeTestFile(t, path)

	_, _ = ReconcileEpisodeLink(shows, downloads, "My Show", "My Show", old, ep, content, LinkModeHardlink)

	assert.FileExists(t, path)
}

func TestReconcileEpisodeLink_StableSubtitles(t *testing.T) {
	for _, mode := range []string{LinkModeSymlink, LinkModeHardlink} {
		t.Run(mode, func(t *testing.T) {
			shows, downloads := t.TempDir(), t.TempDir()
			ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
			contents := []epContentModel.EpisodeContent{
				{Name: "Pilot.en.srt"}, {Name: "Pilot.pt-BR.srt"}, {Name: "Pilot.alt.pt-BR.srt"},
			}
			for i := range contents {
				c := &contents[i]
				source := filepath.Join(downloads, c.Name)
				require.NoError(t, os.WriteFile(source, []byte(c.Name), 0644))
				path, err := ReconcileEpisodeLink(shows, downloads, "My Show", "My Show", ep, ep, *c, mode)
				require.NoError(t, err)
				c.FilePath = path
			}
			assert.NotEqual(t, contents[0].FilePath, contents[1].FilePath)
			assert.NotEqual(t, contents[1].FilePath, contents[2].FilePath)
			for range 2 {
				for i := len(contents) - 1; i >= 0; i-- {
					c := contents[i]
					path, err := ReconcileEpisodeLink(shows, downloads, "My Show", "My Show", ep, ep, c, mode)
					require.NoError(t, err)
					assert.Equal(t, c.FilePath, path)
					data, err := os.ReadFile(c.FilePath)
					require.NoError(t, err)
					assert.Equal(t, c.Name, string(data))
				}
			}
		})
	}
}

func TestReconcileEpisodeLink_RegisteredHardlinkCannotReplaceAnotherFile(t *testing.T) {
	shows, downloads := t.TempDir(), t.TempDir()
	old := episodeModel.Episode{Season: 1, Number: 1, Name: "TBA"}
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	c := epContentModel.EpisodeContent{Name: "release.mkv"}
	from, err := SymlinkPathForEpisode(shows, "My Show", old, c)
	require.NoError(t, err)
	to, err := SymlinkPathForEpisode(shows, "My Show", ep, c)
	require.NoError(t, err)
	c.FilePath = from
	source := filepath.Join(downloads, c.Name)
	writeTestFile(t, source)
	require.NoError(t, CreateHardlink(source, from))
	require.NoError(t, os.Remove(source))
	require.NoError(t, os.WriteFile(to, []byte("someone else's video"), 0644))

	path, err := ReconcileEpisodeLink(shows, downloads, "My Show", "My Show", old, ep, c, LinkModeHardlink)
	require.NoError(t, err)
	assert.Equal(t, from, path)
	assert.FileExists(t, from)
	data, err := os.ReadFile(to)
	require.NoError(t, err)
	assert.Equal(t, "someone else's video", string(data))
}

func TestReconcileEpisodeLink_KeepsStoredVideoVariant(t *testing.T) {
	shows, downloads := t.TempDir(), t.TempDir()
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	content := epContentModel.EpisodeContent{
		Name:     "Pilot.720p.mkv",
		FilePath: filepath.Join(shows, "My Show", "Season 1", "My Show - S1E1 - Pilot 720p.mkv"),
	}
	source := filepath.Join(downloads, content.Name)
	writeTestFile(t, source)
	require.NoError(t, CreateSymlink(source, content.FilePath))

	path, err := ReconcileEpisodeLink(shows, downloads, "My Show", "My Show", ep, ep, content, LinkModeSymlink)

	require.NoError(t, err)
	assert.Equal(t, content.FilePath, path)
	assert.FileExists(t, content.FilePath)
}

func TestReconcileMovedShowAndSubtitles(t *testing.T) {
	for _, mode := range []string{LinkModeHardlink, LinkModeSymlink} {
		for _, removeSource := range []bool{true, false} {
			name := mode
			if removeSource {
				name += " without download"
			}
			t.Run(name, func(t *testing.T) {
				shows, downloads := t.TempDir(), t.TempDir()
				old := episodeModel.Episode{Season: 1, Number: 1, Name: "TBA"}
				ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
				contents := []epContentModel.EpisodeContent{{Name: "release.mkv"}, {Name: "release.en.srt"}, {Name: "release.pt-BR.srt"}}
				for i := range contents {
					c := &contents[i]
					c.FilePath = filepath.Join(shows, "Old", "Season 1", "Old - S1E1 - TBA"+strings.TrimPrefix(c.Name, "release"))
					source := filepath.Join(downloads, c.Name)
					require.NoError(t, os.WriteFile(source, []byte(c.Name), 0644))
					require.NoError(t, CreateMediaLink(source, c.FilePath, mode))
					if removeSource {
						require.NoError(t, os.Remove(source))
					}
				}
				require.NoError(t, MigrateShowFolder(shows, "Old", "New"))
				dir := filepath.Join(shows, "New", "Season 1")
				for _, c := range contents {
					got, err := ReconcileEpisodeLink(shows, downloads, "Old", "New", old, ep, c, mode)
					require.NoError(t, err)
					require.Equal(t, filepath.Join(dir, "New - S1E1 - Pilot"+strings.TrimPrefix(c.Name, "release")), got)
					info, err := os.Lstat(got)
					require.NoError(t, err)
					assert.Equal(t, mode == LinkModeHardlink, info.Mode().IsRegular())
					if removeSource && mode == LinkModeSymlink {
						require.NoError(t, os.WriteFile(filepath.Join(downloads, c.Name), []byte(c.Name), 0644))
					}
					data, err := os.ReadFile(got)
					require.NoError(t, err)
					assert.Equal(t, c.Name, string(data))
				}
				entries, err := os.ReadDir(dir)
				require.NoError(t, err)
				assert.Len(t, entries, len(contents))
			})
		}
	}
}

func TestReconcileLinkOnAnotherFilesystem(t *testing.T) {
	// procfs provides a read-only source on another filesystem on Linux.
	if _, err := os.Stat("/proc/version"); err != nil {
		t.Skip("requires procfs")
	}
	shows := t.TempDir()
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	c := epContentModel.EpisodeContent{Name: "version"}
	oldPath, err := SymlinkPathForEpisode(shows, "Old", ep, c)
	require.NoError(t, err)
	c.FilePath = oldPath
	require.NoError(t, CreateSymlink("/proc/version", oldPath))
	require.NoError(t, MigrateShowFolder(shows, "Old", "New"))
	got, err := ReconcileEpisodeLink(shows, "/proc", "Old", "New", ep, ep, c, LinkModeHardlink)
	require.NoError(t, err)
	assert.FileExists(t, got)
	_, err = os.Readlink(got)
	require.NoError(t, err)
	entries, err := os.ReadDir(filepath.Join(shows, "New", "Season 1"))
	require.NoError(t, err)
	assert.Len(t, entries, 1)
}

func TestMigrateShowFolder_PreservesConflicts(t *testing.T) {
	shows := t.TempDir()
	for _, folder := range []string{"Old", "New"} {
		for _, name := range []string{"poster.jpg", "Season 1/Pilot.mkv"} {
			path := filepath.Join(shows, folder, name)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
			require.NoError(t, os.WriteFile(path, []byte(folder), 0644))
		}
	}
	require.NoError(t, MigrateShowFolder(shows, "Old", "New"))
	for _, folder := range []string{"Old", "New"} {
		for _, name := range []string{"poster.jpg", "Season 1/Pilot.mkv"} {
			data, err := os.ReadFile(filepath.Join(shows, folder, name))
			require.NoError(t, err)
			assert.Equal(t, folder, string(data))
		}
	}
}

func TestRepairShorterTemplateKeepsSubtitleSuffix(t *testing.T) {
	shows, downloads := t.TempDir(), t.TempDir()
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	links := EpisodeLinks{ShowsFolder: shows, DownloadFolder: downloads, NamingTemplate: "{show} - S{season}E{episode}"}
	for _, ext := range []string{".mkv", ".pt-BR.srt"} {
		path := filepath.Join(shows, "Show", "Season 1", "Show - S1E1 - Pilot"+ext)
		c := epContentModel.EpisodeContent{FilePath: path, Name: "source" + ext}
		source := filepath.Join(downloads, c.Name)
		writeTestFile(t, source)
		require.NoError(t, CreateSymlink(source, path))
		got, err := links.Repair("Show", ep, c)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(filepath.Dir(path), "Show - S1E1"+ext), got)
		assert.FileExists(t, got)
	}
}

func TestRepairDoesNotLinkAFileToItself(t *testing.T) {
	shows := t.TempDir()
	ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
	downloads := filepath.Join(shows, "Show", "Season 1")
	c := epContentModel.EpisodeContent{Name: "Show - S1E1 - Pilot.mkv"}
	c.FilePath = filepath.Join(downloads, c.Name)
	writeTestFile(t, c.FilePath)
	links := EpisodeLinks{ShowsFolder: shows, DownloadFolder: downloads, LinkMode: LinkModeSymlink}
	_, _ = links.Repair("Show", ep, c)
	data, err := os.ReadFile(c.FilePath)
	require.NoError(t, err)
	assert.Equal(t, "x", string(data))
}

func TestRepairNoTitleAsSuffix(t *testing.T) {
	for _, old := range []string{"Show - S01E01 Pilot.mkv", "Show - S01E01 - TBA.mkv"} {
		t.Run(old, func(t *testing.T) {
			links := EpisodeLinks{ShowsFolder: t.TempDir(), DownloadFolder: t.TempDir(), LinkMode: LinkModeSymlink}
			if strings.Contains(old, "TBA") {
				links.NamingTemplate = "{show} - S{season:02}E{episode:02} - {title}"
			}
			ep := episodeModel.Episode{Season: 1, Number: 1, Name: "Pilot"}
			c := epContentModel.EpisodeContent{Name: "video.mkv", FilePath: filepath.Join(links.ShowsFolder, "Show", "Season 1", old)}
			src := filepath.Join(links.DownloadFolder, c.Name)
			writeTestFile(t, src)
			require.NoError(t, CreateSymlink(src, c.FilePath))
			got, err := links.Repair("Show", ep, c)
			require.NoError(t, err)
			assert.FileExists(t, got)
			assert.NotContains(t, got, "Pilot Pilot")
			assert.NotContains(t, got, "Pilot - TBA")
		})
	}
}

func TestCheckMissingLink_SharedPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Show.S01E01E02.mkv")
	links := EpisodeLinks{ShowsFolder: root, DownloadFolder: t.TempDir(), Registered: map[string]int64{path: -1}}
	c := epContentModel.EpisodeContent{ID: 1, Name: filepath.Base(path), FilePath: path}
	require.NoError(t, links.CheckMissingLink(c, false))
	require.NoError(t, links.CheckMissingLink(c, true))
	require.NoError(t, os.Symlink(filepath.Join(links.DownloadFolder, c.Name), path))
	assert.Error(t, links.CheckMissingLink(c, true))
	_, err := os.Lstat(path)
	require.NoError(t, err)
}

func TestCheckMissingLink_RejectsUnregisteredAndNonPositiveID(t *testing.T) {
	cases := []struct {
		name       string
		id         int64
		registered func(path string) map[string]int64
	}{
		{
			name: "zero ID with empty registry",
			id:   0,
		},
		{
			name: "zero ID in registry",
			id:   0,
			registered: func(path string) map[string]int64 {
				return map[string]int64{path: 0}
			},
		},
		{
			name: "negative ID matching shared sentinel",
			id:   -1,
			registered: func(path string) map[string]int64 {
				return map[string]int64{path: -1}
			},
		},
		{
			name: "positive ID not registered",
			id:   1,
			registered: func(string) map[string]int64 {
				return map[string]int64{}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, dl := t.TempDir(), t.TempDir()
			path := filepath.Join(root, "Show - S1E1 - Pilot.mkv")
			require.NoError(t, os.Symlink(filepath.Join(dl, "Pilot.mkv"), path))
			var reg map[string]int64
			if tc.registered != nil {
				reg = tc.registered(path)
			}
			links := EpisodeLinks{ShowsFolder: root, DownloadFolder: dl, Registered: reg}
			c := epContentModel.EpisodeContent{ID: tc.id, Name: "Pilot.mkv", FilePath: path}
			assert.ErrorIs(t, links.CheckMissingLink(c, false), os.ErrInvalid)
			assert.ErrorIs(t, links.CheckMissingLink(c, true), os.ErrInvalid)
			_, err := os.Lstat(path)
			require.NoError(t, err, "broken symlink must stay when registration check fails")
		})
	}
}
