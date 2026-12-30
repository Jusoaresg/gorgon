package api

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	qbittorrentService "github.com/jusoaresg/gorgon/external/qbittorrent/service"
	episodeEvents "github.com/jusoaresg/gorgon/internal/episode/events"
	episodeModel "github.com/jusoaresg/gorgon/internal/episode/model"
	epContentModel "github.com/jusoaresg/gorgon/internal/episode_content/model"
	episodeTorrentModel "github.com/jusoaresg/gorgon/internal/episode_torrent/model"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/jusoaresg/gorgon/utils"
)

const lockRetryInterval = 25 * time.Millisecond

// lockWaitLimit is how long one request waits in total for episodes that a
// worker is processing. It is a variable so tests can shorten it.
var lockWaitLimit = 15 * time.Second

// statusChange applies one status request and counts what happened to each episode.
type statusChange struct {
	h            *Handler
	cfg          *schemas.ConfigFile
	tracking     string
	keepExisting bool
	deadline     time.Time

	client     qbittorrentService.TorrentDeleter
	clientErr  error
	clientInit bool

	updated       int
	kept          int
	alreadyWanted int
	failed        int
	busy          int
	filesShared   bool
}

func (s *statusChange) discardsMedia() bool {
	return !s.keepExisting && s.tracking != episodeModel.TrackingDownloaded && s.tracking != episodeModel.TrackingSnatched
}

// leaveAsIs counts and reports episodes that a keepExisting request must not touch.
func (s *statusChange) leaveAsIs(ep episodeModel.Episode) bool {
	if !s.keepExisting {
		return false
	}
	switch ep.Tracking {
	case episodeModel.TrackingSkipped, episodeModel.TrackingMissing:
		return false
	case episodeModel.TrackingWanted:
		s.alreadyWanted++
	default:
		s.kept++
	}
	return true
}

func (s *statusChange) run(episodes []episodeModel.Episode) error {
	ids := make([]int64, 0, len(episodes))
	for _, ep := range episodes {
		if !s.leaveAsIs(ep) {
			ids = append(ids, ep.ID)
		}
	}
	torrents, err := s.h.EpisodeTorrentRepo.ListByEpisodeIDs(ids)
	if err != nil {
		return err
	}
	for _, group := range groupBySharedTorrent(ids, torrents) {
		s.applyToGroup(group)
	}
	return nil
}

// applyToGroup changes episodes that share torrents together, so a failure in
// the torrent client leaves all of them intact.
func (s *statusChange) applyToGroup(ids []int64) {
	unlock, torrents, err := s.lockGroup(ids)
	if err != nil {
		s.h.Logger.Error("Failed to read torrents before changing episode status", slog.Any("episode_ids", ids), slog.String("error", err.Error()))
		s.failed += len(ids)
		return
	}
	if unlock == nil {
		s.h.Logger.Warn("Episodes are still being processed, status not changed", slog.Any("episode_ids", ids))
		s.busy += len(ids)
		return
	}
	defer unlock()

	// A worker may have finished an import while this request waited.
	episodes, err := s.h.EpisodeRepo.GetAllByID(ids...)
	if err != nil {
		s.h.Logger.Error("Failed to read episodes before changing status", slog.Any("episode_ids", ids), slog.String("error", err.Error()))
		s.failed += len(ids)
		return
	}

	if s.discardsMedia() {
		if err := s.discard(episodes, torrents); err != nil {
			s.h.Logger.Error("Failed to discard downloads, status not changed", slog.Any("episode_ids", ids), slog.String("error", err.Error()))
			s.failed += len(episodes)
			return
		}
		s.updated += len(episodes)
		return
	}

	for _, ep := range episodes {
		if s.leaveAsIs(ep) {
			continue
		}
		ep.Tracking = s.tracking
		if err := s.h.EpisodeRepo.Update(ep); err != nil {
			s.h.Logger.Error("Failed to update episode tracking status", slog.Int64("episode_id", ep.ID), slog.String("error", err.Error()))
			s.failed++
			continue
		}
		s.updated++
		infoURL := ""
		if !s.keepExisting {
			infoURL = torrents[ep.ID].InfoUrl
		}
		episodeEvents.EmitEpisodeTrackingUpdatedEvent(ep.ID, ep.Tracking, infoURL)
	}
}

