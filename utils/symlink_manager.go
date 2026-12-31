package utils

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
)

const (
	LinkModeHardlink             = "hardlink"
	LinkModeSymlink              = "symlink"
	maxFileNameBytes             = 255
	DefaultEpisodeNamingTemplate = "{show} - S{season}E{episode} - {title}"
)

var mediaLinkTmpSeq atomic.Uint64

var videoExtensions = map[string]bool{
	".mkv":  true,
	".mp4":  true,
	".avi":  true,
	".m4v":  true,
	".ts":   true,
	".webm": true,
	".mov":  true,
	".wmv":  true,
}

var subtitleExtensions = map[string]bool{
	".srt": true,
	".ass": true,
	".ssa": true,
	".sub": true,
	".vtt": true,
	".idx": true,
}

func IsVideoFile(name string) bool {
	return videoExtensions[strings.ToLower(filepath.Ext(name))]
}

func IsSubtitleFile(name string) bool {
	return subtitleExtensions[strings.ToLower(filepath.Ext(name))]
}

func IsMediaFile(name string) bool {
	return IsVideoFile(name) || IsSubtitleFile(name)
}

func IsInSampleDir(name string) bool {
	normalized := strings.ReplaceAll(name, "\\", "/")
	parts := strings.Split(normalized, "/")
	for i := 0; i < len(parts)-1; i++ {
		if strings.EqualFold(strings.TrimSpace(parts[i]), "sample") {
			return true
		}
	}
	return false
}

func HasSampleToken(name string) bool {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	tokens := strings.FieldsFunc(strings.ToLower(stem), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	for _, tok := range tokens {
		if tok == "sample" {
			return true
		}
	}
	return false
}

// FilterMediaContents filters raw torrent contents to importable media files:
// keeps the largest non-sample video file (skipping sample videos and non-media junk/archives)
// along with all subtitle files.
func FilterMediaContents(contents []epContentModel.EpisodeContent) []epContentModel.EpisodeContent {
	var nonSampleVideos []epContentModel.EpisodeContent
	var sampleNameVideos []epContentModel.EpisodeContent
	var subtitles []epContentModel.EpisodeContent

	for _, c := range contents {
		if IsVideoFile(c.Name) {
			if IsInSampleDir(c.Name) {
				continue
			}
			if HasSampleToken(c.Name) {
				sampleNameVideos = append(sampleNameVideos, c)
			} else {
				nonSampleVideos = append(nonSampleVideos, c)
			}
		} else if IsSubtitleFile(c.Name) {
			if IsInSampleDir(c.Name) {
				continue
			}
			subtitles = append(subtitles, c)
		}
	}

	videos := nonSampleVideos
	if len(videos) == 0 {
		videos = sampleNameVideos
	}

	result := make([]epContentModel.EpisodeContent, 0, 1+len(subtitles))
	if len(videos) > 0 {
		best := videos[0]
		for _, v := range videos[1:] {
			if v.Size > best.Size {
				best = v
			}
		}
		result = append(result, best)
	}
	result = append(result, subtitles...)
	return result
}

// FilterAllMediaContents returns all importable non-sample video files and subtitle files
// from a multi-file (batch/season pack) torrent, excluding sample directories and sample tokens.
func FilterAllMediaContents(contents []epContentModel.EpisodeContent) (videos []epContentModel.EpisodeContent, subtitles []epContentModel.EpisodeContent) {
	for _, c := range contents {
		if IsInSampleDir(c.Name) {
			continue
		}
		if IsVideoFile(c.Name) {
			if HasSampleToken(c.Name) {
				continue
			}
			videos = append(videos, c)
		} else if IsSubtitleFile(c.Name) {
			subtitles = append(subtitles, c)
		}
	}
	return videos, subtitles
}

func extractSubtitleTag(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem == "" {
		return ""
	}
	parts := strings.Split(stem, ".")
	last := strings.TrimSpace(parts[len(parts)-1])
	if last != "" && len(last) <= 16 {
		return NormalizeFileName(last)
	}
	return ""
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		if i+size > maxBytes {
			break
		}
		i += size
		n = i
	}
	truncated := strings.TrimRight(s[:n], " .-")
	if truncated == "" {
		truncated = strings.TrimSpace(s[:n])
	}
	return truncated
}

