package filter

import (
	"fmt"
	"strings"
)

// SeasonMapping maps a TVMaze season/episode range to how releases name and number it
// (e.g. TVMaze S02E13-24 -> Release Season 2, Part 2, starting at episode 1; or
// TVMaze S02E01-13 -> Release Season 1, Part 2, starting at episode 1).
type SeasonMapping struct {
	TVMazeSeason        int    `json:"tvmaze_season"`
	StartEpisode        int    `json:"start_episode"`
	EndEpisode          int    `json:"end_episode"`
	ReleaseSeason       int    `json:"release_season"`
	ReleasePart         int    `json:"release_part"`
	ReleaseStartEpisode int    `json:"release_start_episode"`
	SearchPattern       string `json:"search_pattern"`
}

func (m SeasonMapping) EffectiveStartEpisode() int {
	if m.StartEpisode <= 0 {
		return 1
	}
	return m.StartEpisode
}

func (m SeasonMapping) EffectiveReleaseSeason() int {
	if m.ReleaseSeason <= 0 {
		return m.TVMazeSeason
	}
	return m.ReleaseSeason
}

func (m SeasonMapping) EffectiveReleaseStartEpisode() int {
	if m.ReleaseStartEpisode <= 0 {
		return m.EffectiveStartEpisode()
	}
	return m.ReleaseStartEpisode
}

// EpisodeOffset returns the delta to add to a TVMaze episode number to obtain the release episode number.
// Example: TVMaze start=13, Release start=1 => offset = -12 (TVMaze ep 21 -> release ep 9).
func (m SeasonMapping) EpisodeOffset() int {
	return m.EffectiveReleaseStartEpisode() - m.EffectiveStartEpisode()
}

// ReleaseEpisodeRange returns the inclusive [start, end] release episode range covered by this mapping.
// end == 0 means open-ended (no upper bound).
func (m SeasonMapping) ReleaseEpisodeRange() (int, int) {
	start := m.EffectiveReleaseStartEpisode()
	if m.EndEpisode <= 0 {
		return start, 0
	}
	end := m.EndEpisode + m.EpisodeOffset()
	if end < start {
		end = start
	}
	return start, end
}

// MatchesTVMazeEpisode reports whether this mapping governs the given TVMaze (season, episode).
func (m SeasonMapping) MatchesTVMazeEpisode(season, episode int) bool {
	if m.TVMazeSeason <= 0 || season != m.TVMazeSeason || episode <= 0 {
		return false
	}
	if episode < m.EffectiveStartEpisode() {
		return false
	}
	if m.EndEpisode > 0 && episode > m.EndEpisode {
		return false
	}
	return true
}

// MapEpisodeToRelease translates a TVMaze episode number covered by this mapping
// into the expected release (season, part, episode).
func (m SeasonMapping) MapEpisodeToRelease(tvmazeEpisode int) (releaseSeason, releasePart, releaseEpisode int) {
	return m.EffectiveReleaseSeason(), m.ReleasePart, tvmazeEpisode + m.EpisodeOffset()
}

// Normalize returns a copy with default values filled in and whitespace trimmed.
func (m SeasonMapping) Normalize() SeasonMapping {
	out := m
	if out.StartEpisode <= 0 {
		out.StartEpisode = 1
	}
	if out.EndEpisode < 0 {
		out.EndEpisode = 0
	}
	if out.ReleaseSeason < 0 {
		out.ReleaseSeason = 0
	}
	if out.ReleasePart < 0 {
		out.ReleasePart = 0
	}
	if out.ReleaseStartEpisode < 0 {
		out.ReleaseStartEpisode = 0
	}
	out.SearchPattern = strings.TrimSpace(out.SearchPattern)
	return out
}

