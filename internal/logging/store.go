package logging

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

const (
	DefaultMaxRetentionDays = 14
	DefaultMaxRetentionRows = 150_000
	defaultWriteBufferSize  = 2048
	defaultBatchSize        = 100
	defaultFlushInterval    = 400 * time.Millisecond
	defaultPruneInterval    = 10 * time.Minute
	dbFileName              = "logs.db"
)

// StoreOptions configures retention and batching for the SQLite log store.
type StoreOptions struct {
	LogsDir          string
	MaxRetentionDays int
	MaxRetentionRows int
	FlushInterval    time.Duration
	PruneInterval    time.Duration
}

// QueryFilter controls log queries against logs.db.
type QueryFilter struct {
	Level     string
	Component string
	Search    string
	ShowID    int64
	EpisodeID int64
	TraceID   string
	Since     *time.Time
	Until     *time.Time
	BeforeID  int64
	Page      int
	PageSize  int
}

// QueryResult holds a batch of query results plus cursor/pagination metadata.
type QueryResult struct {
	Entries      []Entry
	TotalEntries int
	Page         int
	PageSize     int
	TotalPages   int
	HasMore      bool
	NextBeforeID int64
}

// LegacyFilesInfo summarizes old flat .log / .log.gz files still on disk.
type LegacyFilesInfo struct {
	Count      int   `json:"count"`
	TotalBytes int64 `json:"total_bytes"`
}

// StoreStats reports disk usage and recent log health metrics.
type StoreStats struct {
	TotalEntries  int64           `json:"total_entries"`
	DBSizeBytes   int64           `json:"db_size_bytes"`
	WarnLast24h   int64           `json:"warn_last_24h"`
	ErrorLast24h  int64           `json:"error_last_24h"`
	DroppedCount  int64           `json:"dropped_count"`
	Components    []string        `json:"components"`
	LegacyFiles   LegacyFilesInfo `json:"legacy_files"`
	RetentionDays int             `json:"retention_days"`
	RetentionRows int             `json:"retention_rows"`
}

