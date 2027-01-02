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

// moveIntoFolder moves an entry only after creating a second name for the
// same file. Link fails if the destination already exists.
func moveIntoFolder(from, to string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(to), 0755); err != nil {
		return "", err
	}
	if err := os.Link(from, to); err != nil {
		if os.IsExist(err) {
			return from, nil
		}
		return "", err
	}
	first, err := os.Lstat(from)
	if err != nil {
		return "", err
	}
	second, err := os.Lstat(to)
	if err != nil || !os.SameFile(first, second) {
		return "", fmt.Errorf("file changed during move")
	}
	if err := os.Remove(from); err != nil {
		return "", err
	}
	return to, nil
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

	libraryFolders.Lock()
	defer libraryFolders.Unlock()

	root, err := filepath.Abs(showsFolder)
	if err != nil {
		return err
	}
	newDir, err := ShowFolderPath(root, newShowName)
	if err != nil || filepath.Dir(newDir) != root {
		return os.ErrInvalid
	}
	oldDir, err := ShowFolderPath(root, oldShowName)
	if err != nil {
		return err
	}
	for _, from := range []string{oldDir, filepath.Join(root, oldShowName), filepath.Join(root, newShowName)} {
		if from == newDir || filepath.Dir(from) != root {
			continue
		}
		info, err := os.Lstat(from)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			continue
		}
		if err := mergeShowFolder(from, newDir); err != nil {
			return err
		}
	}
	return nil
}

// Both names may already exist after an upgrade. Leave conflicting entries
// in their original folders and never follow a link into another library.
func mergeShowFolder(from, to string) error {
	info, err := os.Lstat(to)
	if os.IsNotExist(err) {
		return os.Rename(from, to)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		src, dst := filepath.Join(from, e.Name()), filepath.Join(to, e.Name())
		if e.IsDir() {
			if err := mergeShowFolder(src, dst); err != nil {
				return err
			}
		} else if _, err := moveIntoFolder(src, dst); err != nil {
			return err
		}
	}
	_ = os.Remove(from) // Only succeeds when empty.
	return nil
}

// ReconcileEpisodeLink reconciles an episode using the default naming template.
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

// ReconcileEpisodeLinkWithTemplate preserves existing variants and creates
// missing links under an unused name in the requested link mode.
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
	lib := EpisodeLinks{ShowsFolder: showsFolder, DownloadFolder: downloadFolder, LinkMode: linkMode, NamingTemplate: namingTemplate}
	return lib.reconcile(oldShowName, newShowName, oldEp, newEp, content, metadataUpdate)
}

// EpisodeLinks holds the settings and path reservations for a library pass.
type EpisodeLinks struct {
	ShowsFolder, DownloadFolder string
	LinkMode, NamingTemplate    string
	Registered                  map[string]int64
}

type reconcileMode int

const (
	metadataUpdate reconcileMode = iota
	periodicRepair
)

// Repair applies the current settings only to links proven to point to their
// download. A metadata update can also move a registered hardlink after the
// download is gone, since it knows the previous show and episode titles.
func (lib EpisodeLinks) Repair(show string, ep episodeModel.Episode, c epContentModel.EpisodeContent) (string, error) {
	path, err := lib.reconcile(show, show, ep, ep, c, periodicRepair)
	if err == nil && path != "" && show != NormalizeFileName(show) && filepath.Base(show) == show {
		removeEmptyFolders(lib.ShowsFolder, filepath.Join(lib.ShowsFolder, show, fmt.Sprintf("Season %d", ep.Season)))
	}
	return path, err
}

// Old releases used the raw show name and stored the torrent save folder.
// Only a direct child of the library can be a legacy show folder.
func LegacyEpisodePath(shows, show string, ep episodeModel.Episode, c epContentModel.EpisodeContent) string {
	if show == NormalizeFileName(show) || filepath.Base(show) != show || !filepath.IsLocal(show) {
		return ""
	}
	dest, err := SymlinkPathForEpisode(shows, show, ep, c)
	if err != nil {
		return ""
	}
	path, err := filepath.Abs(filepath.Join(shows, show, fmt.Sprintf("Season %d", ep.Season), filepath.Base(dest)))
	if err != nil {
		return ""
	}
	return path
}

func (lib EpisodeLinks) reserved(path string, c epContentModel.EpisodeContent) bool {
	id, ok := lib.Registered[path]
	return ok && id != c.ID
}