// lockGroup locks the episodes and their torrents, and returns the torrents as
// read under the lock. It never waits while holding a lock. importBatchTorrent
// holds one episode and the torrent while it waits for sibling episodes, so
// waiting here with a sibling locked would block both sides forever.
// A nil unlock means the time ran out.
func (s *statusChange) lockGroup(ids []int64) (func(), map[int64]episodeTorrentModel.EpisodeTorrent, error) {
	for {
		unlock, torrents, err := s.tryLockGroup(ids)
		if err != nil || unlock != nil {
			return unlock, torrents, err
		}
		if !time.Now().Before(s.deadline) {
			return nil, nil, nil
		}
		time.Sleep(lockRetryInterval)
	}
}

func (s *statusChange) tryLockGroup(ids []int64) (func(), map[int64]episodeTorrentModel.EpisodeTorrent, error) {
	var held []func()
	release := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i]()
		}
	}

	for _, id := range ids {
		unlock, ok := concurrency.TryLockEpisode(id)
		if !ok {
			release()
			return nil, nil, nil
		}
		held = append(held, unlock)
	}

	rows, err := s.h.EpisodeTorrentRepo.ListByEpisodeIDs(ids)
	if err != nil {
		release()
		return nil, nil, err
	}
	torrents := make(map[int64]episodeTorrentModel.EpisodeTorrent, len(rows))
	locked := make(map[string]bool)
	for _, t := range rows {
		torrents[t.EpisodeId] = t
		for _, hash := range t.AllHashes() {
			key := strings.ToLower(hash)
			if locked[key] {
				continue
			}
			unlock, ok := concurrency.TryLockTorrentHash(key)
			if !ok {
				release()
				return nil, nil, nil
			}
			locked[key] = true
			held = append(held, unlock)
		}
	}
	return release, torrents, nil
}

// discard removes the downloads of all given episodes and saves the new status.
// Torrents and files still used by any other episode, of any season, are kept.
func (s *statusChange) discard(episodes []episodeModel.Episode, torrents map[int64]episodeTorrentModel.EpisodeTorrent) error {
	contents := make(map[int64][]epContentModel.EpisodeContent, len(episodes))
	users := make(map[string]int)
	sample := make(map[string]int64)
	var hashes []string
	for _, ep := range episodes {
		list, err := s.h.EpisodeContentRepo.ListByEpisodeId(ep.ID)
		if err != nil {
			return err
		}
		contents[ep.ID] = list
		for _, hash := range torrents[ep.ID].AllHashes() {
			key := strings.ToLower(hash)
			if users[key] == 0 {
				hashes = append(hashes, hash)
				sample[key] = ep.ID
			}
			users[key]++
		}
	}

	// Nobody may pick one of these torrents between the check and the saved status.
	unlockClient := concurrency.LockTorrentsInClient(hashes...)
	defer unlockClient()

	usedElsewhere := make(map[string]bool)
	var toDelete []string
	for _, hash := range hashes {
		key := strings.ToLower(hash)
		others, err := s.h.EpisodeTorrentRepo.CountOtherEpisodesByHash(hash, sample[key])
		if err != nil {
			return err
		}
		if others > users[key]-1 {
			usedElsewhere[key] = true
			continue
		}
		toDelete = append(toDelete, hash)
	}

	if len(toDelete) > 0 {
		client, err := s.torrentClient()
		if err != nil {
			return err
		}
		if err := client.DeleteTorrents(toDelete, true); err != nil {
			return err
		}
	}

	if err := s.saveDiscarded(episodes); err != nil {
		return err
	}

	for _, ep := range episodes {
		keepFiles := false
		for _, hash := range torrents[ep.ID].AllHashes() {
			keepFiles = keepFiles || usedElsewhere[strings.ToLower(hash)]
		}
		s.filesShared = s.filesShared || keepFiles
		s.removeFiles(ep, contents[ep.ID], keepFiles)
		episodeEvents.EmitEpisodeTrackingUpdatedEvent(ep.ID, s.tracking, "")
	}
	return nil
}

