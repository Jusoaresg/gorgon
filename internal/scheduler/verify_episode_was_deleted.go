package scheduler

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/config"
	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	epContentRepository "github.com/jusoaresg/gorgon/internal/episode_content/repository"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	"github.com/jusoaresg/gorgon/internal/health"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
)

const (
	checkStorage = "Deletion check paused. Check that your drives are connected and that Gorgon can open your shows and downloads folders."
	checkFiles   = "Some episodes could not be checked. Check their files and folder permissions, then run the check again."
	checkChanged = "Files or downloads changed during the check. Wait for downloads to finish and run the check again."
	checkClient  = "Could not confirm a removal. Check the qBittorrent connection and run the check again."
)

func VerifyEpisodeWasDeleted() {
	VerifyEpisodeWasDeletedWithDB(config.GetSQLite())
}

func VerifyEpisodeWasDeletedWithDB(db *sqlx.DB) {
	cfg, err := config.LoadConfig()
	if err != nil {
		health.RecordWorkerRun(health.WorkerVerifyDeleted, health.StatusDegraded, checkStorage)
		return
	}
	verifyEpisodeWasDeletedWithDeps(db, cfg, func(logger *slog.Logger) (qbittorrentService.TorrentDeleter, error) {
		return qbittorrentService.NewQBittorrentService(logger)
	})
}

type torrentClientFactory func(*slog.Logger) (qbittorrentService.TorrentDeleter, error)

func verifyEpisodeWasDeletedWithDeps(db *sqlx.DB, cfg *schemas.ConfigFile, newClient torrentClientFactory) {
	logger := config.GetLogger().WithGroup("scheduler").With("name", "VerifyEpisodeWasDeleted")
	detail := checkStorage
	if db != nil && cfg != nil {
		detail = checkEpisodeFiles(db, cfg, newClient, logger)
	}
	if detail != "" {
		logger.Warn(detail)
		health.RecordWorkerRun(health.WorkerVerifyDeleted, health.StatusDegraded, detail)
		return
	}
	health.RecordWorkerRun(health.WorkerVerifyDeleted, "ok", "")
}

type checkedEpisode struct {
	episode  model.Episode
	showName string
	contents []epContentModel.EpisodeContent
}

// Keep the alert short even when a whole drive is offline.
func missingEpisodesMessage(missing []checkedEpisode) string {
	var shows []string
	seasons := make(map[string][]int)
	for _, check := range missing {
		name, season := check.showName, check.episode.Season
		if seasons[name] == nil {
			shows = append(shows, name)
		}
		if !slices.Contains(seasons[name], season) {
			seasons[name] = append(seasons[name], season)
		}
	}
	var locations []string
	for _, name := range shows[:min(3, len(shows))] {
		numbers := seasons[name]
		slices.Sort(numbers)
		where := fmt.Sprintf("%s, season %d", name, numbers[0])
		if len(numbers) > 1 {
			where += fmt.Sprintf(" and %d more", len(numbers)-1)
		}
		locations = append(locations, where)
	}
	if extra := len(shows) - len(locations); extra > 0 {
		locations = append(locations, fmt.Sprintf("%d more show%s", extra, pluralSuffix(extra)))
	}
	return fmt.Sprintf("Check your drives first. Gorgon could not find %d episode%s in your library (%s). "+
		"If you removed the files yourself, open the show page. Both actions below also delete the downloads. "+
		"Use Delete Downloaded Episode (trash icon) for one episode. "+
		"Only for an entire season, click Watching or Partial, choose Skipped and click Save.",
		len(missing), pluralSuffix(len(missing)), strings.Join(locations, ", "))
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

type fileEvidence struct {
	path string
	info os.FileInfo
}

func (f fileEvidence) unchanged() bool {
	if f.info == nil {
		return false
	}
	stat := os.Stat
	if f.info.Mode()&os.ModeSymlink != 0 {
		stat = os.Lstat
	}
	info, err := stat(f.path)
	return err == nil && os.SameFile(info, f.info)
}

func (f *fileEvidence) inspect(path string) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected an episode file at %s", path)
	}
	*f = fileEvidence{path, info}
	return nil
}

type storageEvidence struct {
	shows, downloads fileEvidence
}

func (s storageEvidence) unchanged() bool {
	return s.shows.unchanged() && s.downloads.unchanged()
}