func fitFileName(stem, suffix string, maxBytes int) string {
	if len(stem)+len(suffix) <= maxBytes {
		return stem + suffix
	}
	avail := maxBytes - len(suffix)
	if avail <= 0 {
		return truncateUTF8Bytes(suffix, maxBytes)
	}
	return truncateUTF8Bytes(stem, avail) + suffix
}

// FormatEpisodeFileName renders an episode naming template using placeholders:
// {show}, {season}, {season:02}, {season:03}, {episode}, {episode:02}, {episode:03}, {title}.
// Falls back to DefaultEpisodeNamingTemplate when template is empty.
func FormatEpisodeFileName(template, showName string, season, episode int, title string) string {
	tmpl := strings.TrimSpace(template)
	if tmpl == "" {
		tmpl = DefaultEpisodeNamingTemplate
	}

	replacer := strings.NewReplacer(
		"{show}", showName,
		"{season:02}", fmt.Sprintf("%02d", season),
		"{season:03}", fmt.Sprintf("%03d", season),
		"{season}", fmt.Sprintf("%d", season),
		"{episode:02}", fmt.Sprintf("%02d", episode),
		"{episode:03}", fmt.Sprintf("%03d", episode),
		"{episode}", fmt.Sprintf("%d", episode),
		"{title}", title,
	)

	rendered := strings.TrimSpace(replacer.Replace(tmpl))
	if rendered == "" {
		rendered = fmt.Sprintf("%s - S%dE%d - %s", showName, season, episode, title)
	}
	return NormalizeFileName(rendered)
}

// UniqueSymlinkPathForEpisode computes the destination link path for an episode file
// using the default naming template, preserving a distinguishing suffix (e.g. subtitle
// language tag or numeric index) if the default path is already present in usedPaths.
func UniqueSymlinkPathForEpisode(showsFolder, showName string, episode episodeModel.Episode, episodeContent epContentModel.EpisodeContent, usedPaths map[string]bool) (string, error) {
	return UniqueSymlinkPathForEpisodeWithTemplate(showsFolder, showName, episode, episodeContent, usedPaths, DefaultEpisodeNamingTemplate)
}

// UniqueSymlinkPathForEpisodeWithTemplate computes the destination link path for an episode file
// using namingTemplate, preserving a distinguishing suffix if already present in usedPaths.
func UniqueSymlinkPathForEpisodeWithTemplate(showsFolder, showName string, episode episodeModel.Episode, episodeContent epContentModel.EpisodeContent, usedPaths map[string]bool, namingTemplate string) (string, error) {
	destPath, err := SymlinkPathForEpisodeWithTemplate(showsFolder, showName, episode, episodeContent, namingTemplate)
	if err != nil {
		return "", err
	}
	if len(usedPaths) == 0 || !usedPaths[destPath] {
		return destPath, nil
	}

	dir := filepath.Dir(destPath)
	base := filepath.Base(destPath)
	ext := filepath.Ext(base)
	baseNoExt := strings.TrimSuffix(base, ext)

	if IsSubtitleFile(episodeContent.Name) {
		if tag := extractSubtitleTag(episodeContent.Name); tag != "" {
			candidate := filepath.Join(dir, fitFileName(baseNoExt, "."+tag+ext, maxFileNameBytes))
			if !usedPaths[candidate] {
				return candidate, nil
			}
		}
	}

	for i := 2; ; i++ {
		candidate := filepath.Join(dir, fitFileName(baseNoExt, fmt.Sprintf(".%d%s", i, ext), maxFileNameBytes))
		if !usedPaths[candidate] {
			return candidate, nil
		}
	}
}

// ShowFolderPath returns the absolute normalized path for a show's directory inside showsFolder.
func ShowFolderPath(showsFolder, showName string) (string, error) {
	normalizedShow := truncateUTF8Bytes(NormalizeFileName(showName), maxFileNameBytes)
	return filepath.Abs(filepath.Join(showsFolder, normalizedShow))
}

func SymlinkPathForEpisode(showsFolder, showName string, episode episodeModel.Episode, episodeContent epContentModel.EpisodeContent) (string, error) {
	return SymlinkPathForEpisodeWithTemplate(showsFolder, showName, episode, episodeContent, DefaultEpisodeNamingTemplate)
}