// ValidateSeasonMappings checks a show's season mappings for invalid values, bad search patterns,
// overlapping TVMaze ranges, and conflicting release target ranges.
func ValidateSeasonMappings(mappings []SeasonMapping) error {
	normalized := make([]SeasonMapping, len(mappings))
	sampleCtx := Context{
		Show:    "show",
		Aliases: []string{"show"},
		Season:  2,
		Part:    2,
		Episode: 1,
	}

	for i, raw := range mappings {
		m := raw.Normalize()
		if m.TVMazeSeason <= 0 {
			return fmt.Errorf("mapping #%d: tvmaze_season must be >= 1", i+1)
		}
		if raw.StartEpisode < 0 {
			return fmt.Errorf("mapping #%d: start_episode must be >= 0", i+1)
		}
		if raw.EndEpisode < 0 {
			return fmt.Errorf("mapping #%d: end_episode must be >= 0", i+1)
		}
		if m.EndEpisode > 0 && m.EndEpisode < m.EffectiveStartEpisode() {
			return fmt.Errorf("mapping #%d: end_episode (%d) cannot be less than start_episode (%d)", i+1, m.EndEpisode, m.EffectiveStartEpisode())
		}
		if raw.ReleaseSeason < 0 {
			return fmt.Errorf("mapping #%d: release_season must be >= 0", i+1)
		}
		if raw.ReleasePart < 0 {
			return fmt.Errorf("mapping #%d: release_part must be >= 0", i+1)
		}
		if raw.ReleaseStartEpisode < 0 {
			return fmt.Errorf("mapping #%d: release_start_episode must be >= 0", i+1)
		}
		if m.SearchPattern != "" {
			if _, err := ExpandQuery(m.SearchPattern, sampleCtx, "show"); err != nil {
				return fmt.Errorf("mapping #%d: invalid search_pattern: %w", i+1, err)
			}
		}
		normalized[i] = m
	}

	for i := 0; i < len(normalized); i++ {
		a := normalized[i]
		for j := i + 1; j < len(normalized); j++ {
			b := normalized[j]

			// Check overlapping TVMaze ranges in the same TVMaze season.
			if a.TVMazeSeason == b.TVMazeSeason && rangesOverlap(a.EffectiveStartEpisode(), a.EndEpisode, b.EffectiveStartEpisode(), b.EndEpisode) {
				return fmt.Errorf("mappings #%d and #%d have overlapping TVMaze episode ranges in season %d", i+1, j+1, a.TVMazeSeason)
			}

			// Check conflicting release targets (same release season + part + overlapping release episode range).
			if a.EffectiveReleaseSeason() == b.EffectiveReleaseSeason() && a.ReleasePart == b.ReleasePart {
				aStart, aEnd := a.ReleaseEpisodeRange()
				bStart, bEnd := b.ReleaseEpisodeRange()
				if rangesOverlap(aStart, aEnd, bStart, bEnd) {
					return fmt.Errorf("mappings #%d and #%d target overlapping release episodes in season %d part %d", i+1, j+1, a.EffectiveReleaseSeason(), a.ReleasePart)
				}
			}
		}
	}

	return nil
}

func rangesOverlap(startA, endA, startB, endB int) bool {
	if endA > 0 && endA < startB {
		return false
	}
	if endB > 0 && endB < startA {
		return false
	}
	return true
}

// FindMappingForEpisode returns the first mapping covering the given TVMaze (season, episode).
func FindMappingForEpisode(mappings []SeasonMapping, tvmazeSeason, tvmazeEpisode int) (SeasonMapping, bool) {
	for _, m := range mappings {
		if m.MatchesTVMazeEpisode(tvmazeSeason, tvmazeEpisode) {
			return m, true
		}
	}
	return SeasonMapping{}, false
}

func hasExplicitPartRule(mappings []SeasonMapping, releaseSeason, part int) bool {
	for _, m := range mappings {
		if m.EffectiveReleaseSeason() == releaseSeason && m.ReleasePart == part {
			return true
		}
	}
	return false
}

func mappingMatchesReleasePart(mappings []SeasonMapping, m SeasonMapping, releasePart int) bool {
	if m.ReleasePart > 0 {
		return releasePart == m.ReleasePart
	}
	if releasePart == 0 {
		return true
	}
	if releasePart == 1 {
		return !hasExplicitPartRule(mappings, m.EffectiveReleaseSeason(), 1)
	}
	return false
}