// MovedExpectedPath returns the expected library path when a missing download
// leaves a saved path from an earlier library root that unambiguously matches it.
func (lib EpisodeLinks) MovedExpectedPath(show string, ep episodeModel.Episode, c epContentModel.EpisodeContent) (string, bool) {
	if lib.ShowsFolder == "" || lib.DownloadFolder == "" || !filepath.IsLocal(c.Name) || !filepath.IsLocal(NormalizeFileName(show)) {
		return "", false
	}
	source, err := filepath.Abs(filepath.Join(lib.DownloadFolder, c.Name))
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		return "", false
	}
	dest, err := SymlinkPathForEpisodeWithTemplate(lib.ShowsFolder, show, ep, c, lib.NamingTemplate)
	if err != nil || !lib.movedExpectedPath(c, dest) {
		return "", false
	}
	return dest, true
}

func (lib EpisodeLinks) movedExpectedPath(c epContentModel.EpisodeContent, dest string) bool {
	if c.FilePath == "" || !filepath.IsAbs(c.FilePath) ||
		strings.HasSuffix(c.FilePath, string(filepath.Separator)) || strings.HasSuffix(c.FilePath, "/") {
		return false
	}
	saved := filepath.Clean(c.FilePath)
	showDir := filepath.Base(filepath.Dir(filepath.Dir(saved)))
	if filepath.Base(saved) != filepath.Base(dest) ||
		filepath.Base(filepath.Dir(saved)) != filepath.Base(filepath.Dir(dest)) ||
		showDir != filepath.Base(filepath.Dir(filepath.Dir(dest))) {
		return false
	}
	absSaved, err := filepath.Abs(saved)
	if err != nil {
		return false
	}
	absShows, err := filepath.Abs(lib.ShowsFolder)
	if err != nil {
		return false
	}
	if rel, err := filepath.Rel(absShows, absSaved); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return false
	}
	absDownloads, err := filepath.Abs(lib.DownloadFolder)
	if err != nil {
		return false
	}
	if rel, err := filepath.Rel(absDownloads, absSaved); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return false
	}
	if info, err := os.Lstat(absSaved); err == nil && info.IsDir() {
		return false
	}
	if lib.reserved(absSaved, c) || lib.reserved(dest, c) {
		return false
	}
	for regPath, regID := range lib.Registered {
		regClean := filepath.Clean(regPath)
		if regClean == saved && regID == c.ID && c.ID > 0 {
			continue
		}
		if filepath.Base(regClean) == filepath.Base(dest) &&
			filepath.Base(filepath.Dir(regClean)) == filepath.Base(filepath.Dir(dest)) &&
			filepath.Base(filepath.Dir(filepath.Dir(regClean))) == showDir {
			return false
		}
	}
	return true
}

// FindSourceEntry recognizes a previous title by file identity. An episode
// number alone does not distinguish different releases or subtitle tracks.
func (lib EpisodeLinks) FindSourceEntry(dir string, ep episodeModel.Episode, c epContentModel.EpisodeContent, src os.FileInfo) (string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() || !MatchesEpisodeCode(entry.Name(), ep.Season, ep.Number) ||
			!strings.EqualFold(filepath.Ext(entry.Name()), filepath.Ext(c.Name)) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if lib.reserved(path, c) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err == nil && os.SameFile(info, src) {
			return path, nil
		}
	}
	return "", nil
}

// A stored path is authoritative only inside the library. When a show folder
// has moved, its files still have their previous basenames.
func (lib EpisodeLinks) storedPath(oldShow, newShow string, c epContentModel.EpisodeContent) (string, error) {
	if c.FilePath == "" {
		return "", nil
	}
	root, err := filepath.Abs(lib.ShowsFolder)
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(c.FilePath)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return "", nil
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return path, err
	}
	oldDir, err := ShowFolderPath(root, oldShow)
	if err != nil {
		return "", err
	}
	newDir, err := ShowFolderPath(root, newShow)
	if err != nil {
		return "", err
	}
	for _, dir := range []string{oldDir, filepath.Join(root, oldShow)} {
		if dir == newDir || filepath.Dir(dir) != root {
			continue
		}
		if suffix, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(suffix) {
			return filepath.Join(newDir, suffix), nil
		}
	}
	return path, nil
}

// Keep language tags and other distinguishing suffixes when the title or
// naming template changes. An unrelated name is left alone by periodic checks.
func (lib EpisodeLinks) renamedPath(stored, dest, oldShow string, oldEp episodeModel.Episode, c epContentModel.EpisodeContent, mode reconcileMode) (string, error) {
	name := strings.TrimSuffix(filepath.Base(stored), filepath.Ext(stored))
	// Prefer the longest matching stem. A short template can also be a
	// prefix of the old title and must not turn that title into a suffix.
	var matched string
	for _, template := range []string{
		lib.NamingTemplate, DefaultEpisodeNamingTemplate,
		"{show} - S{season:02}E{episode:02} - {title}", "{show} - S{season:02}E{episode:02}",
	} {
		old, err := SymlinkPathForEpisodeWithTemplate(lib.ShowsFolder, oldShow, oldEp, c, template)
		if err != nil {
			return "", err
		}
		stem := strings.TrimSuffix(filepath.Base(old), filepath.Ext(old))
		if name == stem {
			return dest, nil
		}
		if len(stem) > len(matched) && (strings.HasPrefix(name, stem+".") ||
			strings.Contains(template, "{title}") && strings.HasPrefix(name, stem+" ")) {
			matched = stem
		}
	}
	if matched != "" {
		ext := filepath.Ext(dest)
		newStem := strings.TrimSuffix(filepath.Base(dest), ext)
		return filepath.Join(filepath.Dir(dest), fitFileName(newStem, strings.TrimPrefix(name, matched)+ext, maxFileNameBytes)), nil
	}
	if mode == metadataUpdate && !IsSubtitleFile(c.Name) && MatchesEpisodeCode(name, oldEp.Season, oldEp.Number) {
		// The database can already have the new title while a prior
		// symlink still uses the placeholder title.
		if _, err := os.Readlink(stored); err != nil {
			return stored, nil
		}
		return dest, nil
	}
	return stored, nil
}

