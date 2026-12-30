package migrations_test

import (
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/migrations"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestPreviousIsManual_RecoversPicksOfUpgradesInProgress(t *testing.T) {
	db, err := sqlx.Connect("sqlite", "file::memory:")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	require.NoError(t, goose.SetDialect("sqlite3"))
	goose.SetBaseFS(migrations.MigrationFS)
	require.NoError(t, goose.UpTo(db.DB, ".", 20260810000000))

	want := map[int64]bool{}
	add := func(id int64, previousHash, previousIndexer string, manual bool, details ...string) {
		db.MustExec(`INSERT INTO episode_torrents (episode_id, hash, previous_hash, previous_indexer, is_manual) VALUES (?, ?, ?, ?, 1)`, id, "new", previousHash, previousIndexer)
		for _, d := range details {
			db.MustExec(`INSERT INTO activity_events (event_type, episode_id, torrent_hash, details) VALUES ('snatched', ?, 'OLD', ?)`, id, d)
		}
		want[id] = manual
	}
	add(1, "old", "manual", true)
	add(2, "old", "Magnet", true)
	add(3, "old", "Indexer", true, `{"source":"auto"}`, `{"manual":true}`)
	add(4, "old", "Indexer", false, `{"manual":true}`, `{"source":"auto"}`)
	add(5, "old", "Indexer", false)
	add(6, "old", "Indexer", false, `broken`)
	add(7, "", "", false, `{"manual":true}`)
	add(8, "other", "Indexer", false, `{"manual":true}`)

	require.NoError(t, goose.UpTo(db.DB, ".", 20260811000000))
	for id, manual := range want {
		var got bool
		require.NoError(t, db.Get(&got, `SELECT previous_is_manual FROM episode_torrents WHERE episode_id = ?`, id))
		assert.Equal(t, manual, got, "episode %d", id)
	}

	require.NoError(t, goose.DownTo(db.DB, ".", 20260810000000))
	var rows int
	require.NoError(t, db.Get(&rows, `SELECT COUNT(*) FROM episode_torrents`))
	assert.Equal(t, len(want), rows)
}
