package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/jusoaresg/gorgon/migrations"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInitializeDb_CopiesCommittedWALBeforeMigration(t *testing.T) {
	db := migrationTestDatabase(t)
	previousVersion := undoLastMigration(t, db)
	_, err := db.Exec("CREATE TABLE snapshot_test (value TEXT)")
	require.NoError(t, err)
	_, err = db.Exec("PRAGMA wal_autocheckpoint = 0")
	require.NoError(t, err)
	_, err = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO snapshot_test VALUES ('committed in WAL')")
	require.NoError(t, err)
	wal, err := os.Stat(filepath.Join(ConfigFolder, "gorgon.db-wal"))
	require.NoError(t, err)
	require.Positive(t, wal.Size())

	upgraded, err := InitializeDb()
	require.NoError(t, err)
	require.NoError(t, upgraded.Close())

	copies := migrationCopies(t)
	require.Len(t, copies, 1)
	snapshot, err := sqlx.Open("sqlite", "file:"+copies[0]+"?mode=ro")
	require.NoError(t, err)
	t.Cleanup(func() { snapshot.Close() })
	var value string
	require.NoError(t, snapshot.Get(&value, "SELECT value FROM snapshot_test"))
	assert.Equal(t, "committed in WAL", value)
	require.NoError(t, snapshot.Get(&value, "PRAGMA integrity_check"))
	assert.Equal(t, "ok", value)
	assert.Equal(t, previousVersion, migrationVersion(t, snapshot))
	assert.Greater(t, migrationVersion(t, db), previousVersion)

	if runtime.GOOS != "windows" {
		info, err := os.Stat(copies[0])
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
		info, err = os.Stat(filepath.Dir(copies[0]))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0700), info.Mode().Perm())
	}
}

func TestInitializeDb_SkipsCopyForNewOrUpToDateDatabase(t *testing.T) {
	db := migrationTestDatabase(t)
	require.Empty(t, migrationCopies(t))
	require.Positive(t, migrationVersion(t, db))

	// Even an unusable copy path must not prevent startup when nothing is pending.
	require.NoError(t, os.WriteFile(filepath.Join(ConfigFolder, "migration-backups"), nil, 0600))
	reopened, err := InitializeDb()
	require.NoError(t, err)
	require.NoError(t, reopened.Close())
}

func TestInitializeDb_DoesNotMigrateWhenCopyFails(t *testing.T) {
	db := migrationTestDatabase(t)
	previousVersion := undoLastMigration(t, db)
	require.NoError(t, os.WriteFile(filepath.Join(ConfigFolder, "migration-backups"), nil, 0600))

	reopened, err := InitializeDb()
	if reopened != nil {
		reopened.Close()
	}
	assert.ErrorContains(t, err, "could not copy the database before migration")
	assert.Nil(t, reopened)
	assert.Equal(t, previousVersion, migrationVersion(t, db))
}

