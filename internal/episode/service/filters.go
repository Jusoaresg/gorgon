package service

import (
	"log/slog"
	"sort"
	"strings"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/prowlarr/schema"
	"github.com/jusoaresg/gorgon/internal/episode/model"
	"github.com/jusoaresg/gorgon/internal/filter"
	"github.com/jusoaresg/gorgon/utils"
)

var tokenBracketReplacer = strings.NewReplacer("[", " ", "]", " ", "(", " ", ")", " ")

func normalizeForTokenMatch(s string) string {
	norm := utils.NormalizeTitle(s)
	return strings.Join(strings.Fields(tokenBracketReplacer.Replace(norm)), " ")
}

// MatchShowTitle checks whether the release name contains the canonical show title or any configured alias on word boundaries.
func MatchShowTitle(release string, ctx filter.Context) bool {
	names := ctx.AllNames()
	if len(names) == 0 {
		return true
	}

	paddedRelease := " " + normalizeForTokenMatch(release) + " "
	if strings.TrimSpace(paddedRelease) == "" {
		return false
	}

	for _, candidate := range names {
		normCandidate := normalizeForTokenMatch(candidate)
		if normCandidate == "" {
			continue
		}
		if strings.Contains(paddedRelease, " "+normCandidate+" ") {
			return true
		}
	}
	return false
}

type ScoredResponse struct {
	Response schema.SearchResponse
	Score    int
}

type EvaluatedResult struct {
	schema.SearchResponse
	EpisodeMatched  bool
	PassedFilter    bool
	Blacklisted     bool
	IsBatch         bool
	BatchSeason     int
	BatchStartEp    int
	BatchEndEp      int
	Score           int
	RejectionReason string
	Metadata        filter.ReleaseMetadata
	BatchCoverage
}

// CheckBlacklisted checks whether a release matches any active entry in ctx.Blacklist by InfoHash or normalized title.
func CheckBlacklisted(response schema.SearchResponse, ctx filter.Context) (bool, string) {
	if len(ctx.Blacklist) == 0 {
		return false, ""
	}

	respHash := strings.TrimSpace(response.InfoHash)
	normTitle := utils.NormalizeTitle(releaseName(response))

	for _, bl := range ctx.Blacklist {
		if respHash != "" && bl.InfoHash != "" && strings.EqualFold(respHash, strings.TrimSpace(bl.InfoHash)) {
			reason := bl.Reason
			if reason == "" {
				reason = "blacklisted release"
			}
			return true, reason
		}
		if normTitle != "" && bl.ReleaseTitle != "" && normTitle == utils.NormalizeTitle(bl.ReleaseTitle) {
			reason := bl.Reason
			if reason == "" {
				reason = "blacklisted release"
			}
			return true, reason
		}
	}

	return false, ""
}

// RejectionSummary captures why a search produced no downloadable release.
type RejectionSummary struct {
	TotalReleases     int
	RejectedBlacklist int
	RejectedMismatch  int
	RejectedFilter    int
	RejectedSeeders   int
}

func SummarizeRejections(responses []schema.SearchResponse, profile *filter.Profile, ctx filter.Context) RejectionSummary {
	summary := RejectionSummary{TotalReleases: len(responses)}
	for _, response := range responses {
		name := releaseName(response)
		if blacklisted, _ := CheckBlacklisted(response, ctx); blacklisted {
			summary.RejectedBlacklist++
			continue
		}
		if !MatchShowTitle(name, ctx) || !filter.MatchEpisodeWithMappings(name, ctx.Season, ctx.Episode, ctx.ShowType, ctx.SeasonMappings) {
			summary.RejectedMismatch++
			continue
		}
		result := filter.Evaluate(profile, ctx, name)
		if !result.Passed {
			summary.RejectedFilter++
			continue
		}
		if response.Seeders <= 0 {
			summary.RejectedSeeders++
		}
	}
	return summary
}