func (lib EpisodeLinks) reconcile(oldShow, show string, oldEp, ep episodeModel.Episode, c epContentModel.EpisodeContent, mode reconcileMode) (string, error) {
	if lib.ShowsFolder == "" || lib.DownloadFolder == "" || !filepath.IsLocal(c.Name) || !filepath.IsLocal(NormalizeFileName(show)) {
		return "", os.ErrInvalid
	}
	if lib.LinkMode == "" {
		lib.LinkMode = LinkModeSymlink
	}
	source, err := filepath.Abs(filepath.Join(lib.DownloadFolder, c.Name))
	if err != nil {
		return "", err
	}
	dest, err := SymlinkPathForEpisodeWithTemplate(lib.ShowsFolder, show, ep, c, lib.NamingTemplate)
	if err != nil {
		return "", err
	}

	libraryFolders.Lock()
	defer libraryFolders.Unlock()
	src, err := os.Stat(source)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if src != nil && !src.Mode().IsRegular() {
		return "", os.ErrInvalid
	}
	stored, err := lib.storedPath(oldShow, show, c)
	if err != nil {
		return "", err
	}
	if stored == "" && src != nil {
		// Reuse a verified old link instead of creating a duplicate when
		// upgrading from a version that did not store the library path.
		original, err := SymlinkPathForEpisode(lib.ShowsFolder, oldShow, oldEp, c)
		if err != nil {
			return "", err
		}
		for _, path := range []string{original, LegacyEpisodePath(lib.ShowsFolder, oldShow, oldEp, c)} {
			if path == "" || lib.reserved(path, c) {
				continue
			}
			info, err := os.Lstat(path)
			if err == nil && os.SameFile(info, src) {
				// No registration means we cannot move this regular file.
				return path, nil
			}
			if err == nil && linksToSource(path, source) {
				stored = path
				break
			}
		}
	}
	if stored != "" && lib.Registered[stored] == -1 && src != nil {
		info, err := os.Stat(stored)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if info != nil && os.SameFile(info, src) {
			return stored, nil
		}
	}
	if stored != "" && !lib.reserved(stored, c) {
		info, err := os.Lstat(stored)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if info != nil {
			if stored == source {
				return stored, nil
			}
			target := dest
			if stored != dest {
				target, err = lib.renamedPath(stored, dest, oldShow, oldEp, c, mode)
				if err != nil {
					return stored, err
				}
			}
			if lib.reserved(target, c) {
				target = stored
			}
			if info.Mode().IsRegular() && (src == nil || !os.SameFile(info, src)) {
				if mode == metadataUpdate && src == nil && lib.LinkMode == LinkModeHardlink &&
					(oldShow != show || oldEp.Name != ep.Name) && target != stored {
					return moveIntoFolder(stored, target)
				}
				return stored, nil
			}
			return reconcileStoredLink(stored, target, source, c.Name, lib.LinkMode, info, src)
		}
	}
	if src == nil {
		// After a library move the old absolute path can be outside the
		// current root. Record the expected file only when the saved path
		// clearly matches it.
		if mode == periodicRepair && stored == "" && lib.movedExpectedPath(c, dest) {
			if info, err := os.Lstat(dest); err == nil && info.Mode().IsRegular() {
				return dest, nil
			}
		}
		return "", os.ErrNotExist
	}

	// A title may have changed while the library was offline. Only move
	// an old symlink when its target is exactly this download.
	path, err := lib.FindSourceEntry(filepath.Dir(dest), ep, c, src)
	if err != nil {
		return "", err
	}
	if path != "" {
		if IsSubtitleFile(c.Name) || lib.reserved(dest, c) || !linksToSource(path, source) {
			return path, nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		return reconcileStoredLink(path, dest, source, c.Name, lib.LinkMode, info, src)
	}
	used := make(map[string]bool)
	for {
		path, err := UniqueSymlinkPathForEpisodeWithTemplate(lib.ShowsFolder, show, ep, c, used, lib.NamingTemplate)
		if err != nil {
			return "", err
		}
		used[path] = true
		if lib.reserved(path, c) {
			continue
		}
		info, err := os.Lstat(path)
		if err == nil {
			if os.SameFile(info, src) || linksToSource(path, source) {
				return path, nil
			}
			continue
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		if err := createUnusedLink(source, path, lib.LinkMode); err != nil {
			return "", err
		}
		return path, nil
	}
}

// A moved download folder can leave a broken registered link behind. Require
// the full relative download name to match before repairing it.
func brokenLinkToPreviousFolder(path, name string) bool {
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return false
	}
	target, err := os.Readlink(path)
	return err == nil && strings.HasSuffix(filepath.Clean(target), string(filepath.Separator)+filepath.Clean(name))
}

func reconcileStoredLink(stored, dest, source, name, mode string, info, src os.FileInfo) (string, error) {
	symlink := info.Mode()&os.ModeSymlink != 0
	sameTarget := symlink && linksToSource(stored, source)
	if symlink && !sameTarget && (src == nil || !brokenLinkToPreviousFolder(stored, name)) {
		return stored, nil
	}
	if !symlink {
		if !info.Mode().IsRegular() || src == nil || !os.SameFile(info, src) || (stored == dest && mode == LinkModeHardlink) {
			return stored, nil
		}
		// Different directory names can still refer to the exact same entry.
		from, err := filepath.EvalSymlinks(stored)
		if err != nil {
			return stored, err
		}
		to, err := filepath.EvalSymlinks(source)
		if err != nil || from == to {
			return stored, err
		}
	}
	if stored != dest {
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			return stored, err
		}
	}
	if src == nil {
		mode = LinkModeSymlink
	}
	if stored == dest && sameTarget && mode == LinkModeSymlink {
		return stored, nil
	}

	// Stage in-place conversions first. A failed hardlink (for example,
	// across mounts) must leave the working symlink and its real path intact.
	next := dest
	if stored == dest {
		next = filepath.Join(filepath.Dir(dest), fmt.Sprintf(".gorgon-tmp-%d-%d", time.Now().UnixNano(), mediaLinkTmpSeq.Add(1)))
	}
	err := createUnusedLink(source, next, mode)
	if err != nil && symlink && mode == LinkModeHardlink {
		if stored == dest && sameTarget {
			return stored, nil
		}
		err = createUnusedLink(source, next, LinkModeSymlink)
	}
	if err != nil {
		return stored, err
	}
	// Never replace the last regular copy with a link to a download that
	// disappeared or changed while the replacement was being prepared.
	if !symlink {
		linked, err := os.Stat(next)
		if err != nil || !os.SameFile(info, linked) {
			return stored, fmt.Errorf("download changed during repair")
		}
	}
	current, err := os.Lstat(stored)
	if err != nil || !os.SameFile(current, info) {
		return stored, fmt.Errorf("episode link changed during repair")
	}
	if stored == dest {
		if err := os.Rename(next, stored); err != nil {
			_ = os.Remove(next)
			return stored, err
		}
	} else if err := os.Remove(stored); err != nil {
		return stored, err
	}
	return dest, nil
}