func SymlinkPathForEpisodeWithTemplate(showsFolder, showName string, episode episodeModel.Episode, episodeContent epContentModel.EpisodeContent, namingTemplate string) (string, error) {
	seasonFolder := fmt.Sprintf("Season %d", episode.Season)
	normalizedShow := truncateUTF8Bytes(NormalizeFileName(showName), maxFileNameBytes)
	destFolder := filepath.Join(showsFolder, normalizedShow, seasonFolder)

	fileExtension := NormalizeFileName(filepath.Ext(episodeContent.Name))
	episodeStem := FormatEpisodeFileName(namingTemplate, showName, episode.Season, episode.Number, episode.Name)
	normalizedNewName := fitFileName(episodeStem, fileExtension, maxFileNameBytes)
	destPath, err := filepath.Abs(filepath.Join(destFolder, normalizedNewName))
	if err != nil {
		return "", err
	}
	return destPath, nil
}

// ResolveStoredLinkPath returns content.FilePath if it points inside showsFolder,
// otherwise falls back to SymlinkPathForEpisode.
func ResolveStoredLinkPath(showsFolder, showName string, episode episodeModel.Episode, content epContentModel.EpisodeContent) (string, error) {
	if content.FilePath != "" && showsFolder != "" {
		absShows, err1 := filepath.Abs(showsFolder)
		absFile, err2 := filepath.Abs(content.FilePath)
		if err1 == nil && err2 == nil {
			rel, relErr := filepath.Rel(absShows, absFile)
			if relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") {
				return absFile, nil
			}
		}
	}
	return SymlinkPathForEpisode(showsFolder, showName, episode, content)
}

func removeMediaEntryIfValid(path string) {
	if path == "" {
		return
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || info.Mode().IsRegular() {
			_ = os.Remove(path)
		}
	}
}

func DeleteSymlink(showsFolder, showName string, episode episodeModel.Episode, episodeContent epContentModel.EpisodeContent) error {
	if episodeContent.FilePath != "" {
		if storedPath, err := ResolveStoredLinkPath(showsFolder, showName, episode, episodeContent); err == nil {
			removeMediaEntryIfValid(storedPath)
			removeEmptyFoldersOfShow(showsFolder, showName, filepath.Dir(storedPath))
		}
	}

	if episodeContent.Name != "" {
		if linkPath, err := SymlinkPathForEpisode(showsFolder, showName, episode, episodeContent); err == nil {
			removeMediaEntryIfValid(linkPath)
		}
		// Check legacy un-normalized show folder path as well
		legacyLinkPath, err := filepath.Abs(filepath.Join(
			showsFolder,
			showName,
			fmt.Sprintf("Season %d", episode.Season),
			NormalizeFileName(fmt.Sprintf("%s - S%dE%d - %s%s", showName, episode.Season, episode.Number, episode.Name, filepath.Ext(episodeContent.Name))),
		))
		if err == nil {
			removeMediaEntryIfValid(legacyLinkPath)
		}
	}

	seasonDirs := []string{
		filepath.Join(showsFolder, NormalizeFileName(showName), fmt.Sprintf("Season %d", episode.Season)),
	}
	if NormalizeFileName(showName) != showName {
		seasonDirs = append(seasonDirs, filepath.Join(showsFolder, showName, fmt.Sprintf("Season %d", episode.Season)))
	}

	for _, seasonFolder := range seasonDirs {
		entries, err := os.ReadDir(seasonFolder)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			entryPath := filepath.Join(seasonFolder, entry.Name())
			info, err := os.Lstat(entryPath)
			if err != nil || (info.Mode()&os.ModeSymlink == 0 && !info.Mode().IsRegular()) {
				continue
			}

			shouldRemove := MatchesEpisodeCode(entry.Name(), episode.Season, episode.Number)

			if !shouldRemove && episodeContent.Name != "" && info.Mode()&os.ModeSymlink != 0 {
				target, err := os.Readlink(entryPath)
				if err == nil {
					baseTarget := filepath.Base(target)
					baseContent := filepath.Base(episodeContent.Name)
					if baseTarget == baseContent || strings.Contains(target, episodeContent.Name) {
						shouldRemove = true
					}
				}
			}

			if shouldRemove {
				_ = os.Remove(entryPath)
			}
		}
	}

	_ = CleanBrokenSymlinksInSeason(showsFolder, showName, episode.Season)
	return nil
}

