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