// Both link operations fail if the requested name is already in use.
func createUnusedLink(source, path, mode string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	switch mode {
	case LinkModeHardlink:
		return os.Link(source, path)
	case LinkModeSymlink:
		relative, err := filepath.Rel(dir, source)
		if err != nil {
			return err
		}
		return os.Symlink(relative, path)
	default:
		return fmt.Errorf("unsupported link mode: %s", mode)
	}
}

func linksToSource(path, source string) bool {
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target) == source
}

// CheckMissingLink accepts a missing entry or this content's own broken link.
// A different target, a shared path or an unreadable file needs manual review.
// With remove set, repeat the same checks immediately before unlinking.
func (lib EpisodeLinks) CheckMissingLink(c epContentModel.EpisodeContent, remove bool) error {
	if c.FilePath == "" {
		return nil
	}
	path, err := filepath.Abs(c.FilePath)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(lib.ShowsFolder)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return os.ErrInvalid
	}
	libraryFolders.Lock()
	defer libraryFolders.Unlock()
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Lstat(rel)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if id, ok := lib.Registered[path]; !ok || c.ID <= 0 || id != c.ID {
		return os.ErrInvalid
	}
	source, err := filepath.Abs(filepath.Join(lib.DownloadFolder, c.Name))
	if err != nil || !filepath.IsLocal(c.Name) || info.Mode()&os.ModeSymlink == 0 || !linksToSource(path, source) {
		return os.ErrInvalid
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return os.ErrInvalid
	}
	if remove {
		return dir.Remove(rel)
	}
	return nil
}
