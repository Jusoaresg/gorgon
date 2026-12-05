package service

import (
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/internal/history/model"
	"github.com/jusoaresg/gorgon/internal/history/repository"
)

const DefaultMaxHistoryRows = 5000

type HistoryService struct {
	repo   repository.HistoryRepositoryInterface
	logger *slog.Logger
	nowFn  func() time.Time
}

func NewHistoryService(db *sqlx.DB, logger *slog.Logger) *HistoryService {
	if logger == nil {
		logger = slog.Default()
	}
	return &HistoryService{
		repo:   repository.NewHistoryRepository(db),
		logger: logger.WithGroup("history"),
		nowFn:  time.Now,
	}
}

func NewHistoryServiceWithRepo(repo repository.HistoryRepositoryInterface, logger *slog.Logger) *HistoryService {
	if logger == nil {
		logger = slog.Default()
	}
	return &HistoryService{
		repo:   repo,
		logger: logger.WithGroup("history"),
		nowFn:  time.Now,
	}
}

func (s *HistoryService) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

func (s *HistoryService) Record(event model.ActivityEvent, details model.EventDetails) (int64, error) {
	nowUnix := s.nowFn().Unix()
	if event.CreatedAt == 0 {
		event.CreatedAt = nowUnix
	}
	if event.LastOccurredAt == 0 {
		event.LastOccurredAt = event.CreatedAt
	}
	event.TorrentHash = strings.TrimSpace(event.TorrentHash)
	event.ReleaseTitle = strings.TrimSpace(event.ReleaseTitle)
	event.ShowName = strings.TrimSpace(event.ShowName)
	event.Indexer = strings.TrimSpace(event.Indexer)

	detailsBytes, err := json.Marshal(details)
	if err != nil {
		return 0, err
	}
	event.Details = string(detailsBytes)

	// Deduplicate repeated import_failed events for the same episode, hash, and error message
	if event.EventType == model.EventImportFailed && event.EpisodeID > 0 {
		latest, findErr := s.repo.GetLatestByEpisodeAndHash(event.EpisodeID, event.TorrentHash)
		if findErr != nil {
			s.logger.Warn("failed to check existing import_failed event for deduplication", slog.String("error", findErr.Error()))
		} else if latest != nil && latest.EventType == model.EventImportFailed {
			prevDetails := latest.ParsedDetails()
			if strings.TrimSpace(prevDetails.Error) == strings.TrimSpace(details.Error) {
				if incErr := s.repo.IncrementOccurrence(latest.ID, event.LastOccurredAt); incErr != nil {
					return 0, incErr
				}
				return latest.ID, nil
			}
		}
	}

	id, err := s.repo.Create(event)
	if err != nil {
		return 0, err
	}

	return id, nil
}

func (s *HistoryService) RecordSnatched(showID, episodeID int64, showName string, season, episodeNumber int, releaseTitle, torrentHash, indexer string, score int, isManual bool) (int64, error) {
	source := "auto"
	if isManual {
		source = "manual"
	}
	return s.Record(model.ActivityEvent{
		EventType:     model.EventSnatched,
		ShowID:        showID,
		EpisodeID:     episodeID,
		ShowName:      showName,
		Season:        season,
		EpisodeNumber: episodeNumber,
		ReleaseTitle:  releaseTitle,
		TorrentHash:   torrentHash,
		Indexer:       indexer,
	}, model.EventDetails{
		Score:  score,
		Manual: isManual,
		Source: source,
	})
}

func (s *HistoryService) RecordImported(showID, episodeID int64, showName string, season, episodeNumber int, releaseTitle, torrentHash, indexer, linkMode string, score int) (int64, error) {
	return s.Record(model.ActivityEvent{
		EventType:     model.EventImported,
		ShowID:        showID,
		EpisodeID:     episodeID,
		ShowName:      showName,
		Season:        season,
		EpisodeNumber: episodeNumber,
		ReleaseTitle:  releaseTitle,
		TorrentHash:   torrentHash,
		Indexer:       indexer,
	}, model.EventDetails{
		LinkMode: linkMode,
		Score:    score,
	})
}