// Read both sides without creating any links. A repair could otherwise
// make a missing drive look available to the rest of the scan.
func (check checkedEpisode) inspect(lib utils.EpisodeLinks) (storageEvidence, error) {
	var found storageEvidence
	if len(check.contents) == 0 {
		return found, errUnconfirmedAbsence
	}
	for _, c := range check.contents {
		if c.Name == "" && c.FilePath == "" {
			continue
		}
		stored, err := utils.ResolveStoredLinkPath(lib.ShowsFolder, check.showName, check.episode, c)
		if err != nil {
			return found, err
		}
		if err := found.shows.inspect(stored); err != nil {
			return found, err
		}
		if c.Name == "" {
			continue
		}
		if !filepath.IsLocal(c.Name) {
			return found, os.ErrInvalid
		}
		source := filepath.Join(lib.DownloadFolder, c.Name)
		if err := found.downloads.inspect(source); err != nil {
			return found, err
		}
		expected, err := utils.SymlinkPathForEpisodeWithTemplate(lib.ShowsFolder, check.showName, check.episode, c, lib.NamingTemplate)
		if err != nil {
			return found, err
		}
		for _, path := range []string{expected, utils.LegacyEpisodePath(lib.ShowsFolder, check.showName, check.episode, c)} {
			if path != "" && path != stored {
				if err := found.shows.inspect(path); err != nil {
					return found, err
				}
			}
		}
		if found.shows.path == "" && found.downloads.path == source {
			path, err := lib.FindSourceEntry(filepath.Dir(expected), check.episode, c, found.downloads.info)
			if err != nil {
				return found, err
			}
			if path != "" {
				found.shows = fileEvidence{path, found.downloads.info}
			} else if lib.Registered[stored] == c.ID {
				// After a download move only a broken link inside the
				// current library can serve as evidence for repair.
				if info, err := os.Lstat(stored); err == nil && info.Mode()&os.ModeSymlink != 0 {
					found.shows = fileEvidence{stored, info}
				}
			}
		}
	}
	if found.shows.path == "" && found.downloads.path == "" {
		return found, check.confirmAbsent(lib)
	}
	return found, nil
}

