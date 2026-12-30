package service

import (
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	episodeEvents "github.com/jusoaresg/gorgon/internal/episode/events"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	episodeRepository "github.com/jusoaresg/gorgon/internal/episode/repository"
	episodeTorrentRepository "github.com/jusoaresg/gorgon/internal/episode_torrent/repository"
	filterService "github.com/jusoaresg/gorgon/internal/filter/service"
	historyModel "github.com/jusoaresg/gorgon/internal/history/model"
	historyService "github.com/jusoaresg/gorgon/internal/history/service"
	"github.com/jusoaresg/gorgon/internal/logging"
	showModel "github.com/jusoaresg/gorgon/internal/show/model"
	showRepository "github.com/jusoaresg/gorgon/internal/show/repository"
	"github.com/jusoaresg/gorgon/pkg/concurrency"
)

const (
	SearchResultSnatched         = "snatched"
	SearchResultNoResults        = "noResults"
	SearchResultNotAired         = "notAired"
	SearchResultError            = "error"
	SearchResultManualPick       = "manualPick"
	maxConcurrentEpisodeSearches = 4
)

type EpisodeSearchInterface interface {
	ProcessSingleEpisode(episodeID int) error
	ProcessSeasonEpisodes(seasonID int)
	ProcessEpisodeReleases(episode model.Episode, show showModel.Show, responses []schema.SearchResponse, emitEvents bool) (bool, error)
}

type EpisodeSearchService struct {
	db          *sqlx.DB
	logger      *slog.Logger
	Searcher    EpisodeSearcherInterface
	Downloader  EpisodeDownloaderInterface
	EpisodeRepo episodeRepository.EpisodeRepositoryInterface
	ShowRepo    showRepository.ShowRepositoryInterface
}

func NewEpisodeSearchService(
	db *sqlx.DB,
	logger *slog.Logger,
	searcher EpisodeSearcherInterface,
	downloader EpisodeDownloaderInterface,
	episodeRepo episodeRepository.EpisodeRepositoryInterface,
	showRepo showRepository.ShowRepositoryInterface,
) *EpisodeSearchService {
	return &EpisodeSearchService{
		db:          db,
		logger:      logger,
		Searcher:    searcher,
		Downloader:  downloader,
		EpisodeRepo: episodeRepo,
		ShowRepo:    showRepo,
	}
}

func (s *EpisodeSearchService) ProcessSingleEpisode(episodeID int) error {
	episode, err := s.EpisodeRepo.GetByID(int64(episodeID))
	if err != nil {
		s.emitSearchFinished(model.Episode{}, showModel.Show{}, SearchResultError, err.Error())
		return err
	}

	if aired := episode.HasAired(); !aired {
		s.logger.Info(
			"Episode has not aired yet",
			slog.Int64("episode_id", episode.ID),
			slog.Int64("show_id", episode.ShowID),
		)
		s.emitSearchFinished(episode, showModel.Show{}, SearchResultNotAired, "")
		return nil
	}

	show, err := s.ShowRepo.GetById(int64(episode.ShowID))
	if err != nil {
		s.emitSearchFinished(episode, showModel.Show{}, SearchResultError, err.Error())
		return err
	}

	if manual, err := s.hasManualPick(episode); err != nil {
		s.emitSearchFinished(episode, show, SearchResultError, err.Error())
		return err
	} else if manual {
		s.reportManualPick(episode, show, true)
		return nil
	}

	traceID := logging.NewTraceID("search")
	searchLogger := s.logger.With(
		slog.String("component", "search"),
		slog.String("trace_id", traceID),
		slog.Int64("show_id", show.ID),
		slog.Int64("episode_id", episode.ID),
	)

	_ = s.EpisodeRepo.UpdateLastSearchedAt(episode.ID, time.Now().Unix())

	searchLogger.Info(
		"Searching if episode is available",
		slog.String("show_name", show.Name),
		slog.Int("episode", episode.Number),
		slog.String("episode_name", episode.Name),
		slog.String("tracking", string(episode.Tracking)),
	)

	evaluated, err := s.Searcher.SearchEpisodeAliases(episode, show, s.db, SearchOptions{
		SkipCooldown: false,
		StopOnGood:   true,
	})
	if err != nil {
		searchLogger.Error("Episode search failed", slog.String("error", err.Error()))
		s.emitSearchFinished(episode, show, SearchResultError, err.Error())
		return err
	}

	if len(evaluated) == 0 {
		searchLogger.Info("No available episode found", slog.String("show", show.Name), slog.Int("episode", episode.Number))
		s.emitSearchFinished(episode, show, SearchResultNoResults, "")
		return nil
	}

	responses := make([]schema.SearchResponse, 0, len(evaluated))
	for _, item := range evaluated {
		responses = append(responses, item.SearchResponse)
	}

	_, err = s.ProcessEpisodeReleases(episode, show, responses, true)
	return err
}