func (s *HistoryService) RecordUpgraded(showID, episodeID int64, showName string, season, episodeNumber int, oldReleaseTitle, newReleaseTitle, torrentHash, indexer, linkMode string, oldScore, newScore int) (int64, error) {
	return s.Record(model.ActivityEvent{
		EventType:     model.EventUpgraded,
		ShowID:        showID,
		EpisodeID:     episodeID,
		ShowName:      showName,
		Season:        season,
		EpisodeNumber: episodeNumber,
		ReleaseTitle:  newReleaseTitle,
		TorrentHash:   torrentHash,
		Indexer:       indexer,
	}, model.EventDetails{
		LinkMode:        linkMode,
		OldScore:        oldScore,
		NewScore:        newScore,
		OldReleaseTitle: strings.TrimSpace(oldReleaseTitle),
	})
}

func (s *HistoryService) RecordBlacklisted(showID, episodeID int64, showName string, season, episodeNumber int, releaseTitle, torrentHash, indexer, reason string, isManual bool) (int64, error) {
	source := "auto"
	if isManual {
		source = "manual"
	}
	return s.Record(model.ActivityEvent{
		EventType:     model.EventBlacklisted,
		ShowID:        showID,
		EpisodeID:     episodeID,
		ShowName:      showName,
		Season:        season,
		EpisodeNumber: episodeNumber,
		ReleaseTitle:  releaseTitle,
		TorrentHash:   torrentHash,
		Indexer:       indexer,
	}, model.EventDetails{
		Reason: strings.TrimSpace(reason),
		Manual: isManual,
		Source: source,
	})
}

func (s *HistoryService) RecordImportFailed(showID, episodeID int64, showName string, season, episodeNumber int, releaseTitle, torrentHash, indexer, errMsg string) (int64, error) {
	return s.Record(model.ActivityEvent{
		EventType:     model.EventImportFailed,
		ShowID:        showID,
		EpisodeID:     episodeID,
		ShowName:      showName,
		Season:        season,
		EpisodeNumber: episodeNumber,
		ReleaseTitle:  releaseTitle,
		TorrentHash:   torrentHash,
		Indexer:       indexer,
	}, model.EventDetails{
		Error: strings.TrimSpace(errMsg),
	})
}

func (s *HistoryService) RecordDeleted(showID, episodeID int64, showName string, season, episodeNumber int, releaseTitle, torrentHash, indexer, source, reason string) (int64, error) {
	return s.Record(model.ActivityEvent{
		EventType:     model.EventDeleted,
		ShowID:        showID,
		EpisodeID:     episodeID,
		ShowName:      showName,
		Season:        season,
		EpisodeNumber: episodeNumber,
		ReleaseTitle:  releaseTitle,
		TorrentHash:   torrentHash,
		Indexer:       indexer,
	}, model.EventDetails{
		Source: strings.TrimSpace(source),
		Reason: strings.TrimSpace(reason),
	})
}

func (s *HistoryService) List(filter model.ListFilter) ([]model.ActivityEvent, int, error) {
	total, err := s.repo.Count(filter)
	if err != nil {
		return nil, 0, err
	}
	events, err := s.repo.List(filter)
	if err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

func (s *HistoryService) ListDistinctShows() ([]model.ShowOption, error) {
	return s.repo.ListDistinctShows()
}

func (s *HistoryService) Prune(maxRows int, maxAge time.Duration) error {
	if maxAge > 0 {
		cutoff := s.nowFn().Add(-maxAge).Unix()
		if _, err := s.repo.PruneOlderThan(cutoff); err != nil {
			return err
		}
	}
	if maxRows > 0 {
		if _, err := s.repo.PruneExceedingLimit(maxRows); err != nil {
			return err
		}
	}
	return nil
}