// confirmAbsent has already verified that any remaining entry is this
// episode's own broken link. A new import alone cannot prove a disk is back.
func (check checkedEpisode) hasBrokenLink() bool {
	for _, c := range check.contents {
		if info, err := os.Lstat(c.FilePath); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

var errUnconfirmedAbsence = errors.New("no files found at the current library location")

// A matching video under another name can be a manual rename or an old
// library import. Its name is enough to defer removal, never to claim it.
func (check checkedEpisode) confirmAbsent(lib utils.EpisodeLinks) error {
	owned := make(map[string]bool)
	var unconfirmed error
	for _, c := range check.contents {
		if err := lib.CheckMissingLink(c, false); err != nil {
			// A stale registration can make an absence unsafe to act on.
			// Keep actual filesystem errors local to this episode.
			if err == os.ErrInvalid {
				unconfirmed = errUnconfirmedAbsence
			} else {
				return err
			}
		}
		if c.FilePath != "" {
			path, err := filepath.Abs(c.FilePath)
			if err != nil {
				return err
			}
			owned[path] = true
		}
	}
	show, err := utils.ShowFolderPath(lib.ShowsFolder, check.showName)
	if err != nil {
		return err
	}
	dir := filepath.Join(show, fmt.Sprintf("Season %d", check.episode.Season))
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return unconfirmed
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if owned[filepath.Join(dir, entry.Name())] || !utils.MatchesEpisodeCode(entry.Name(), check.episode.Season, check.episode.Number) {
			continue
		}
		for _, c := range check.contents {
			if utils.IsVideoFile(entry.Name()) || strings.EqualFold(filepath.Ext(entry.Name()), filepath.Ext(c.Name)) {
				return fmt.Errorf("another file matches this episode: %s", entry.Name())
			}
		}
	}
	return unconfirmed
}

func checkEpisodeFiles(db *sqlx.DB, cfg *schemas.ConfigFile, newClient torrentClientFactory, logger *slog.Logger) string {
	episodes, err := episodeRepository.NewEpisodeRepository(db).ListByTracking(model.TrackingDownloaded)
	if err != nil {
		return checkFiles
	}
	shows, err := showRepository.NewShowRepository(db).List()
	if err != nil {
		return checkFiles
	}
	cleanEmptyFolders := func() {
		for _, show := range shows {
			utils.RemoveEmptyShowFolders(cfg.ShowsFolder, show.Name)
		}
	}
	showsRoot, err := os.Stat(cfg.ShowsFolder)
	if err != nil || !showsRoot.IsDir() {
		return checkStorage
	}
	if _, err := os.ReadDir(cfg.ShowsFolder); err != nil {
		return checkStorage
	}
	if len(episodes) == 0 {
		cleanEmptyFolders()
		return ""
	}
	downloadsRoot, err := os.Stat(cfg.QBittorrentDownloadFolder)
	if err != nil || !downloadsRoot.IsDir() {
		return checkStorage
	}
	if _, err := os.ReadDir(cfg.QBittorrentDownloadFolder); err != nil {
		return checkStorage
	}
	roots := storageEvidence{fileEvidence{cfg.ShowsFolder, showsRoot}, fileEvidence{cfg.QBittorrentDownloadFolder, downloadsRoot}}
	names := make(map[int64]string, len(shows))
	for _, show := range shows {
		names[show.ID] = show.Name
	}
	contentRepo := epContentRepository.NewEpisodeContentRepository(db)
	contents, err := contentRepo.List()
	if err != nil {
		return checkFiles
	}
	lib := utils.EpisodeLinks{
		ShowsFolder: cfg.ShowsFolder, DownloadFolder: cfg.QBittorrentDownloadFolder,
		LinkMode: cfg.LinkMode, NamingTemplate: cfg.EpisodeNamingTemplate,
		Registered: make(map[string]int64),
	}
	byEpisode := make(map[int64][]epContentModel.EpisodeContent)
	for _, c := range contents {
		byEpisode[c.EpisodeId] = append(byEpisode[c.EpisodeId], c)
		if c.FilePath == "" {
			continue
		}
		path, err := filepath.Abs(c.FilePath)
		if err != nil {
			continue
		}
		if _, exists := lib.Registered[path]; exists {
			lib.Registered[path] = -1 // No row may replace a shared name.
		} else {
			lib.Registered[path] = c.ID
		}
	}

	var evidence storageEvidence
	var present, absent []checkedEpisode
	var missing *checkedEpisode
	var independentCopy, unconfirmed bool
	var detail string
	for _, ep := range episodes {
		check := checkedEpisode{ep, names[ep.ShowID], byEpisode[ep.ID]}
		if !filepath.IsLocal(utils.NormalizeFileName(check.showName)) {
			detail = checkFiles
			continue
		}
		files, err := check.inspect(lib)
		if err != nil {
			logger.Warn("Cannot verify episode files", slog.Int64("episode_id", ep.ID), slog.Any("error", err))
			detail = checkFiles
			if errors.Is(err, errUnconfirmedAbsence) {
				absent = append(absent, check)
				unconfirmed = true
			}
			continue
		}
		if files.shows.path == "" {
			absent = append(absent, check)
			if files.downloads.path == "" {
				missing = &check
				continue
			}
		}
		if !independentCopy && files.shows.path != "" && (evidence.shows.path == "" || files.shows.info.Mode().IsRegular()) {
			evidence.shows = files.shows
			info, err := os.Lstat(files.shows.path)
			independentCopy = err == nil && info.Mode().IsRegular()
		}
		if files.downloads.path != "" {
			evidence.downloads = files.downloads
		}
		present = append(present, check)
	}

	// A fresh import on an empty mount is not enough proof. Even repeated
	// checks cannot tell a storage outage from a bulk deletion.
	if len(absent) > 1 {
		return missingEpisodesMessage(absent)
	}
	storageReady := func() bool {
		if !roots.unchanged() || !evidence.unchanged() {
			return false
		}
		return missing == nil || evidence.shows.info.Mode().IsRegular() && (independentCopy || missing.hasBrokenLink())
	}
	unconfirmedOnly := len(absent) == 1 && missing == nil && unconfirmed
	showsReady := roots.unchanged() && evidence.shows.unchanged()
	if len(absent) != 0 && !storageReady() && !(unconfirmedOnly && showsReady) {
		if cfg.LinkMode == utils.LinkModeHardlink && showsReady {
			cleanEmptyFolders()
		}
		return missingEpisodesMessage(absent)
	}
	if missing != nil {
		if reason := missing.remove(db, lib, storageReady, newClient, logger); reason != "" {
			detail = reason
		}
		// The confirmed broken link may now have been removed.
		if !roots.unchanged() || !evidence.unchanged() {
			return checkStorage
		}
	}
	ambiguous := make(map[string]bool)
	claimed := make(map[string]int)
	for _, check := range present {
		for _, c := range check.contents {
			if c.Name == "" {
				continue
			}
			if dest, ok := lib.MovedExpectedPath(check.showName, check.episode, c); ok {
				claimed[dest]++
				if claimed[dest] > 1 {
					ambiguous[dest] = true
				}
			}
		}
	}
	for _, check := range present {
		if !roots.unchanged() {
			return checkStorage
		}
		if err := check.repair(db, lib, ambiguous); err != nil {
			logger.Warn("Could not repair episode links", slog.Int64("episode_id", check.episode.ID), slog.Any("error", err))
			detail = checkFiles
		}
	}
	cleanEmptyFolders()
	if unconfirmed {
		return missingEpisodesMessage(absent)
	}
	return detail
}

func (check checkedEpisode) unchanged(db *sqlx.DB) bool {
	current, err := episodeRepository.NewEpisodeRepository(db).GetByID(check.episode.ID)
	if err != nil || current != check.episode {
		return false
	}
	show, err := showRepository.NewShowRepository(db).GetById(check.episode.ShowID)
	if err != nil || show.Name != check.showName {
		return false
	}
	repo := epContentRepository.NewEpisodeContentRepository(db)
	files, err := repo.ListByEpisodeId(check.episode.ID)
	return err == nil && slices.Equal(files, check.contents)
}

func (check checkedEpisode) repair(db *sqlx.DB, lib utils.EpisodeLinks, ambiguous map[string]bool) error {
	unlock, ok := concurrency.TryLockEpisode(check.episode.ID)
	if !ok {
		return errors.New("episode is busy")
	}
	defer unlock()
	if !check.unchanged(db) {
		return errors.New("episode or show changed during the check")
	}
	repo := epContentRepository.NewEpisodeContentRepository(db)
	for _, c := range check.contents {
		if c.Name == "" {
			continue
		}
		if dest, ok := lib.MovedExpectedPath(check.showName, check.episode, c); ok && ambiguous[dest] {
			continue
		}
		path, err := lib.Repair(check.showName, check.episode, c)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if path != "" && c.FilePath != path {
			if lib.Registered[path] != -1 {
				lib.Registered[path] = c.ID
			}
			c.FilePath = path
			if err := repo.Update(c); err != nil {
				return err
			}
		}
	}
	return nil
}

func episodeTorrent(repo *episodeTorrentRepository.EpisodeTorrentRepository, id int64) (episodeTorrentModel.EpisodeTorrent, error) {
	torrent, err := repo.GetByEpisodeID(id)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return torrent, err
}

func (check checkedEpisode) remove(db *sqlx.DB, lib utils.EpisodeLinks, storageReady func() bool, newClient torrentClientFactory, logger *slog.Logger) string {
	ep := check.episode
	episodes := episodeRepository.NewEpisodeRepository(db)
	contents := epContentRepository.NewEpisodeContentRepository(db)
	torrents := episodeTorrentRepository.NewEpisodeTorrentRepository(db)

	// Match imports and manual status changes: episode, batch hashes, then
	// client hashes. Never wait for a batch that may need this episode.
	unlock, ok := concurrency.TryLockEpisode(ep.ID)
	if !ok {
		return checkChanged
	}
	defer unlock()
	torrent, err := episodeTorrent(torrents, ep.ID)
	if err != nil {
		return checkFiles
	}
	hashes := torrent.AllHashes()
	for _, hash := range hashes {
		release, ok := concurrency.TryLockTorrentHash(hash)
		if !ok {
			return checkChanged
		}
		defer release()
	}
	defer concurrency.LockTorrentsInClient(hashes...)()
	var unused []string
	for _, hash := range hashes {
		others, err := torrents.CountOtherEpisodesByHash(hash, ep.ID)
		if err != nil {
			return checkFiles
		}
		if others == 0 {
			unused = append(unused, hash)
		}
	}
	var client qbittorrentService.TorrentDeleter
	if len(unused) != 0 {
		client, err = newClient(logger)
		if err != nil || client == nil {
			return checkClient
		}
	}

	// An import, a metadata update or a disk change can invalidate the scan
	// while waiting for a lock or qBittorrent.
	stillMissing := func() bool {
		if !check.unchanged(db) {
			return false
		}
		now, err := episodeTorrent(torrents, ep.ID)
		if err != nil || now != torrent {
			return false
		}
		for _, hash := range unused {
			if others, err := torrents.CountOtherEpisodesByHash(hash, ep.ID); err != nil || others != 0 {
				return false
			}
		}
		found, err := check.inspect(lib)
		return err == nil && found.shows.path == "" && found.downloads.path == "" && storageReady()
	}
	if !stillMissing() {
		return checkChanged
	}
	if len(unused) != 0 {
		// Remove only the entry so orphan cleanup cannot delete files later.
		if err := client.DeleteTorrents(unused, false); err != nil {
			return checkClient
		}
		if !stillMissing() {
			return checkChanged
		}
	}
	for _, c := range check.contents {
		if err := lib.CheckMissingLink(c, true); err != nil {
			return checkFiles
		}
	}

	tx, err := db.Beginx()
	if err != nil {
		return checkFiles
	}
	defer tx.Rollback()
	ep.SetNotInstalled()
	if err := episodes.UpdateTx(tx, ep); err != nil {
		return checkFiles
	}
	if err := contents.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
		return checkFiles
	}
	if err := torrents.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
		return checkFiles
	}
	if err := tx.Commit(); err != nil {
		return checkFiles
	}
	history := historyService.NewHistoryService(db, logger)
	if _, err := history.RecordDeleted(ep.ShowID, ep.ID, check.showName, ep.Season, ep.Number,
		torrent.Title, torrent.Hash, torrent.Indexer, "disk_missing", "episode files removed from disk"); err != nil {
		logger.Warn("Could not record episode removal", slog.Int64("episode_id", ep.ID), slog.Any("error", err))
	}
	return ""
}
