package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

type BackupInfo struct {
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt int64  `json:"created_at"`
}

// ErrSettingsNotLoaded means the backup is in place, but the app still uses the old settings.
var ErrSettingsNotLoaded = errors.New("restored settings were not loaded")

type Service struct {
	db              *sqlx.DB
	backupDir       string
	logger          *slog.Logger
	onRestoreCommit func()
	onAfterRestore  func() error
	mu              sync.Mutex
}

func NewService(db *sqlx.DB, backupDir string, logger *slog.Logger) *Service {
	return &Service{
		db:        db,
		backupDir: backupDir,
		logger:    logger,
	}
}

// SetOnRestoreCommit sets a function that runs while the restore still holds the only
// database connection. It must not use the database or wait for a lock.
func (s *Service) SetOnRestoreCommit(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRestoreCommit = fn
}

// SetOnAfterRestore sets a function that runs after the connection is free again.
func (s *Service) SetOnAfterRestore(fn func() error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onAfterRestore = fn
}

func (s *Service) BackupDir() string {
	return s.backupDir
}

func (s *Service) vacuumIntoLocked(destPath string) error {
	// Ensure target does not already exist (SQLite VACUUM INTO fails if target exists)
	if err := os.Remove(destPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove existing target file: %w", err)
	}
	if _, err := s.db.Exec("VACUUM INTO ?", destPath); err != nil {
		return fmt.Errorf("VACUUM INTO failed: %w", err)
	}
	return nil
}

func (s *Service) CreateBackup(prefix string) (BackupInfo, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.backupDir, 0750); err != nil {
		return BackupInfo{}, "", fmt.Errorf("failed to create backup directory: %w", err)
	}

	cleanPrefix := strings.TrimSpace(prefix)
	if cleanPrefix == "" {
		cleanPrefix = "backup"
	}
	timestamp := time.Now().Format("20060102-150405")
	filename := fmt.Sprintf("gorgon-%s-%s.db", cleanPrefix, timestamp)
	destPath := filepath.Join(s.backupDir, filename)

	// Avoid filename collision within the same second
	if _, err := os.Stat(destPath); err == nil {
		filename = fmt.Sprintf("gorgon-%s-%s-%d.db", cleanPrefix, timestamp, time.Now().UnixNano()%100000)
		destPath = filepath.Join(s.backupDir, filename)
	}

	if err := s.vacuumIntoLocked(destPath); err != nil {
		return BackupInfo{}, "", err
	}

	stat, err := os.Stat(destPath)
	if err != nil {
		return BackupInfo{}, "", fmt.Errorf("failed to stat created backup: %w", err)
	}

	info := BackupInfo{
		Filename:  filename,
		SizeBytes: stat.Size(),
		CreatedAt: stat.ModTime().Unix(),
	}
	if s.logger != nil {
		s.logger.Info("Created SQLite backup", slog.String("filename", filename), slog.Int64("size_bytes", info.SizeBytes))
	}
	return info, destPath, nil
}

func (s *Service) CreateTempBackup() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tmpFile, err := os.CreateTemp("", "gorgon-backup-*.db")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()

	if err := s.vacuumIntoLocked(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func (s *Service) ListBackups() ([]BackupInfo, error) {
	entries, err := os.ReadDir(s.backupDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}

	backups := make([]BackupInfo, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".db") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		backups = append(backups, BackupInfo{
			Filename:  entry.Name(),
			SizeBytes: info.Size(),
			CreatedAt: info.ModTime().Unix(),
		})
	}

	sort.Slice(backups, func(i, j int) bool {
		if backups[i].CreatedAt == backups[j].CreatedAt {
			return backups[i].Filename > backups[j].Filename
		}
		return backups[i].CreatedAt > backups[j].CreatedAt
	})

	return backups, nil
}

func (s *Service) GetBackupPath(filename string) (string, error) {
	clean := filepath.Base(strings.TrimSpace(filename))
	if clean == "" || clean == "." || clean == ".." || clean != filename || !strings.HasSuffix(strings.ToLower(clean), ".db") {
		return "", fmt.Errorf("invalid backup filename")
	}

	entries, err := os.ReadDir(s.backupDir)
	if err != nil {
		return "", fmt.Errorf("backup file not found")
	}

	for _, entry := range entries {
		if entry.IsDir() || entry.Name() != clean {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("backup file not found")
		}
		return filepath.Join(s.backupDir, entry.Name()), nil
	}

	return "", fmt.Errorf("backup file not found")
}

func (s *Service) DeleteBackup(filename string) error {
	fullPath, err := s.GetBackupPath(filename)
	if err != nil {
		return err
	}
	return os.Remove(fullPath)
}

func (s *Service) PruneBackups(retention int) (int, error) {
	if retention < 1 {
		return 0, nil
	}
	backups, err := s.ListBackups()
	if err != nil {
		return 0, err
	}

	// Only prune automatic backups so manual and pre-restore backups are preserved
	autoBackups := make([]BackupInfo, 0)
	for _, b := range backups {
		if strings.HasPrefix(b.Filename, "gorgon-auto-") {
			autoBackups = append(autoBackups, b)
		}
	}

	if len(autoBackups) <= retention {
		return 0, nil
	}

	deleted := 0
	for _, b := range autoBackups[retention:] {
		if err := os.Remove(filepath.Join(s.backupDir, b.Filename)); err == nil {
			deleted++
		}
	}
	return deleted, nil
}