func (s *statusChange) saveDiscarded(episodes []episodeModel.Episode) error {
	tx, err := s.h.DB.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, ep := range episodes {
		if err := s.h.EpisodeContentRepo.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
			return err
		}
		if err := s.h.EpisodeTorrentRepo.DeleteByEpisodeIDTx(tx, ep.ID); err != nil {
			return err
		}
		ep.Tracking = s.tracking
		if err := s.h.EpisodeRepo.UpdateTx(tx, ep); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// removeFiles removes the episode from the library folder, and its downloaded
// files too unless keepFiles is set.
func (s *statusChange) removeFiles(ep episodeModel.Episode, contents []epContentModel.EpisodeContent, keepFiles bool) {
	if s.cfg == nil {
		return
	}
	if !keepFiles && s.cfg.QBittorrentDownloadFolder != "" {
		for _, ec := range contents {
			if ec.Name == "" {
				continue
			}
			if _, err := utils.DeleteFile(s.cfg.QBittorrentDownloadFolder, ec.Name); err != nil && !os.IsNotExist(err) {
				s.h.Logger.Error("Failed to delete downloaded episode file",
					slog.Int64("episode_id", ep.ID),
					slog.String("file", ec.Name),
					slog.String("error", err.Error()),
				)
			}
		}
	}

	show, err := s.h.ShowRepo.GetById(ep.ShowID)
	if err != nil {
		return
	}
	for _, ec := range contents {
		_ = utils.DeleteSymlink(s.cfg.ShowsFolder, show.Name, ep, ec)
	}
	_ = utils.DeleteSymlink(s.cfg.ShowsFolder, show.Name, ep, epContentModel.EpisodeContent{})
	_ = utils.CleanBrokenSymlinksInSeason(s.cfg.ShowsFolder, show.Name, ep.Season)
}

func (s *statusChange) torrentClient() (qbittorrentService.TorrentDeleter, error) {
	if !s.clientInit {
		s.clientInit = true
		s.client, s.clientErr = s.h.newTorrentClient()
	}
	return s.client, s.clientErr
}

func (s *statusChange) successMessage() string {
	var parts []string
	if s.updated > 0 {
		parts = append(parts, fmt.Sprintf("%s now %s.", episodesAre(s.updated), s.tracking))
	} else {
		parts = append(parts, "Nothing to change.")
		if s.alreadyWanted > 0 {
			verb := "episodes were"
			if s.alreadyWanted == 1 {
				verb = "episode was"
			}
			parts = append(parts, fmt.Sprintf("%d %s already wanted.", s.alreadyWanted, verb))
		}
	}
	if s.kept == 1 {
		parts = append(parts, "1 was kept because it is already downloaded or downloading.")
	} else if s.kept > 1 {
		parts = append(parts, fmt.Sprintf("%d were kept because they are already downloaded or downloading.", s.kept))
	}
	if s.filesShared {
		parts = append(parts, "Some files were kept because other episodes still use them.")
	}
	return strings.Join(parts, " ")
}

func (s *statusChange) failureMessage() string {
	msg := fmt.Sprintf("Failed to update %d episode(s).", s.failed+s.busy)
	if s.updated > 0 {
		msg = fmt.Sprintf("Updated %d episode(s), but %d failed and stayed as before.", s.updated, s.failed+s.busy)
	}
	if s.failed > 0 {
		msg += " Check that qBittorrent is running and try again."
	}
	if s.busy > 0 {
		msg += fmt.Sprintf(" %s still being processed. Try again in a minute.", episodesAre(s.busy))
	}
	return msg
}

func episodesAre(n int) string {
	if n == 1 {
		return "1 episode is"
	}
	return fmt.Sprintf("%d episodes are", n)
}

// groupBySharedTorrent puts episodes linked by a common torrent, current or
// previous, in the same group. Episodes without a torrent stay alone.
func groupBySharedTorrent(ids []int64, torrents []episodeTorrentModel.EpisodeTorrent) [][]int64 {
	parent := make(map[int64]int64, len(ids))
	for _, id := range ids {
		parent[id] = id
	}
	root := func(id int64) int64 {
		for parent[id] != id {
			id = parent[id]
		}
		return id
	}
	firstByHash := make(map[string]int64)
	for _, t := range torrents {
		for _, hash := range t.AllHashes() {
			key := strings.ToLower(hash)
			if first, ok := firstByHash[key]; ok {
				parent[root(t.EpisodeId)] = root(first)
			} else {
				firstByHash[key] = t.EpisodeId
			}
		}
	}

	position := make(map[int64]int)
	var groups [][]int64
	for _, id := range ids {
		r := root(id)
		i, ok := position[r]
		if !ok {
			i = len(groups)
			position[r] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], id)
	}
	return groups
}