func CleanBrokenSymlinksInSeason(showsFolder, showName string, season int) error {
	seasonDirs := []string{
		filepath.Join(showsFolder, NormalizeFileName(showName), fmt.Sprintf("Season %d", season)),
	}
	if NormalizeFileName(showName) != showName {
		seasonDirs = append(seasonDirs, filepath.Join(showsFolder, showName, fmt.Sprintf("Season %d", season)))
	}

	for _, seasonFolder := range seasonDirs {
		entries, err := os.ReadDir(seasonFolder)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}

		for _, entry := range entries {
			entryPath := filepath.Join(seasonFolder, entry.Name())
			broken, err := IsSymlinkBroken(entryPath)
			if err == nil && broken {
				_ = os.Remove(entryPath)
			}
		}
		if _, ok := showFolderInside(showsFolder, showName); ok {
			removeEmptyFolders(showsFolder, seasonFolder)
		}
	}

	return nil
}

var seasonFolderPattern = regexp.MustCompile(`^Season \d+$`)

// libraryFolders keeps the cleanup of empty folders away from a folder that was just created
// and is about to receive a file. Creating takes the read side and the cleanup the write side.
var libraryFolders sync.RWMutex

// removeEmptyFolders removes dir and then its show folder while they are empty. A folder with
// anything inside stays, and so does everything reached through a symlink or outside showsFolder.
func removeEmptyFolders(showsFolder, dir string) {
	if showsFolder == "" {
		return
	}
	absShows, err := filepath.Abs(showsFolder)
	if err != nil {
		return
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	rel, err := filepath.Rel(absShows, absDir)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return
	}
	// The library only has show folders with season folders inside.
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) > 2 {
		return
	}

	root, err := os.OpenRoot(absShows)
	if err != nil {
		return
	}
	defer root.Close()

	libraryFolders.Lock()
	defer libraryFolders.Unlock()

	existing := 0
	for existing < len(parts) {
		info, err := root.Lstat(filepath.Join(parts[:existing+1]...))
		if os.IsNotExist(err) {
			break
		}
		if err != nil || !info.IsDir() {
			return
		}
		existing++
	}
	for ; existing > 0; existing-- {
		// Remove fails on a folder that has something inside, so nothing is lost.
		if root.Remove(filepath.Join(parts[:existing]...)) != nil {
			return
		}
	}
}

// showFolderInside returns the folder of a show, or false when the name does not lead to a
// real folder directly inside showsFolder.
func showFolderInside(showsFolder, showName string) (string, bool) {
	if showsFolder == "" || showName == "" {
		return "", false
	}
	absShows, err := filepath.Abs(showsFolder)
	if err != nil {
		return "", false
	}
	folder, err := ShowFolderPath(showsFolder, showName)
	if err != nil || folder == absShows || filepath.Dir(folder) != absShows {
		return "", false
	}
	info, err := os.Lstat(folder)
	return folder, err == nil && info.IsDir()
}

// removeEmptyFoldersOfShow is removeEmptyFolders for a stored path, which may point to a
// folder that does not belong to the show.
func removeEmptyFoldersOfShow(showsFolder, showName, dir string) {
	showFolder, ok := showFolderInside(showsFolder, showName)
	if !ok {
		return
	}
	if rel, err := filepath.Rel(showFolder, dir); err == nil && filepath.IsLocal(rel) {
		removeEmptyFolders(showsFolder, dir)
	}
}

// RemoveEmptyShowFolders removes the empty season folders of a show, and the show folder
// when nothing else is left in it.
func RemoveEmptyShowFolders(showsFolder, showName string) {
	showFolder, ok := showFolderInside(showsFolder, showName)
	if !ok {
		return
	}
	entries, err := os.ReadDir(showFolder)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() && seasonFolderPattern.MatchString(entry.Name()) {
			removeEmptyFolders(showsFolder, filepath.Join(showFolder, entry.Name()))
		}
	}
	removeEmptyFolders(showsFolder, showFolder)
}

