-- +goose Up
-- +goose StatementBegin

CREATE TABLE activity_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	event_type TEXT NOT NULL,
	show_id INTEGER NOT NULL DEFAULT 0,
	episode_id INTEGER NOT NULL DEFAULT 0,
	show_name TEXT NOT NULL DEFAULT '',
	season INTEGER NOT NULL DEFAULT 0,
	episode_number INTEGER NOT NULL DEFAULT 0,
	release_title TEXT NOT NULL DEFAULT '',
	torrent_hash TEXT NOT NULL DEFAULT '',
	indexer TEXT NOT NULL DEFAULT '',
	details TEXT NOT NULL DEFAULT '{}',
	occurrences INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL DEFAULT (unixepoch()),
	last_occurred_at INTEGER NOT NULL DEFAULT (unixepoch())
);

CREATE INDEX idx_activity_events_last_occurred_at ON activity_events(last_occurred_at DESC, id DESC);
CREATE INDEX idx_activity_events_created_at ON activity_events(created_at DESC, id DESC);
CREATE INDEX idx_activity_events_event_type ON activity_events(event_type);
CREATE INDEX idx_activity_events_show_id ON activity_events(show_id);
CREATE INDEX idx_activity_events_episode_id ON activity_events(episode_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_activity_events_episode_id;
DROP INDEX IF EXISTS idx_activity_events_show_id;
DROP INDEX IF EXISTS idx_activity_events_event_type;
DROP INDEX IF EXISTS idx_activity_events_created_at;
DROP INDEX IF EXISTS idx_activity_events_last_occurred_at;
DROP TABLE IF EXISTS activity_events;

-- +goose StatementEnd