// Store persists structured log entries in a dedicated SQLite database (logs.db)
// using an async batch writer, FTS5 full-text index, and automatic retention pruning.
type Store struct {
	db               *sqlx.DB
	dbPath           string
	logsDir          string
	maxRetentionDays int
	maxRetentionRows int
	flushInterval    time.Duration
	pruneInterval    time.Duration

	ch        chan Entry
	flushReq  chan chan struct{}
	clearReq  chan chan error
	stopCh    chan struct{}
	doneCh    chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	dropped   atomic.Int64
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	timestamp INTEGER NOT NULL,
	level TEXT NOT NULL,
	level_num INTEGER NOT NULL,
	component TEXT NOT NULL DEFAULT '',
	message TEXT NOT NULL,
	context TEXT NOT NULL DEFAULT '',
	show_id INTEGER NOT NULL DEFAULT 0,
	episode_id INTEGER NOT NULL DEFAULT 0,
	trace_id TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_logs_ts ON logs(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_logs_level_id ON logs(level, id DESC);
CREATE INDEX IF NOT EXISTS idx_logs_component_id ON logs(component, id DESC);
CREATE INDEX IF NOT EXISTS idx_logs_show_id ON logs(show_id, id DESC) WHERE show_id > 0;
CREATE INDEX IF NOT EXISTS idx_logs_trace_id ON logs(trace_id, id DESC) WHERE trace_id != '';

CREATE VIRTUAL TABLE IF NOT EXISTS logs_fts USING fts5(
	message,
	component,
	context,
	content='logs',
	content_rowid='id',
	tokenize='unicode61'
);

CREATE TRIGGER IF NOT EXISTS logs_ai AFTER INSERT ON logs BEGIN
	INSERT INTO logs_fts(rowid, message, component, context)
	VALUES (new.id, new.message, new.component, new.context);
END;

CREATE TRIGGER IF NOT EXISTS logs_ad AFTER DELETE ON logs BEGIN
	INSERT INTO logs_fts(logs_fts, rowid, message, component, context)
	VALUES ('delete', old.id, old.message, old.component, old.context);
END;
`

// NewStore opens (or creates) logs.db inside opts.LogsDir and starts the async
// batch writer and retention pruner goroutines.
func NewStore(opts StoreOptions) (*Store, error) {
	if opts.LogsDir == "" {
		return nil, fmt.Errorf("logging store: LogsDir is required")
	}
	if err := os.MkdirAll(opts.LogsDir, 0755); err != nil {
		return nil, fmt.Errorf("logging store: create dir %s: %w", opts.LogsDir, err)
	}

	if opts.MaxRetentionDays <= 0 {
		opts.MaxRetentionDays = DefaultMaxRetentionDays
	}
	if opts.MaxRetentionRows <= 0 {
		opts.MaxRetentionRows = DefaultMaxRetentionRows
	}
	if opts.FlushInterval <= 0 {
		opts.FlushInterval = defaultFlushInterval
	}
	if opts.PruneInterval <= 0 {
		opts.PruneInterval = defaultPruneInterval
	}

	dbPath := filepath.Join(opts.LogsDir, dbFileName)
	dsn := "file:" + dbPath + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=auto_vacuum(INCREMENTAL)&_pragma=temp_store(MEMORY)"
	db, err := sqlx.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("logging store: open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("logging store: init schema: %w", err)
	}

	s := &Store{
		db:               db,
		dbPath:           dbPath,
		logsDir:          opts.LogsDir,
		maxRetentionDays: opts.MaxRetentionDays,
		maxRetentionRows: opts.MaxRetentionRows,
		flushInterval:    opts.FlushInterval,
		pruneInterval:    opts.PruneInterval,
		ch:               make(chan Entry, defaultWriteBufferSize),
		flushReq:         make(chan chan struct{}, 16),
		clearReq:         make(chan chan error, 4),
		stopCh:           make(chan struct{}),
		doneCh:           make(chan struct{}),
	}

	go s.runWriter()
	return s, nil
}

// Enqueue schedules a log entry for batched persistence without blocking.
func (s *Store) Enqueue(e Entry) {
	if s.closed.Load() {
		return
	}
	select {
	case s.ch <- e:
	default:
		s.dropped.Add(1)
	}
}

// Flush blocks until all currently queued entries have been written to SQLite.
func (s *Store) Flush() {
	if s.closed.Load() {
		return
	}
	ack := make(chan struct{})
	select {
	case s.flushReq <- ack:
		select {
		case <-ack:
		case <-s.doneCh:
		}
	case <-s.doneCh:
	}
}

// Close flushes all pending entries, stops background goroutines, and closes logs.db.
func (s *Store) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.stopCh)
		<-s.doneCh
		closeErr = s.db.Close()
	})
	return closeErr
}

func (s *Store) runWriter() {
	defer close(s.doneCh)

	flushTicker := time.NewTicker(s.flushInterval)
	defer flushTicker.Stop()

	pruneTicker := time.NewTicker(s.pruneInterval)
	defer pruneTicker.Stop()

	batch := make([]Entry, 0, defaultBatchSize)

	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := s.insertBatch(batch); err != nil {
			s.dropped.Add(int64(len(batch)))
		}
		batch = batch[:0]
	}

	// Run an initial prune on startup so existing oversized DBs shrink promptly.
	_ = s.Prune()

	for {
		select {
		case e := <-s.ch:
			batch = append(batch, e)
			if len(batch) >= defaultBatchSize {
				flush()
			}
		case <-flushTicker.C:
			flush()
		case <-pruneTicker.C:
			flush()
			_ = s.Prune()
		case ack := <-s.flushReq:
			s.drainQueue(&batch, flush)
			flush()
			close(ack)
		case errCh := <-s.clearReq:
			// Discard any queued entries and run clear serialized on the writer loop.
			s.discardQueue(&batch)
			errCh <- s.clearLocked()
		case <-s.stopCh:
			s.drainQueue(&batch, flush)
			flush()
			return
		}
	}
}

func (s *Store) discardQueue(batch *[]Entry) {
	*batch = (*batch)[:0]
	for {
		select {
		case <-s.ch:
		default:
			return
		}
	}
}

func (s *Store) drainQueue(batch *[]Entry, flush func()) {
	for {
		select {
		case e := <-s.ch:
			*batch = append(*batch, e)
			if len(*batch) >= defaultBatchSize {
				flush()
			}
		default:
			return
		}
	}
}

func (s *Store) insertBatch(entries []Entry) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT INTO logs (timestamp, level, level_num, component, message, context, show_id, episode_id, trace_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()

	for _, e := range entries {
		if _, err := stmt.Exec(
			e.Timestamp,
			e.Level,
			e.LevelNum,
			e.Component,
			e.Message,
			e.Context,
			e.ShowID,
			e.EpisodeID,
			e.TraceID,
		); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// Prune enforces both age-based and row-count retention caps and incrementally
// reclaims freed SQLite pages.
func (s *Store) Prune() error {
	cutoff := time.Now().AddDate(0, 0, -s.maxRetentionDays).UnixMilli()
	var totalDeleted int64

	res, err := s.db.Exec(`DELETE FROM logs WHERE timestamp < ?`, cutoff)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil {
		totalDeleted += n
	}

	var count int64
	if err := s.db.Get(&count, `SELECT COUNT(*) FROM logs`); err != nil {
		return err
	}
	if count > int64(s.maxRetentionRows) {
		excess := count - int64(s.maxRetentionRows)
		res, err := s.db.Exec(`
			DELETE FROM logs WHERE id IN (
				SELECT id FROM logs ORDER BY timestamp ASC, id ASC LIMIT ?
			)
		`, excess)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil {
			totalDeleted += n
		}
	}

	if totalDeleted > 0 {
		_, _ = s.db.Exec(`PRAGMA incremental_vacuum(200)`)
	}
	return nil
}

// Query returns paginated log entries matching filter, newest first.
func (s *Store) Query(f QueryFilter, loc *time.Location) (QueryResult, error) {
	s.Flush()

	if loc == nil {
		loc = time.Local
	}
	page := f.Page
	if page < 1 {
		page = 1
	}
	pageSize := f.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	if pageSize > 500 {
		pageSize = 500
	}

	whereClause, args, useFTS := buildWhereClause(f)

	fromClause := "FROM logs l"
	if useFTS {
		fromClause = "FROM logs l JOIN logs_fts f ON l.id = f.rowid"
	}

	var total int
	countSQL := "SELECT COUNT(*) " + fromClause + whereClause
	if err := s.db.Get(&total, countSQL, args...); err != nil {
		return QueryResult{}, fmt.Errorf("logging store: count query: %w", err)
	}

	totalPages := (total + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
	}

	var entries []Entry
	var hasMore bool

	if f.BeforeID > 0 {
		// Cursor-based keyset query (O(log N), no OFFSET).
		cursorWhere := whereClause
		if cursorWhere == "" {
			cursorWhere = " WHERE l.id < ?"
		} else {
			cursorWhere += " AND l.id < ?"
		}
		selectSQL := `
			SELECT l.id, l.timestamp, l.level, l.level_num, l.component, l.message, l.context, l.show_id, l.episode_id, l.trace_id
		` + fromClause + cursorWhere + ` ORDER BY l.id DESC LIMIT ?`
		queryArgs := append(append([]any{}, args...), f.BeforeID, pageSize+1)
		if err := s.db.Select(&entries, selectSQL, queryArgs...); err != nil {
			return QueryResult{}, fmt.Errorf("logging store: cursor select query: %w", err)
		}
		if len(entries) > pageSize {
			hasMore = true
			entries = entries[:pageSize]
		}
	} else {
		offset := (page - 1) * pageSize
		selectSQL := `
			SELECT l.id, l.timestamp, l.level, l.level_num, l.component, l.message, l.context, l.show_id, l.episode_id, l.trace_id
		` + fromClause + whereClause + ` ORDER BY l.id DESC LIMIT ? OFFSET ?`
		queryArgs := append(append([]any{}, args...), pageSize+1, offset)
		if err := s.db.Select(&entries, selectSQL, queryArgs...); err != nil {
			return QueryResult{}, fmt.Errorf("logging store: select query: %w", err)
		}
		if len(entries) > pageSize {
			hasMore = true
			entries = entries[:pageSize]
		}
	}

	for i := range entries {
		entries[i].Time = time.UnixMilli(entries[i].Timestamp).In(loc).Format("2006-01-02 15:04:05")
	}

	var nextBeforeID int64
	if hasMore && len(entries) > 0 {
		nextBeforeID = entries[len(entries)-1].ID
	}

	return QueryResult{
		Entries:      entries,
		TotalEntries: total,
		Page:         page,
		PageSize:     pageSize,
		TotalPages:   totalPages,
		HasMore:      hasMore,
		NextBeforeID: nextBeforeID,
	}, nil
}

func buildWhereClause(f QueryFilter) (string, []any, bool) {
	var conds []string
	var args []any
	useFTS := false

	if lvl := strings.ToUpper(strings.TrimSpace(f.Level)); lvl != "" {
		conds = append(conds, "l.level = ?")
		args = append(args, lvl)
	}
	if comp := strings.TrimSpace(f.Component); comp != "" {
		conds = append(conds, "l.component = ?")
		args = append(args, comp)
	}
	if f.ShowID > 0 {
		conds = append(conds, "l.show_id = ?")
		args = append(args, f.ShowID)
	}
	if f.EpisodeID > 0 {
		conds = append(conds, "l.episode_id = ?")
		args = append(args, f.EpisodeID)
	}
	if tid := strings.TrimSpace(f.TraceID); tid != "" {
		conds = append(conds, "l.trace_id = ?")
		args = append(args, tid)
	}
	if f.Since != nil {
		conds = append(conds, "l.timestamp >= ?")
		args = append(args, f.Since.UnixMilli())
	}
	if f.Until != nil {
		conds = append(conds, "l.timestamp <= ?")
		args = append(args, f.Until.UnixMilli())
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		if ftsExpr := buildFTSQuery(q); ftsExpr != "" {
			useFTS = true
			conds = append(conds, "logs_fts MATCH ?")
			args = append(args, ftsExpr)
		}
	}

	if len(conds) == 0 {
		return "", args, useFTS
	}
	return " WHERE " + strings.Join(conds, " AND "), args, useFTS
}

// buildFTSQuery converts a free-text search string into a safe FTS5 MATCH query
// where each whitespace-separated token is double-quoted with prefix matching.
func buildFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, tok := range fields {
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		parts = append(parts, `"`+escaped+`"*`)
	}
	return strings.Join(parts, " ")
}

// Stats returns current database metrics, 24h warning/error totals, distinct
// components, and any legacy flat log files still present on disk.
func (s *Store) Stats() StoreStats {
	s.Flush()

	st := StoreStats{
		DroppedCount:  s.dropped.Load(),
		RetentionDays: s.maxRetentionDays,
		RetentionRows: s.maxRetentionRows,
		LegacyFiles:   LegacyLogFilesStats(s.logsDir),
	}

	_ = s.db.Get(&st.TotalEntries, `SELECT COUNT(*) FROM logs`)

	since24h := time.Now().Add(-24 * time.Hour).UnixMilli()
	_ = s.db.Get(&st.WarnLast24h, `SELECT COUNT(*) FROM logs WHERE level = 'WARN' AND timestamp >= ?`, since24h)
	_ = s.db.Get(&st.ErrorLast24h, `SELECT COUNT(*) FROM logs WHERE level = 'ERROR' AND timestamp >= ?`, since24h)

	var comps []string
	if err := s.db.Select(&comps, `SELECT DISTINCT component FROM logs WHERE component != '' ORDER BY component ASC`); err == nil {
		st.Components = comps
	}

	st.DBSizeBytes = fileSizeIfExists(s.dbPath) + fileSizeIfExists(s.dbPath+"-wal") + fileSizeIfExists(s.dbPath+"-shm")
	return st
}

// Clear removes all persisted logs and reclaims disk space, serialized through
// the writer loop so VACUUM never contends with concurrent batch inserts.
func (s *Store) Clear() error {
	if s.closed.Load() {
		return fmt.Errorf("logging store: closed")
	}
	errCh := make(chan error, 1)
	select {
	case s.clearReq <- errCh:
		select {
		case err := <-errCh:
			return err
		case <-s.doneCh:
			return fmt.Errorf("logging store: closed")
		}
	case <-s.doneCh:
		return fmt.Errorf("logging store: closed")
	}
}

func (s *Store) clearLocked() error {
	if _, err := s.db.Exec(`DELETE FROM logs`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT INTO logs_fts(logs_fts) VALUES('rebuild')`); err != nil {
		return err
	}
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	if _, err := s.db.Exec(`VACUUM`); err != nil {
		return err
	}
	return nil
}

