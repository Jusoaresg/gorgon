package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/migrations"

	"github.com/jmoiron/sqlx"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

const migrationBackupRetention = 3

func InitializeDb() (*sqlx.DB, error) {
	dbPath := filepath.Join(ConfigFolder, "gorgon.db")
	_, err := os.Stat(dbPath)
	newDatabase := os.IsNotExist(err)
	if err != nil && !newDatabase {
		return nil, err
	}
	if newDatabase {
		if err := os.MkdirAll(ConfigFolder, 0700); err != nil {
			return nil, err
		}
	}

	db, err := sqlx.Open("sqlite", "file:"+dbPath+"?_pragma=foreign_keys=ON&_pragma=journal_mode=WAL&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	if err := migrateDatabase(db, dbPath, newDatabase); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrateDatabase(db *sqlx.DB, dbPath string, newDatabase bool) error {
	provider, err := goose.NewProvider(goose.DialectSQLite3, db.DB, migrations.MigrationFS, goose.WithVerbose(true))
	if err != nil {
		return fmt.Errorf("could not prepare database migrations: %w", err)
	}
	ctx := context.Background()
	if !newDatabase {
		// Goose creates its history table when checking for pending migrations.
		// Copy an existing database without migration history before that write.
		var hasHistory bool
		if err := db.Get(&hasHistory, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = ?)", goose.DefaultTablename); err != nil {
			return fmt.Errorf("could not check database migration history: %w", err)
		}
		if hasHistory {
			pending, err := provider.HasPending(ctx)
			if err != nil {
				return fmt.Errorf("could not check for pending database migrations: %w", err)
			}
			if !pending {
				return nil
			}
		}
		dir := filepath.Join(filepath.Dir(dbPath), "migration-backups")
		if err := copyBeforeMigration(db, dir); err != nil {
			return fmt.Errorf("could not copy the database before migration to %q: %w", dir, err)
		}
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("could not migrate the database: %w", err)
	}
	return nil
}

func copyBeforeMigration(db *sqlx.DB, dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("migration backup path %q must be a directory", dir)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var olderCopies []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, "gorgon-") {
			continue
		}
		switch {
		case strings.HasSuffix(name, ".partial"):
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("could not remove an interrupted migration copy: %w", err)
			}
		case strings.HasSuffix(name, ".db"):
			olderCopies = append(olderCopies, name)
		}
	}

	// VACUUM INTO accepts an empty file, so the snapshot starts with mode 0600.
	prefix := "gorgon-" + time.Now().UTC().Format("20060102T150405.000000000Z") + "-"
	file, err := os.CreateTemp(dir, prefix+"*.partial")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Close(); err != nil {
		return err
	}
	if _, err := db.Exec("VACUUM INTO ?", tempPath); err != nil {
		return err
	}
	copyPath := strings.TrimSuffix(tempPath, ".partial") + ".db"
	if err := os.Rename(tempPath, copyPath); err != nil {
		return err
	}

	// ReadDir sorts by filename. Keep the new copy even if the clock moved back.
	for _, name := range olderCopies[:max(0, len(olderCopies)+1-migrationBackupRetention)] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("could not remove an older migration copy: %w", err)
		}
	}
	return nil
}