// hasManualPick reports whether the episode's current release was chosen by the user.
// Automatic searches must not replace it.
func (s *EpisodeSearchService) hasManualPick(episode model.Episode) (bool, error) {
	if s.db == nil || (episode.Tracking != model.TrackingDownloaded && episode.Tracking != model.TrackingSnatched) {
		return false, nil
	}
	torrent, err := episodeTorrentRepository.NewEpisodeTorrentRepository(s.db).GetByEpisodeID(episode.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return torrent.IsManual, err
}

func (s *EpisodeSearchService) reportManualPick(episode model.Episode, show showModel.Show, emitEvents bool) {
	s.logger.Debug("Keeping the release picked by the user, automatic search skipped",
		slog.Int64("episode_id", episode.ID),
		slog.Int64("show_id", episode.ShowID),
	)
	if emitEvents {
		s.emitSearchFinished(episode, show, SearchResultManualPick, "Kept the release you picked")
	}
}

// ProcessEpisodeReleases is the unified pipeline for evaluating candidate releases against a show's filter profile,
// scoring them, checking upgrade cutoffs, and triggering either a fresh download or an upgrade.
func (s *EpisodeSearchService) ProcessEpisodeReleases(episode model.Episode, show showModel.Show, responses []schema.SearchResponse, emitEvents bool) (bool, error) {
	if episode.ID > 0 {
		unlock := concurrency.LockEpisode(episode.ID)
		defer unlock()
		if s.EpisodeRepo != nil {
			if latest, err := s.EpisodeRepo.GetByID(episode.ID); err == nil {
				episode.Tracking = latest.Tracking
			}
		}
	}

	// Checked under the lock: the user may have picked a release while the search was running.
	if manual, err := s.hasManualPick(episode); err != nil {
		if emitEvents {
			s.emitSearchFinished(episode, show, SearchResultError, err.Error())
		}
		return false, err
	} else if manual {
		s.reportManualPick(episode, show, emitEvents)
		return false, nil
	}

	settings, err := filterService.ResolveSettings(s.db, show.ID)
	if err != nil {
		if emitEvents {
			s.emitSearchFinished(episode, show, SearchResultError, err.Error())
		}
		return false, err
	}

	profile, err := filterService.ResolveProfile(s.db, settings)
	if err != nil {
		if emitEvents {
			s.emitSearchFinished(episode, show, SearchResultError, err.Error())
		}
		return false, err
	}

	ctx, err := filterService.BuildContext(s.db, show, episode.Season, episode.Number, settings)
	if err != nil {
		if emitEvents {
			s.emitSearchFinished(episode, show, SearchResultError, err.Error())
		}
		return false, err
	}

	filtered := FilterAndScoreResponses(responses, profile, ctx)
	if len(filtered) == 0 {
		summary := SummarizeRejections(responses, profile, ctx)
		if s.db != nil && episode.ID > 0 {
			histSvc := historyService.NewHistoryService(s.db, s.logger)
			_, _ = histSvc.Record(historyModel.ActivityEvent{
				EventType:     historyModel.EventSearchAttempt,
				ShowID:        show.ID,
				EpisodeID:     episode.ID,
				ShowName:      show.Name,
				Season:        episode.Season,
				EpisodeNumber: episode.Number,
			}, historyModel.EventDetails{
				TotalReleases:     summary.TotalReleases,
				RejectedFilter:    summary.RejectedFilter,
				RejectedBlacklist: summary.RejectedBlacklist,
				RejectedMismatch:  summary.RejectedMismatch,
				RejectedSeeders:   summary.RejectedSeeders,
			})
		}
		s.logger.Debug(
			"No matching releases after filtering",
			slog.Int64("episode_id", episode.ID),
			slog.Int64("show_id", episode.ShowID),
		)
		if emitEvents {
			s.emitSearchFinished(episode, show, SearchResultNoResults, "")
		}
		return false, nil
	}

	best := filtered[0]
	score := CalculateScore(best, profile, ctx)

	// Handle upgrades for episodes already snatched or downloaded
	if episode.Tracking == model.TrackingDownloaded || episode.Tracking == model.TrackingSnatched {
		epTorrentRepo := episodeTorrentRepository.NewEpisodeTorrentRepository(s.db)
		existingTorrent, err := epTorrentRepo.GetByEpisodeID(episode.ID)
		existingScore := 0
		if err == nil {
			if existingTorrent.Hash != "" && strings.EqualFold(best.InfoHash, existingTorrent.Hash) {
				s.logger.Debug("Candidate release matches existing torrent hash, skipping upgrade",
					slog.Int64("episode_id", episode.ID),
					slog.String("hash", existingTorrent.Hash),
				)
				if emitEvents {
					s.emitSearchFinished(episode, show, SearchResultNoResults, "Already using this release")
				}
				return false, nil
			}
			existingScore = existingTorrent.Score
		}

		if !ShouldUpgrade(episode.Tracking, profile, existingScore, score) {
			s.logger.Debug("Candidate release does not qualify for upgrade",
				slog.Int64("episode_id", episode.ID),
				slog.Int("existing_score", existingScore),
				slog.Int("candidate_score", score),
			)
			if emitEvents {
				s.emitSearchFinished(episode, show, SearchResultNoResults, "Already downloaded with sufficient quality")
			}
			return false, nil
		}

		s.logger.Info("Triggering release upgrade",
			slog.Int64("episode_id", episode.ID),
			slog.Int64("show_id", episode.ShowID),
			slog.Int("old_score", existingScore),
			slog.Int("new_score", score),
			slog.Int("cutoff", profile.UpgradeUntilScore),
			slog.String("new_release", best.Title),
		)

		cutoff := 0
		if profile != nil {
			cutoff = profile.UpgradeUntilScore
		}
		upgradeInfo := UpgradeInfo{
			OldScore:       existingScore,
			NewScore:       score,
			CutoffScore:    cutoff,
			OldReleaseName: existingTorrent.Title,
		}
		if err := s.Downloader.UpgradeEpisode(episode, best, score, upgradeInfo); err != nil {
			if emitEvents {
				s.emitSearchFinished(episode, show, SearchResultError, err.Error())
			}
			return false, err
		}
		if emitEvents {
			s.emitSearchFinished(episode, show, SearchResultSnatched, "")
		}
		return true, nil
	}

	// Standard download for wanted or missing episodes
	s.logger.Info(
		"Downloading episode",
		slog.String("title", best.Title),
		slog.Int64("show_id", episode.ShowID),
		slog.Int64("episode_id", episode.ID),
		slog.Int("score", score),
	)
	if err := s.Downloader.DownloadEpisode(episode, best, score); err != nil {
		if emitEvents {
			s.emitSearchFinished(episode, show, SearchResultError, err.Error())
		}
		return false, err
	}
	if emitEvents {
		s.emitSearchFinished(episode, show, SearchResultSnatched, "")
	}
	return true, nil
}

func (s *EpisodeSearchService) emitSearchFinished(episode model.Episode, show showModel.Show, result, message string) {
	episodeEvents.EmitEpisodeSearchFinishedEvent(episode.ID, episode.Season, episode.Number, episode.Name, show.Name, result, message)
}

func (s *EpisodeSearchService) ProcessShowWantedEpisodes(showID int) {
	go func() {
		allEpisodes, err := s.EpisodeRepo.ListByShowID(int64(showID))
		if err != nil {
			return
		}

		var episodes []model.Episode
		for _, episode := range allEpisodes {
			if episode.Tracking == model.TrackingMissing ||
				episode.Tracking == model.TrackingWanted {
				episodes = append(episodes, episode)
			}
		}
		if len(episodes) <= 0 {
			return
		}

		show, err := s.ShowRepo.GetById(int64(showID))
		if err != nil {
			return
		}

		var notAiredYet []model.Episode

		sem := make(chan struct{}, maxConcurrentEpisodeSearches)
		var wg sync.WaitGroup
		for _, episode := range episodes {
			ep := episode

			if aired := ep.HasAired(); !aired {
				notAiredYet = append(notAiredYet, episode)
				continue
			}

			sem <- struct{}{}
			wg.Go(func() {
				defer func() { <-sem }()
				if err := s.ProcessSingleEpisode(int(ep.ID)); err != nil {
					s.logger.Error(
						"Error processing episode",
						slog.Int64("episode_id", ep.ID),
						slog.Any("err", err),
					)
					return
				}
			})

		}
		wg.Wait()

		s.logger.Info(
			"Episodes not aired yet",
			slog.Any("episode_id", notAiredYet),
			slog.Int64("show_id", show.ID),
		)
	}()
}

func (s *EpisodeSearchService) ProcessSeasonEpisodes(seasonID int) {
	go func() {
		allEpisodes, err := s.EpisodeRepo.ListBySeasonID(seasonID)
		if err != nil {
			return
		}

		sem := make(chan struct{}, maxConcurrentEpisodeSearches)
		var wg sync.WaitGroup
		for _, episode := range allEpisodes {
			ep := episode

			if ep.Tracking == model.TrackingSkipped {
				continue
			}

			if aired := ep.HasAired(); !aired {
				continue
			}

			sem <- struct{}{}
			wg.Go(func() {
				defer func() { <-sem }()
				if err := s.ProcessSingleEpisode(int(ep.ID)); err != nil {
					s.logger.Error(
						"Error processing episode",
						slog.Int64("episode_id", ep.ID),
						slog.Any("err", err),
					)
					return
				}
			})
		}
		wg.Wait()
	}()
}