func ValidateSQLiteFile(filePath string) error {
	stat, err := os.Stat(filePath)
	if err != nil {
		return fmt.Errorf("backup file unreadable: %w", err)
	}
	if stat.Size() == 0 {
		return fmt.Errorf("backup file is empty")
	}

	checkDB, err := sqlx.Open("sqlite", "file:"+filePath+"?mode=ro")
	if err != nil {
		return fmt.Errorf("failed to open sqlite file: %w", err)
	}
	defer checkDB.Close()

	var result string
	if err := checkDB.Get(&result, "PRAGMA integrity_check"); err != nil {
		return fmt.Errorf("integrity_check failed: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(result), "ok") {
		return fmt.Errorf("sqlite integrity_check failed: %s", result)
	}

	// Verify this looks like a Gorgon database (contains core tables)
	var tableCount int
	err = checkDB.Get(&tableCount, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'table' AND name IN ('shows', 'episodes', 'app_settings')
	`)
	if err != nil || tableCount < 2 {
		return fmt.Errorf("backup file does not contain expected Gorgon database tables")
	}

	return nil
}

func (s *Service) RestoreFromFile(srcPath string) (string, error) {
	if err := ValidateSQLiteFile(srcPath); err != nil {
		return "", err
	}

	s.mu.Lock()
	safetyName, err := s.restoreLocked(srcPath)
	afterRestore := s.onAfterRestore
	s.mu.Unlock()
	if err != nil {
		return safetyName, err
	}

	if s.logger != nil {
		s.logger.Info("Database restored successfully", slog.String("source", srcPath), slog.String("safety_backup", safetyName))
	}

	if afterRestore != nil {
		if err := afterRestore(); err != nil {
			if s.logger != nil {
				s.logger.Error("Failed to load the restored settings", slog.String("error", err.Error()))
			}
			return safetyName, ErrSettingsNotLoaded
		}
	}

	return safetyName, nil
}

// Finish SQLite cleanup and return the only connection before the callback
// reloads settings from the same pool.
func (s *Service) restoreLocked(srcPath string) (string, error) {
	// 1. Create a safety backup before overwriting live data
	if err := os.MkdirAll(s.backupDir, 0750); err != nil {
		return "", fmt.Errorf("failed to create backup directory for safety backup: %w", err)
	}
	safetyName := fmt.Sprintf("gorgon-pre-restore-%s.db", time.Now().Format("20060102-150405"))
	safetyPath := filepath.Join(s.backupDir, safetyName)
	if _, err := os.Stat(safetyPath); err == nil {
		safetyName = fmt.Sprintf("gorgon-pre-restore-%s-%d.db", time.Now().Format("20060102-150405"), time.Now().UnixNano()%100000)
		safetyPath = filepath.Join(s.backupDir, safetyName)
	}
	if err := s.vacuumIntoLocked(safetyPath); err != nil {
		return "", fmt.Errorf("failed to create pre-restore safety backup: %w", err)
	}

	// 2. Perform transactional in-place restore using a dedicated connection so
	//    PRAGMA foreign_keys, ATTACH DATABASE, and transaction share one SQLite session.
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return safetyName, fmt.Errorf("failed to acquire database connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return safetyName, fmt.Errorf("failed to disable foreign keys: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	}()

	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS restore_src", srcPath); err != nil {
		return safetyName, fmt.Errorf("failed to attach backup database: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(ctx, "DETACH DATABASE restore_src")
	}()

	mainTables, err := listUserTables(ctx, conn, "main")
	if err != nil {
		return safetyName, fmt.Errorf("failed to inspect live tables: %w", err)
	}
	srcTables, err := listUserTables(ctx, conn, "restore_src")
	if err != nil {
		return safetyName, fmt.Errorf("failed to inspect backup tables: %w", err)
	}
	srcTableSet := make(map[string]bool, len(srcTables))
	for _, t := range srcTables {
		srcTableSet[t] = true
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return safetyName, fmt.Errorf("failed to begin restore transaction: %w", err)
	}
	defer tx.Rollback()

	for _, table := range mainTables {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DELETE FROM main."%s"`, table)); err != nil {
			return safetyName, fmt.Errorf("failed to clear table %s: %w", table, err)
		}
		if !srcTableSet[table] {
			continue
		}
		commonCols, err := commonTableColumns(ctx, tx, table)
		if err != nil || len(commonCols) == 0 {
			continue
		}
		colList := strings.Join(commonCols, ", ")
		copySQL := fmt.Sprintf(`INSERT INTO main."%s" (%s) SELECT %s FROM restore_src."%s"`, table, colList, colList, table)
		if _, err := tx.ExecContext(ctx, copySQL); err != nil {
			return safetyName, fmt.Errorf("failed to restore table %s: %w", table, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return safetyName, fmt.Errorf("failed to commit restore transaction: %w", err)
	}
	if s.onRestoreCommit != nil {
		s.onRestoreCommit()
	}

	return safetyName, nil
}

type queryRunner interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func listUserTables(ctx context.Context, q queryRunner, schema string) ([]string, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf(`
		SELECT name FROM %s.sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%%' AND name != 'goose_db_version'
		ORDER BY name
	`, schema))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, name)
	}
	return tables, rows.Err()
}

func listTableColumns(ctx context.Context, q queryRunner, schema, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf(`PRAGMA %s.table_info("%s")`, schema, table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cols []string
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dfltValue sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, name)
	}
	return cols, rows.Err()
}

func commonTableColumns(ctx context.Context, q queryRunner, table string) ([]string, error) {
	mainCols, err := listTableColumns(ctx, q, "main", table)
	if err != nil {
		return nil, err
	}
	srcCols, err := listTableColumns(ctx, q, "restore_src", table)
	if err != nil {
		return nil, err
	}
	srcSet := make(map[string]bool, len(srcCols))
	for _, c := range srcCols {
		srcSet[c] = true
	}

	var common []string
	for _, c := range mainCols {
		if srcSet[c] {
			common = append(common, fmt.Sprintf(`"%s"`, c))
		}
	}
	return common, nil
}