// MapReleaseToEpisode translates a parsed release (season, part, episode) back to its
// TVMaze (season, episode) if any configured mapping claims it.
func MapReleaseToEpisode(mappings []SeasonMapping, releaseSeason, releasePart, releaseEpisode int) (tvmazeSeason, tvmazeEpisode int, ok bool) {
	if len(mappings) == 0 || releaseSeason <= 0 || releaseEpisode <= 0 {
		return 0, 0, false
	}

	// Pass 1: exact part match (handles both ReleasePart == releasePart > 0 and both == 0).
	for _, m := range mappings {
		if m.EffectiveReleaseSeason() != releaseSeason || m.ReleasePart != releasePart {
			continue
		}
		relStart, relEnd := m.ReleaseEpisodeRange()
		if releaseEpisode >= relStart && (relEnd <= 0 || releaseEpisode <= relEnd) {
			return m.TVMazeSeason, releaseEpisode - m.EpisodeOffset(), true
		}
	}

	// Pass 2: releasePart == 1 can fall back to a ReleasePart == 0 rule if no explicit Part 1 rule exists.
	if releasePart == 1 && !hasExplicitPartRule(mappings, releaseSeason, 1) {
		for _, m := range mappings {
			if m.EffectiveReleaseSeason() != releaseSeason || m.ReleasePart != 0 {
				continue
			}
			relStart, relEnd := m.ReleaseEpisodeRange()
			if releaseEpisode >= relStart && (relEnd <= 0 || releaseEpisode <= relEnd) {
				return m.TVMazeSeason, releaseEpisode - m.EpisodeOffset(), true
			}
		}
	}

	return 0, 0, false
}

// MapBatchToEpisodes translates a batch release's (releaseSeason, releasePart, startEp, endEp)
// into TVMaze (tvmazeSeason, mappedStartEp, mappedEndEp) when a mapping matches.
func MapBatchToEpisodes(mappings []SeasonMapping, releaseSeason, releasePart, startEp, endEp int) (tvmazeSeason, mappedStart, mappedEnd int, ok bool) {
	if len(mappings) == 0 {
		return 0, 0, 0, false
	}
	effRelSeason := releaseSeason
	if effRelSeason <= 0 {
		effRelSeason = 1
	}

	// First try exact match on releaseSeason + releasePart.
	for _, m := range mappings {
		if m.EffectiveReleaseSeason() != effRelSeason {
			continue
		}
		if releasePart > 0 {
			if m.ReleasePart != releasePart {
				continue
			}
		} else {
			if m.ReleasePart > 0 {
				continue
			}
		}

		// Explicit episode range in batch (e.g. "2nd Season Part 2 [01-12]")
		if startEp > 0 && endEp >= startEp {
			relStart, relEnd := m.ReleaseEpisodeRange()
			if rangesOverlap(startEp, endEp, relStart, relEnd) {
				s := startEp
				if s < relStart {
					s = relStart
				}
				e := endEp
				if relEnd > 0 && e > relEnd {
					e = relEnd
				}
				return m.TVMazeSeason, s - m.EpisodeOffset(), e - m.EpisodeOffset(), true
			}
			continue
		}

		// Standalone pack without explicit episode numbers (e.g. "2nd Season Part 2 [1080p]")
		if startEp == 0 && endEp == 0 && releasePart > 0 {
			return m.TVMazeSeason, m.EffectiveStartEpisode(), m.EndEpisode, true
		}
	}

	return 0, 0, 0, false
}

// isReleaseClaimedByOtherMapping reports whether a release's (releaseSeason, releasePart, epStart..epEnd)
// is claimed by any mapping for a DIFFERENT TVMaze (targetSeason, targetEpisode).
func isReleaseClaimedByOtherMapping(
	mappings []SeasonMapping,
	targetSeason, targetEpisode int,
	releaseSeason, releasePart, epStart, epEnd int,
) bool {
	if len(mappings) == 0 {
		return false
	}
	if epEnd <= 0 {
		epEnd = epStart
	}

	for _, m := range mappings {
		if m.EffectiveReleaseSeason() != releaseSeason {
			continue
		}
		if !mappingMatchesReleasePart(mappings, m, releasePart) {
			continue
		}

		relStart, relEnd := m.ReleaseEpisodeRange()
		if !rangesOverlap(epStart, epEnd, relStart, relEnd) {
			continue
		}

		// Compute the TVMaze episode range that this mapping assigns to the release.
		overlapStart := epStart
		if overlapStart < relStart {
			overlapStart = relStart
		}
		overlapEnd := epEnd
		if relEnd > 0 && overlapEnd > relEnd {
			overlapEnd = relEnd
		}
		mappedStart := overlapStart - m.EpisodeOffset()
		mappedEnd := overlapEnd - m.EpisodeOffset()

		// If the mapping assigns this release to the target episode itself, it's NOT claimed by *another* episode.
		if m.TVMazeSeason == targetSeason && targetEpisode >= mappedStart && targetEpisode <= mappedEnd {
			continue
		}

		return true
	}

	return false
}