// MatchesEpisodeCode checks whether filename contains an exact SxxExx / SxEx token
// for season and number, preventing S1E1 from matching S1E10-S1E19.
func MatchesEpisodeCode(filename string, season, number int) bool {
	upper := strings.ToUpper(filename)
	patterns := []string{
		fmt.Sprintf("S%02dE%02d", season, number),
		fmt.Sprintf("S%dE%d", season, number),
		fmt.Sprintf("S%02dE%d", season, number),
		fmt.Sprintf("S%dE%02d", season, number),
	}

	for _, pat := range patterns {
		searchFrom := 0
		for {
			idx := strings.Index(upper[searchFrom:], pat)
			if idx == -1 {
				break
			}
			absIdx := searchFrom + idx
			endIdx := absIdx + len(pat)

			// Preceding char must not be alphanumeric
			prevOk := absIdx == 0 || !isAlphaNumByte(upper[absIdx-1])
			// Following char must not be a digit (prevents S1E1 matching S1E12)
			nextOk := endIdx == len(upper) || !isDigitByte(upper[endIdx])

			if prevOk && nextOk {
				return true
			}
			searchFrom = absIdx + 1
		}
	}
	return false
}

func isDigitByte(b byte) bool {
	return b >= '0' && b <= '9'
}

func isAlphaNumByte(b byte) bool {
	return isDigitByte(b) || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// CreateMediaLink creates a hardlink or relative symlink from downloadPath to destPath.
// It stages the link at a temporary file first and atomically renames it over destPath,
// ensuring any existing file at destPath is never deleted if link creation fails (e.g. EXDEV).
func CreateMediaLink(downloadPath, destPath, linkMode string) error {
	if _, err := os.Stat(downloadPath); err != nil {
		return err
	}

	libraryFolders.RLock()
	defer libraryFolders.RUnlock()

	destDir := filepath.Dir(destPath)
	if err := CheckCreateAllFolders(destDir); err != nil {
		return err
	}

	tmpPath := filepath.Join(destDir, fmt.Sprintf(".gorgon-tmp-%d-%d", time.Now().UnixNano(), mediaLinkTmpSeq.Add(1)))
	_ = os.Remove(tmpPath)

	var createErr error
	switch linkMode {
	case LinkModeHardlink:
		createErr = os.Link(downloadPath, tmpPath)
	case "", LinkModeSymlink:
		relativePath, err := filepath.Rel(destDir, downloadPath)
		if err != nil {
			return err
		}
		createErr = os.Symlink(relativePath, tmpPath)
	default:
		return fmt.Errorf("unsupported link mode: %s", linkMode)
	}

	if createErr != nil {
		_ = os.Remove(tmpPath)
		return createErr
	}

	if err := os.Rename(tmpPath, destPath); err != nil {
		// On Windows, os.Rename may require removing existing target first
		_ = os.Remove(destPath)
		if err2 := os.Rename(tmpPath, destPath); err2 != nil {
			_ = os.Remove(tmpPath)
			return err2
		}
	}

	return nil
}

// moveIntoFolder moves a library file, creating the folder it goes to.
func moveIntoFolder(from, to string) error {
	libraryFolders.RLock()
	defer libraryFolders.RUnlock()
	if err := CheckCreateAllFolders(filepath.Dir(to)); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func CreateHardlink(downloadPath, destPath string) error {
	return CreateMediaLink(downloadPath, destPath, LinkModeHardlink)
}

func CreateSymlink(downloadPath, destPath string) error {
	return CreateMediaLink(downloadPath, destPath, LinkModeSymlink)
}

func IsSymlinkBroken(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return false, nil
	}
	_, err = os.Stat(path)
	return os.IsNotExist(err), nil
}

// MigrateShowFolder renames or merges the existing show folder to the new normalized show name.
func MigrateShowFolder(showsFolder, oldShowName, newShowName string) error {
	if showsFolder == "" || oldShowName == "" || newShowName == "" {
		return nil
	}

	libraryFolders.RLock()
	defer libraryFolders.RUnlock()

	newDir, err := ShowFolderPath(showsFolder, newShowName)
	if err != nil {
		return err
	}

	candidates := []string{
		filepath.Join(showsFolder, NormalizeFileName(oldShowName)),
		filepath.Join(showsFolder, oldShowName),
		filepath.Join(showsFolder, newShowName),
	}

	var oldDir string
	for _, c := range candidates {
		absC, err := filepath.Abs(c)
		if err != nil || absC == newDir {
			continue
		}
		if info, err := os.Stat(absC); err == nil && info.IsDir() {
			oldDir = absC
			break
		}
	}

	if oldDir == "" || oldDir == newDir {
		return nil
	}

	// If destination directory does not exist yet, atomic rename moves the entire tree.
	if _, err := os.Stat(newDir); os.IsNotExist(err) {
		if err := CheckCreateAllFolders(filepath.Dir(newDir)); err != nil {
			return err
		}
		return os.Rename(oldDir, newDir)
	}

	// Destination already exists: merge season subdirectories and files from oldDir into newDir.
	entries, err := os.ReadDir(oldDir)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		oldSub := filepath.Join(oldDir, entry.Name())
		newSub := filepath.Join(newDir, entry.Name())

		if !entry.IsDir() {
			_ = os.Rename(oldSub, newSub)
			continue
		}

		if err := CheckCreateAllFolders(newSub); err != nil {
			return err
		}
		subEntries, err := os.ReadDir(oldSub)
		if err != nil {
			continue
		}
		for _, subEntry := range subEntries {
			_ = os.Rename(filepath.Join(oldSub, subEntry.Name()), filepath.Join(newSub, subEntry.Name()))
		}
		_ = os.Remove(oldSub)
	}

	_ = os.Remove(oldDir)
	return nil
}

