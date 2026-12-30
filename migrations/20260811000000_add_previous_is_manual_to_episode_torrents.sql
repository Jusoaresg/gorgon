-- +goose Up
-- +goose StatementBegin

ALTER TABLE episode_torrents ADD COLUMN previous_is_manual INTEGER NOT NULL DEFAULT 0;

-- Recover the mark for upgrades already in progress. Magnets and orphan imports are
-- known by their indexer, interactive picks by their last snatch in the history.
UPDATE episode_torrents
SET previous_is_manual = 1
WHERE previous_hash != ''
  AND (
	previous_indexer IN ('manual', 'Magnet')
	OR COALESCE((
		SELECT CASE WHEN json_valid(e.details) THEN json_extract(e.details, '$.manual') END
		FROM activity_events e
		WHERE e.episode_id = episode_torrents.episode_id
		  AND e.event_type = 'snatched'
		  AND e.torrent_hash = episode_torrents.previous_hash COLLATE NOCASE
		ORDER BY e.id DESC
		LIMIT 1
	), 0) = 1
  );

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE episode_torrents DROP COLUMN previous_is_manual;

-- +goose StatementEnd