// Export writes sanitized log entries matching f to w in either "jsonl" or "text" format.
// If onReady is non-nil, it is invoked after the query succeeds and before the
// first byte is written to w (allowing HTTP handlers to set response headers safely).
func (s *Store) Export(w io.Writer, f QueryFilter, format string, loc *time.Location, limit int, onReady ...func()) error {
	s.Flush()
	if loc == nil {
		loc = time.Local
	}
	if limit <= 0 || limit > 50_000 {
		limit = 10_000
	}

	whereClause, args, useFTS := buildWhereClause(f)
	fromClause := "FROM logs l"
	if useFTS {
		fromClause = "FROM logs l JOIN logs_fts f ON l.id = f.rowid"
	}

	sqlStr := `
		SELECT l.id, l.timestamp, l.level, l.level_num, l.component, l.message, l.context, l.show_id, l.episode_id, l.trace_id
	` + fromClause + whereClause + ` ORDER BY l.id DESC LIMIT ?`

	rows, err := s.db.Queryx(sqlStr, append(append([]any{}, args...), limit)...)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if len(onReady) > 0 && onReady[0] != nil {
		onReady[0]()
	}
	if rows == nil {
		return nil
	}
	defer rows.Close()

	enc := json.NewEncoder(w)
	for rows.Next() {
		var e Entry
		if err := rows.StructScan(&e); err != nil {
			continue
		}
		e.Time = time.UnixMilli(e.Timestamp).In(loc).Format(time.RFC3339)
		e.Message = SanitizeString(e.Message)
		if e.Context != "" {
			e.Context = SanitizeJSON(e.Context)
		}

		if strings.EqualFold(format, "text") {
			comp := e.Component
			if comp == "" {
				comp = "-"
			}
			line := fmt.Sprintf("%s [%s] [%s] %s", e.Time, e.Level, comp, e.Message)
			if e.Context != "" {
				line += " " + e.Context
			}
			if _, err := io.WriteString(w, line+"\n"); err != nil {
				return err
			}
		} else {
			if err := enc.Encode(e); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

// LegacyLogFilesStats counts old flat gorgon-*.log and gorgon-*.log.gz files
// left over from the previous file-based logger.
func LegacyLogFilesStats(logsDir string) LegacyFilesInfo {
	var info LegacyFilesInfo
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return info
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if isLegacyLogFile(name) {
			if fi, err := e.Info(); err == nil {
				info.Count++
				info.TotalBytes += fi.Size()
			}
		}
	}
	return info
}

// CleanupLegacyLogFiles deletes legacy gorgon-*.log and gorgon-*.log.gz files
// from logsDir and returns how many files and bytes were reclaimed.
func CleanupLegacyLogFiles(logsDir string) (LegacyFilesInfo, error) {
	var removed LegacyFilesInfo
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return removed, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !isLegacyLogFile(name) {
			continue
		}
		fi, err := e.Info()
		var size int64
		if err == nil {
			size = fi.Size()
		}
		if err := os.Remove(filepath.Join(logsDir, name)); err == nil {
			removed.Count++
			removed.TotalBytes += size
		}
	}
	return removed, nil
}

func isLegacyLogFile(name string) bool {
	return strings.HasPrefix(name, "gorgon-") &&
		(strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".log.gz"))
}

func fileSizeIfExists(path string) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.Size()
	}
	return 0
}