// ReconcileEpisodeLink ensures an episode file is placed at the updated show/season/episode path
// using the default naming template and upgrades legacy symlinks to hardlinks when linkMode is "hardlink".
func ReconcileEpisodeLink(
	showsFolder string,
	downloadFolder string,
	oldShowName string,
	newShowName string,
	oldEp episodeModel.Episode,
	newEp episodeModel.Episode,
	content epContentModel.EpisodeContent,
	linkMode string,
) (string, error) {
	return ReconcileEpisodeLinkWithTemplate(
		showsFolder,
		downloadFolder,
		oldShowName,
		newShowName,
		oldEp,
		newEp,
		content,
		linkMode,
		DefaultEpisodeNamingTemplate,
	)
}

// ReconcileEpisodeLinkWithTemplate ensures an episode file is placed at the updated show/season/episode path
// formatted with namingTemplate and upgrades legacy symlinks to hardlinks when linkMode is "hardlink".
func ReconcileEpisodeLinkWithTemplate(
	showsFolder string,
	downloadFolder string,
	oldShowName string,
	newShowName string,
	oldEp episodeModel.Episode,
	newEp episodeModel.Episode,
	content epContentModel.EpisodeContent,
	linkMode string,
	namingTemplate string,
) (string, error) {
	if linkMode == "" {
		linkMode = LinkModeSymlink
	}

	newDestPath, err := SymlinkPathForEpisodeWithTemplate(showsFolder, newShowName, newEp, content, namingTemplate)
	if err != nil {
		return "", err
	}

	var candidatePaths []string
	if p, err := ResolveStoredLinkPath(showsFolder, oldShowName, oldEp, content); err == nil {
		candidatePaths = append(candidatePaths, p)
	}
	if p, err := SymlinkPathForEpisodeWithTemplate(showsFolder, newShowName, oldEp, content, namingTemplate); err == nil {
		candidatePaths = append(candidatePaths, p)
	}
	if p, err := SymlinkPathForEpisodeWithTemplate(showsFolder, oldShowName, oldEp, content, namingTemplate); err == nil {
		candidatePaths = append(candidatePaths, p)
	}
	if p, err := SymlinkPathForEpisode(showsFolder, newShowName, oldEp, content); err == nil {
		candidatePaths = append(candidatePaths, p)
	}
	if p, err := SymlinkPathForEpisode(showsFolder, oldShowName, oldEp, content); err == nil {
		candidatePaths = append(candidatePaths, p)
	}
	candidatePaths = append(candidatePaths, newDestPath)

	var currentPath string
	var currentInfo os.FileInfo
	for _, p := range candidatePaths {
		if info, err := os.Lstat(p); err == nil {
			currentPath = p
			currentInfo = info
			break
		}
	}

	// Search candidate season folders for existing entries matching the exact SxxExx token
	seasonDirs := []string{
		filepath.Join(showsFolder, NormalizeFileName(newShowName), fmt.Sprintf("Season %d", newEp.Season)),
	}
	if NormalizeFileName(newShowName) != newShowName {
		seasonDirs = append(seasonDirs, filepath.Join(showsFolder, newShowName, fmt.Sprintf("Season %d", newEp.Season)))
	}
	if oldShowName != "" && oldShowName != newShowName {
		seasonDirs = append(seasonDirs,
			filepath.Join(showsFolder, NormalizeFileName(oldShowName), fmt.Sprintf("Season %d", oldEp.Season)),
			filepath.Join(showsFolder, oldShowName, fmt.Sprintf("Season %d", oldEp.Season)),
		)
	}

	ext := filepath.Ext(content.Name)
	var extraEpisodeEntries []string

	for _, seasonFolder := range seasonDirs {
		entries, err := os.ReadDir(seasonFolder)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if ext != "" && !strings.EqualFold(filepath.Ext(entry.Name()), ext) {
				continue
			}
			if !MatchesEpisodeCode(entry.Name(), newEp.Season, newEp.Number) {
				continue
			}
			p, err := filepath.Abs(filepath.Join(seasonFolder, entry.Name()))
			if err != nil {
				continue
			}
			info, err := os.Lstat(p)
			if err != nil {
				continue
			}
			if currentPath == "" {
				currentPath = p
				currentInfo = info
			} else if p != newDestPath {
				extraEpisodeEntries = append(extraEpisodeEntries, p)
			}
		}
	}

	cleanupStaleEntries := func() {
		for _, stale := range extraEpisodeEntries {
			if stale != newDestPath {
				_ = os.Remove(stale)
			}
		}
	}

	var sourcePath string
	if downloadFolder != "" && content.Name != "" {
		if absSource, err := filepath.Abs(filepath.Join(downloadFolder, content.Name)); err == nil {
			sourcePath = absSource
		}
	}

	if currentPath != "" && currentInfo != nil {
		isSymlink := currentInfo.Mode()&os.ModeSymlink != 0
		isRegular := currentInfo.Mode().IsRegular()

		// Upgrade legacy symlink to hardlink when configured for hardlink and source exists
		if isSymlink && linkMode == LinkModeHardlink {
			realSource := sourcePath
			if realSource == "" || !FileExists(realSource) {
				if resolved, err := filepath.EvalSymlinks(currentPath); err == nil {
					realSource = resolved
				}
			}
			if realSource != "" && FileExists(realSource) {
				if err := CreateMediaLink(realSource, newDestPath, LinkModeHardlink); err == nil {
					if currentPath != newDestPath {
						_ = os.Remove(currentPath)
					}
					cleanupStaleEntries()
					return newDestPath, nil
				}
				// If hardlink failed (e.g. EXDEV across Docker mounts), fall through so the existing symlink is preserved and renamed
			}
		}

		// Convert hardlink to symlink (or refresh broken/moved symlink) if source exists
		if linkMode == LinkModeSymlink && sourcePath != "" && FileExists(sourcePath) {
			broken, _ := IsSymlinkBroken(currentPath)
			if isRegular || broken || currentPath != newDestPath {
				if err := CreateMediaLink(sourcePath, newDestPath, LinkModeSymlink); err == nil {
					if currentPath != newDestPath {
						_ = os.Remove(currentPath)
					}
					cleanupStaleEntries()
					return newDestPath, nil
				}
			}
		}

		// Rename existing hardlink or symlink in-place if path changed
		if currentPath != newDestPath {
			if err := moveIntoFolder(currentPath, newDestPath); err != nil {
				return "", err
			}
		}
		cleanupStaleEntries()
		return newDestPath, nil
	}

	// If no link existed in showsFolder yet, create it from sourcePath if available
	if sourcePath != "" && FileExists(sourcePath) {
		if err := CreateMediaLink(sourcePath, newDestPath, linkMode); err != nil {
			return "", err
		}
		cleanupStaleEntries()
		return newDestPath, nil
	}

	return newDestPath, os.ErrNotExist
}