// FilterAndScoreResponses applies episode matching and the profile gates to every response,
// sorting candidates by intrinsic quality with swarm health (seeders) used for tie-breaking.
func FilterAndScoreResponses(responses []schema.SearchResponse, profile *filter.Profile, ctx filter.Context) []schema.SearchResponse {
	logger := config.GetLogger()

	var scored []ScoredResponse
	for _, response := range responses {
		name := releaseName(response)
		if blacklisted, reason := CheckBlacklisted(response, ctx); blacklisted {
			logger.Debug(
				"Release rejected by blacklist",
				slog.String("filename", name),
				slog.String("info_hash", response.InfoHash),
				slog.String("reason", reason),
			)
			continue
		}

		if !MatchShowTitle(name, ctx) || !filter.MatchEpisodeWithMappings(name, ctx.Season, ctx.Episode, ctx.ShowType, ctx.SeasonMappings) {
			logger.Debug(
				"Release rejected by show or episode mismatch",
				slog.String("filename", name),
				slog.Int("season", ctx.Season),
				slog.Int("episode", ctx.Episode),
				slog.String("show_type", ctx.ShowType),
			)
			continue
		}

		result := filter.Evaluate(profile, ctx, name)
		if !result.Passed {
			logger.Debug(
				"Release rejected by filter",
				slog.String("filename", name),
				slog.String("reason", result.RejectedReason),
			)
			continue
		}

		// Rank order considers preferred pattern score + resolution + swarm health bonus
		rankScore := result.PreferredScore + getQualityScore(response) + getHealthScore(response)

		scored = append(scored, ScoredResponse{
			Response: response,
			Score:    rankScore,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		return scored[i].Score > scored[j].Score
	})

	filtered := make([]schema.SearchResponse, 0, len(scored))
	for _, s := range scored {
		filtered = append(filtered, s.Response)
	}
	return filtered
}

// IsGoodResponse reports whether a response cleared episode match and profile gates and
// achieved a high quality score to halt secondary alias queries.
func IsGoodResponse(response schema.SearchResponse, profile *filter.Profile, ctx filter.Context) bool {
	const goodScore = 60
	name := releaseName(response)

	if blacklisted, _ := CheckBlacklisted(response, ctx); blacklisted {
		return false
	}

	if !MatchShowTitle(name, ctx) || !filter.MatchEpisodeWithMappings(name, ctx.Season, ctx.Episode, ctx.ShowType, ctx.SeasonMappings) {
		return false
	}

	result := filter.Evaluate(profile, ctx, name)
	if !result.Passed {
		return false
	}

	return result.PreferredScore+getQualityScore(response)+getHealthScore(response) >= goodScore
}

// EvaluateResponse computes episode matching, filter profile compliance, release metadata, and canonical score for a single release.
func EvaluateResponse(response schema.SearchResponse, profile *filter.Profile, ctx filter.Context) EvaluatedResult {
	name := releaseName(response)
	epMatch := MatchShowTitle(name, ctx) && filter.MatchEpisodeWithMappings(name, ctx.Season, ctx.Episode, ctx.ShowType, ctx.SeasonMappings)
	eval := filter.Evaluate(profile, ctx, name)
	score := CalculateScore(response, profile, ctx)
	meta := filter.ParseReleaseMetadata(name)
	isBatch, batchSeason, batchStartEp, batchEndEp := filter.IsBatchRelease(name)
	if isBatch {
		if _, batchPart := filter.ExtractExplicitPart(name); batchPart > 0 || len(ctx.SeasonMappings) > 0 {
			if mappedS, mappedStart, mappedEnd, mapped := filter.MapBatchToEpisodes(ctx.SeasonMappings, batchSeason, batchPart, batchStartEp, batchEndEp); mapped {
				batchSeason = mappedS
				batchStartEp = mappedStart
				batchEndEp = mappedEnd
			}
		}
	}

	item := EvaluatedResult{
		SearchResponse: response,
		EpisodeMatched: epMatch,
		IsBatch:        isBatch,
		BatchSeason:    batchSeason,
		BatchStartEp:   batchStartEp,
		BatchEndEp:     batchEndEp,
		Score:          score,
		Metadata:       meta,
	}
	item.applyBatchCoverage(name, ctx.SeasonMappings)

	if !epMatch {
		item.PassedFilter = false
		item.RejectionReason = "Episode mismatch"
	} else if blacklisted, reason := CheckBlacklisted(response, ctx); blacklisted {
		item.PassedFilter = false
		item.Blacklisted = true
		item.RejectionReason = "Blacklisted (" + reason + ")"
	} else if !eval.Passed {
		item.PassedFilter = false
		item.RejectionReason = eval.RejectedReason
	} else {
		item.PassedFilter = true
	}

	return item
}

// EvaluateAndSortResponses evaluates all candidate responses and sorts them:
// passed first, then episode matched, then by canonical score descending, and seeders as tie-breaker.
func EvaluateAndSortResponses(responses []schema.SearchResponse, profile *filter.Profile, ctx filter.Context) []EvaluatedResult {
	evaluated := make([]EvaluatedResult, 0, len(responses))
	for _, r := range responses {
		evaluated = append(evaluated, EvaluateResponse(r, profile, ctx))
	}

	sort.Slice(evaluated, func(i, j int) bool {
		if evaluated[i].PassedFilter != evaluated[j].PassedFilter {
			return evaluated[i].PassedFilter
		}
		if evaluated[i].EpisodeMatched != evaluated[j].EpisodeMatched {
			return evaluated[i].EpisodeMatched
		}
		if evaluated[i].Score != evaluated[j].Score {
			return evaluated[i].Score > evaluated[j].Score
		}
		return evaluated[i].Seeders > evaluated[j].Seeders
	})

	return evaluated
}

// CalculateScore computes the canonical intrinsic release quality score (preferred tags + resolution).
// Swarm health is intentionally excluded so ephemeral seed counts do not pollute cutoff thresholds.
func CalculateScore(response schema.SearchResponse, profile *filter.Profile, ctx filter.Context) int {
	name := releaseName(response)
	result := filter.Evaluate(profile, ctx, name)
	return result.PreferredScore + getQualityScore(response)
}

// ShouldUpgrade determines whether a candidate release qualifies as an upgrade over an existing episode.
func ShouldUpgrade(tracking string, profile *filter.Profile, currentScore, candidateScore int) bool {
	isExisting := tracking == model.TrackingDownloaded || tracking == model.TrackingSnatched
	if !isExisting {
		return false
	}
	if profile == nil || profile.UpgradeUntilScore <= 0 {
		return false
	}
	if currentScore >= profile.UpgradeUntilScore {
		return false
	}
	return candidateScore > currentScore
}