func TestInitializeDb_CopiesBeforeCreatingMigrationHistory(t *testing.T) {
	setMigrationTestConfigFolder(t)
	db, err := sqlx.Open("sqlite", filepath.Join(ConfigFolder, "gorgon.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec("CREATE TABLE snapshot_test (value TEXT)")
	require.NoError(t, err)

	upgraded, err := InitializeDb()
	require.NoError(t, err)
	require.NoError(t, upgraded.Close())

	copies := migrationCopies(t)
	require.Len(t, copies, 1)
	snapshot, err := sqlx.Open("sqlite", "file:"+copies[0]+"?mode=ro")
	require.NoError(t, err)
	t.Cleanup(func() { snapshot.Close() })

	var tables []string
	require.NoError(t, snapshot.Select(&tables, "SELECT name FROM sqlite_schema WHERE type = 'table'"))
	assert.Equal(t, []string{"snapshot_test"}, tables)
}

func TestInitializeDb_RemovesInterruptedMigrationCopies(t *testing.T) {
	db := migrationTestDatabase(t)
	previousVersion := undoLastMigration(t, db)
	dir := filepath.Join(ConfigFolder, "migration-backups")
	regularDir := filepath.Join(ConfigFolder, "backups")
	subdir := filepath.Join(dir, "gorgon-directory.partial")
	require.NoError(t, os.MkdirAll(subdir, 0700))
	require.NoError(t, os.Mkdir(regularDir, 0700))
	interrupted := filepath.Join(dir, "gorgon-interrupted.partial")
	require.NoError(t, os.WriteFile(interrupted, []byte("incomplete snapshot"), 0600))

	keptFiles := []string{
		filepath.Join(dir, "another-app.partial"),
		filepath.Join(dir, "gorgon-kept.partial.txt"),
		filepath.Join(subdir, "gorgon-nested.partial"),
		filepath.Join(regularDir, "gorgon-interrupted.partial"),
	}
	for _, name := range keptFiles {
		require.NoError(t, os.WriteFile(name, []byte("keep"), 0600))
	}

	upgraded, err := InitializeDb()
	require.NoError(t, err)
	defer upgraded.Close()

	assert.NoFileExists(t, interrupted)
	for _, name := range keptFiles {
		assert.FileExists(t, name)
	}
	assert.Len(t, migrationCopies(t), 1)
	assert.Greater(t, migrationVersion(t, upgraded), previousVersion)
}

func TestInitializeDb_LeavesInterruptedCopiesOutsideMigrationDirectory(t *testing.T) {
	db := migrationTestDatabase(t)
	previousVersion := undoLastMigration(t, db)
	regularDir := filepath.Join(ConfigFolder, "backups")
	require.NoError(t, os.Mkdir(regularDir, 0700))
	partial := filepath.Join(regularDir, "gorgon-interrupted.partial")
	require.NoError(t, os.WriteFile(partial, []byte("keep"), 0600))
	err := os.Symlink(regularDir, filepath.Join(ConfigFolder, "migration-backups"))
	if err != nil && runtime.GOOS == "windows" {
		t.Skipf("symlink unavailable: %v", err)
	}
	require.NoError(t, err)

	upgraded, err := InitializeDb()
	if upgraded != nil {
		upgraded.Close()
	}
	require.ErrorContains(t, err, "must be a directory")
	assert.Equal(t, previousVersion, migrationVersion(t, db))
	assert.FileExists(t, partial)
}

func TestInitializeDb_RetainsThreeMigrationCopiesOutsideRegularBackups(t *testing.T) {
	db := migrationTestDatabase(t)
	_, err := db.Exec("CREATE TABLE snapshot_test (sequence INTEGER)")
	require.NoError(t, err)
	regularDir := filepath.Join(ConfigFolder, "backups")
	require.NoError(t, os.Mkdir(regularDir, 0700))
	regularCopy := filepath.Join(regularDir, "gorgon-auto-backup.db")
	require.NoError(t, os.WriteFile(regularCopy, []byte("regular backup"), 0600))

	for sequence := 1; sequence <= 4; sequence++ {
		undoLastMigration(t, db)
		_, err := db.Exec("INSERT INTO snapshot_test VALUES (?)", sequence)
		require.NoError(t, err)

		reopened, err := InitializeDb()
		require.NoError(t, err)
		require.NoError(t, reopened.Close())
	}

	copies := migrationCopies(t)
	require.Len(t, copies, 3)
	for i, copyPath := range copies {
		snapshot, err := sqlx.Open("sqlite", "file:"+copyPath+"?mode=ro")
		require.NoError(t, err)
		var sequence int
		err = snapshot.Get(&sequence, "SELECT MAX(sequence) FROM snapshot_test")
		require.NoError(t, snapshot.Close())
		require.NoError(t, err)
		assert.Equal(t, i+2, sequence)
	}
	entries, err := os.ReadDir(regularDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, filepath.Base(regularCopy), entries[0].Name())
}

func migrationTestDatabase(t *testing.T) *sqlx.DB {
	t.Helper()
	setMigrationTestConfigFolder(t)
	db, err := InitializeDb()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func setMigrationTestConfigFolder(t *testing.T) {
	t.Helper()
	oldConfigFolder := ConfigFolder
	ConfigFolder = t.TempDir()
	t.Cleanup(func() { ConfigFolder = oldConfigFolder })
}

func migrationCopies(t *testing.T) []string {
	t.Helper()
	copies, err := filepath.Glob(filepath.Join(ConfigFolder, "migration-backups", "*.db"))
	require.NoError(t, err)
	return copies
}

func undoLastMigration(t *testing.T, db *sqlx.DB) int64 {
	t.Helper()
	provider, err := goose.NewProvider(goose.DialectSQLite3, db.DB, migrations.MigrationFS)
	require.NoError(t, err)
	_, err = provider.Down(t.Context())
	require.NoError(t, err)
	return migrationVersion(t, db)
}

func migrationVersion(t *testing.T, db *sqlx.DB) int64 {
	t.Helper()
	var version int64
	require.NoError(t, db.Get(&version, "SELECT MAX(version_id) FROM goose_db_version WHERE is_applied"))
	return version
}
