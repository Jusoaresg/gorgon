-- +goose Up
-- +goose StatementBegin

CREATE TABLE show_season_mappings (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	show_id INTEGER NOT NULL,
	tvmaze_season INTEGER NOT NULL,
	start_episode INTEGER NOT NULL DEFAULT 1,
	end_episode INTEGER NOT NULL DEFAULT 0,
	release_season INTEGER NOT NULL DEFAULT 0,
	release_part INTEGER NOT NULL DEFAULT 0,
	release_start_episode INTEGER NOT NULL DEFAULT 0,
	search_pattern TEXT NOT NULL DEFAULT '',
	position INTEGER NOT NULL DEFAULT 0,

	FOREIGN KEY (show_id) REFERENCES shows(id) ON DELETE CASCADE
);

CREATE INDEX idx_show_season_mappings_show_id ON show_season_mappings(show_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS show_season_mappings;

-- +goose StatementEnd
