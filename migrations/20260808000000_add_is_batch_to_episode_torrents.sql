-- +goose Up
-- +goose StatementBegin

ALTER TABLE episode_torrents ADD COLUMN is_batch INTEGER NOT NULL DEFAULT 0;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE episode_torrents DROP COLUMN is_batch;

-- +goose StatementEnd
