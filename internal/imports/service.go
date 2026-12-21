package imports

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/servers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

// Status values of an import.
const (
	StatusUploaded    = "uploaded"
	StatusAnalyzing   = "analyzing"
	StatusReady       = "ready"
	StatusCommitting  = "committing"
	StatusCommitted   = "committed"
	StatusRollingBack = "rolling_back"
	StatusRolledBack  = "rolled_back"
	StatusFailed      = "failed"
	StatusExpired     = "expired"
)

// Limits.
const (
	DefaultMaxUpload = 1 << 30 // 1 GiB per uploaded file
	maxOpenImports   = 10      // imports holding a file or staged rows
	stagingTTL       = 24 * time.Hour
	batchSize        = 500
)

// Errors the API maps to status codes.
var (
	ErrNotFound = errors.New("import not found")
	ErrBusy     = errors.New("another import job is running; wait for it to finish or cancel it")
	ErrTooLarge = errors.New("the file is larger than the upload limit")
)

// StateError is returned when an action does not fit the import's status.
type StateError struct{ Msg string }

func (e *StateError) Error() string { return e.Msg }

// InputError is returned for invalid input.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}
func stateErr(format string, args ...any) error {
	return &StateError{Msg: fmt.Sprintf(format, args...)}
}

// RowError is one skipped row.
type RowError struct {
	Row     string `json:"row"`
	Message string `json:"message"`
}

// Summary holds analysis counts and, after commit, the result.
type Summary struct {
	Rows             int64    `json:"rows"`
	Staged           int64    `json:"staged"`
	Invalid          int64    `json:"invalid"`
	DuplicatesInFile int64    `json:"duplicates_in_file"`
	FirstStartedAt   *int64   `json:"first_started_at,omitempty"`
	LastStartedAt    *int64   `json:"last_started_at,omitempty"`
	ApproxStart      int64    `json:"approx_start"`
	DerivedStop      int64    `json:"derived_stop"`
	ApproxWatched    int64    `json:"approx_watched"`
	WithAddress      int64    `json:"with_address"`
	Notes            []string `json:"notes,omitempty"`
	// Result is set once a commit finished.
	Result *Result `json:"result,omitempty"`
}

// Result is the outcome of a commit (and a later rollback).
type Result struct {
	Imported           int64 `json:"imported"`
	ExistingDuplicates int64 `json:"existing_duplicates"`
	ProbableDuplicates int64 `json:"probable_duplicates"`
	SkippedUsers       int64 `json:"skipped_users"`
	SkippedServers     int64 `json:"skipped_servers"`
	UsersCreated       int64 `json:"users_created"`
	RolledBack         int64 `json:"rolled_back,omitempty"`
}

// Progress of the running job.
type Progress struct {
	Phase string `json:"phase"` // analyzing, committing, rolling_back
	Done  int64  `json:"done"`
	Total int64  `json:"total"` // 0 = unknown
	Unit  string `json:"unit"`  // bytes or rows
}

// Import is the API view of an import.
type Import struct {
	ID               int64      `json:"id"`
	Kind             Kind       `json:"kind"`
	Status           string     `json:"status"`
	FileName         string     `json:"file_name"`
	FileSize         int64      `json:"file_size"`
	SourceServerID   *int64     `json:"source_server_id"`
	SourceServerName string     `json:"source_server_name,omitempty"`
	Options          Options    `json:"options"`
	Mapping          Mapping    `json:"mapping"`
	Summary          Summary    `json:"summary"`
	Errors           []RowError `json:"errors"`
	ErrorCount       int64      `json:"error_count"`
	Message          string     `json:"message"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        int64      `json:"created_at"`
	UpdatedAt        int64      `json:"updated_at"`
	CommittedAt      *int64     `json:"committed_at"`
	RolledBackAt     *int64     `json:"rolled_back_at"`
	Progress         *Progress  `json:"progress,omitempty"`
	// Targets lists the servers this import wrote plays to (committed only).
	Targets []int64 `json:"targets,omitempty"`
}

type job struct {
	id     int64
	phase  string
	unit   string
	done   atomic.Int64
	total  atomic.Int64
	cancel context.CancelFunc
	// userCancel is set when an administrator cancelled the job (as opposed
	// to a shutdown).
	userCancel atomic.Bool
}

// Service manages imports.
type Service struct {
	db      *database.DB
	servers *servers.Store
	dir     string
	log     *slog.Logger
	// MaxUpload bounds one uploaded file.
	MaxUpload int64
	// AddressFilter, when set, is applied to imported client IP addresses
	// (the privacy IP storage setting: keep, truncate or drop). It must be
	// safe for concurrent use.
	AddressFilter func(string) string
	now           func() time.Time
	tracker       *sessions.Tracker

	mu     sync.Mutex
	ctx    context.Context
	active *job
	wg     sync.WaitGroup
}

// NewService creates the import service. Uploaded files are kept under
// dataDir/imports until the import is committed, discarded or expires.
func NewService(db *database.DB, st *servers.Store, dataDir string, log *slog.Logger) *Service {
	return &Service{db: db, servers: st, dir: filepath.Join(dataDir, "imports"), log: log, MaxUpload: DefaultMaxUpload, now: time.Now}
}

// Start recovers imports interrupted by a restart and starts the hourly
// clean-up of expired staging data. Jobs stop when ctx is cancelled.
func (s *Service) Start(ctx context.Context) error {
	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return fmt.Errorf("imports directory: %w", err)
	}
	if err := s.recover(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			s.expire(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	if s.tracker != nil {
		s.wg.Add(1)
		go func() { defer s.wg.Done(); s.scheduleLoop(ctx) }()
	}
	return nil
}

// Wait blocks until background work has stopped.
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) filePath(id int64) string {
	return filepath.Join(s.dir, fmt.Sprintf("%d.upload", id))
}

// recover resets jobs that were running when Waywatch stopped. A commit is
// undone completely, so an interrupted import never leaves partial history.
func (s *Service) recover(ctx context.Context) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,status FROM imports WHERE status IN (?,?,?)`, StatusAnalyzing, StatusCommitting, StatusRollingBack)
	if err != nil {
		return err
	}
	type st struct {
		id     int64
		status string
	}
	var list []st
	for rows.Next() {
		var x st
		if err := rows.Scan(&x.id, &x.status); err != nil {
			rows.Close()
			return err
		}
		list = append(list, x)
	}
	rows.Close()
	for _, x := range list {
		switch x.status {
		case StatusAnalyzing:
			_ = s.clearStaging(ctx, x.id)
			next := StatusUploaded
			if !s.hasSource(ctx, x.id) {
				next = StatusFailed
			}
			_ = s.setStatus(ctx, x.id, next, "Analysis was interrupted by a restart. Run it again.")
		case StatusCommitting:
			n, err := s.deletePlays(ctx, x.id, nil)
			if err != nil {
				return fmt.Errorf("undo interrupted import %d: %w", x.id, err)
			}
			_ = s.setStatus(ctx, x.id, StatusReady, fmt.Sprintf("The commit was interrupted by a restart; the %d plays it had added were removed. Nothing was imported.", n))
		case StatusRollingBack:
			_ = s.setStatus(ctx, x.id, StatusCommitted, "The rollback was interrupted by a restart. Run it again to remove the remaining plays.")
		}
		s.log.Warn("import interrupted by restart", "import_id", x.id, "status", x.status)
	}
	return nil
}

// hasSource reports whether an import can be (re)analyzed.
func (s *Service) hasSource(ctx context.Context, id int64) bool {
	var kind string
	if err := s.db.R.QueryRowContext(ctx, `SELECT kind FROM imports WHERE id=?`, id).Scan(&kind); err != nil {
		return false
	}
	if Kind(kind) == KindServerPull {
		return true
	}
	_, err := os.Stat(s.filePath(id))
	return err == nil
}

// expire discards staging data and files of imports left unfinished.
func (s *Service) expire(ctx context.Context) {
	cutoff := s.now().Add(-stagingTTL).UnixMilli()
	rows, err := s.db.R.QueryContext(ctx, `SELECT id FROM imports WHERE status IN (?,?,?) AND updated_at<?`, StatusUploaded, StatusReady, StatusFailed, cutoff)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if s.isActive(id) {
			continue
		}
		if err := s.clearStaging(ctx, id); err != nil {
			s.log.Warn("expire import", "import_id", id, "err", err)
			continue
		}
		_ = os.Remove(s.filePath(id))
		_ = s.setStatus(ctx, id, StatusExpired, "Discarded after 24 hours without being committed. Upload the file again to import it.")
	}
}

func (s *Service) isActive(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active != nil && s.active.id == id
}

// ---------------------------------------------------------------- persistence

func (s *Service) setStatus(ctx context.Context, id int64, status, message string) error {
	_, err := s.db.W.ExecContext(ctx, `UPDATE imports SET status=?, message=?, updated_at=? WHERE id=?`, status, message, s.now().UnixMilli(), id)
	return err
}

// transition moves an import from one of from to status, atomically.
func (s *Service) transition(ctx context.Context, id int64, status string, from ...string) error {
	ph := strings.TrimSuffix(strings.Repeat("?,", len(from)), ",")
	args := []any{status, s.now().UnixMilli(), id}
	for _, f := range from {
		args = append(args, f)
	}
	res, err := s.db.W.ExecContext(ctx, `UPDATE imports SET status=?, message='', updated_at=? WHERE id=? AND status IN (`+ph+`)`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		imp, err := s.get(ctx, id)
		if err != nil {
			return err
		}
		return stateErr("This import is %s; that action is not possible now.", strings.ReplaceAll(imp.Status, "_", " "))
	}
	return nil
}

// clearStaging deletes staged rows in batches so the single writer is never
// held for long.
func (s *Service) clearStaging(ctx context.Context, id int64) error {
	for {
		res, err := s.db.W.ExecContext(ctx, `DELETE FROM import_rows WHERE import_id=? AND seq IN (SELECT seq FROM import_rows WHERE import_id=? LIMIT 5000)`, id, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
	}
}

// deletePlays removes the plays created by an import, in batches, and
// returns how many were removed. progress may be nil.
func (s *Service) deletePlays(ctx context.Context, id int64, progress *atomic.Int64) (int64, error) {
	var total int64
	for {
		res, err := s.db.W.ExecContext(ctx, `DELETE FROM plays WHERE id IN (SELECT id FROM plays WHERE import_id=? LIMIT 2000)`, id)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return total, nil
		}
		total += n
		if progress != nil {
			progress.Add(n)
		}
	}
}

const importCols = `i.id,i.kind,i.status,i.file_name,i.file_size,i.source_server_id,COALESCE(sv.name,''),i.options,i.mapping,i.summary,i.errors,
	i.error_count,i.message,i.created_by,i.created_at,i.updated_at,i.committed_at,i.rolled_back_at`

func scanImport(row interface{ Scan(...any) error }) (*Import, error) {
	var imp Import
	var kind, opts, mapping, summary, errs string
	if err := row.Scan(&imp.ID, &kind, &imp.Status, &imp.FileName, &imp.FileSize, &imp.SourceServerID, &imp.SourceServerName,
		&opts, &mapping, &summary, &errs, &imp.ErrorCount, &imp.Message, &imp.CreatedBy, &imp.CreatedAt, &imp.UpdatedAt,
		&imp.CommittedAt, &imp.RolledBackAt); err != nil {
		return nil, err
	}
	imp.Kind = Kind(kind)
	_ = json.Unmarshal([]byte(opts), &imp.Options)
	_ = json.Unmarshal([]byte(mapping), &imp.Mapping)
	_ = json.Unmarshal([]byte(summary), &imp.Summary)
	_ = json.Unmarshal([]byte(errs), &imp.Errors)
	if imp.Errors == nil {
		imp.Errors = []RowError{}
	}
	return &imp, nil
}

func (s *Service) get(ctx context.Context, id int64) (*Import, error) {
	imp, err := scanImport(s.db.R.QueryRowContext(ctx, `SELECT `+importCols+` FROM imports i LEFT JOIN servers sv ON sv.id=i.source_server_id WHERE i.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return imp, err
}

func (s *Service) withProgress(imp *Import) *Import {
	s.mu.Lock()
	j := s.active
	s.mu.Unlock()
	if j != nil && j.id == imp.ID {
		imp.Progress = &Progress{Phase: j.phase, Done: j.done.Load(), Total: j.total.Load(), Unit: j.unit}
	}
	return imp
}

// Get returns one import with live progress.
func (s *Service) Get(ctx context.Context, id int64) (*Import, error) {
	imp, err := s.get(ctx, id)
	if err != nil {
		return nil, err
	}
	if imp.Status == StatusCommitted || imp.Status == StatusRollingBack {
		imp.Targets, _ = s.targetsOf(ctx, id)
	}
	return s.withProgress(imp), nil
}

// List returns every import, newest first.
func (s *Service) List(ctx context.Context) ([]*Import, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+importCols+` FROM imports i LEFT JOIN servers sv ON sv.id=i.source_server_id ORDER BY i.id DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Import{}
	for rows.Next() {
		imp, err := scanImport(rows)
		if err != nil {
			return nil, err
		}
		imp.Errors = nil // the list does not need row errors
		out = append(out, s.withProgress(imp))
	}
	return out, rows.Err()
}

// targetsOf lists the servers an import's plays were written to.
func (s *Service) targetsOf(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT DISTINCT server_id FROM plays WHERE import_id=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) openImports(ctx context.Context) (int, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM imports WHERE status IN (?,?,?,?)`, StatusUploaded, StatusAnalyzing, StatusReady, StatusCommitting).Scan(&n)
	return n, err
}

// CreateUpload stores an uploaded file as a new import. The body is streamed
// to disk and never held in memory.
func (s *Service) CreateUpload(ctx context.Context, kind Kind, name string, body io.Reader, actor string) (*Import, error) {
	if !fileKinds[kind] {
		return nil, inputErr("Unknown file source %q.", truncate(string(kind), 40))
	}
	if n, err := s.openImports(ctx); err != nil {
		return nil, err
	} else if n >= maxOpenImports {
		return nil, stateErr("There are already %d unfinished imports. Commit or delete some first.", n)
	}
	name = clean(filepath.Base(strings.ReplaceAll(name, `\`, "/")), 200)
	tmp, err := os.CreateTemp(s.dir, "upload-*.part")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after the rename
	n, err := io.Copy(tmp, io.LimitReader(body, s.MaxUpload+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("receive upload: %w", err)
	}
	if n > s.MaxUpload {
		return nil, ErrTooLarge
	}
	if n == 0 {
		return nil, inputErr("The file is empty.")
	}
	now := s.now().UnixMilli()
	var id int64
	err = s.db.W.QueryRowContext(ctx, `INSERT INTO imports(kind,status,file_name,file_size,created_by,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?) RETURNING id`, string(kind), StatusUploaded, name, n, actor, now, now).Scan(&id)
	if err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, s.filePath(id)); err != nil {
		_, _ = s.db.W.ExecContext(ctx, `DELETE FROM imports WHERE id=?`, id)
		return nil, err
	}
	return s.Get(ctx, id)
}

// Sniff returns the header and first rows of a delimited upload.
func (s *Service) Sniff(ctx context.Context, id int64, delimiter string) (Sniff, error) {
	imp, err := s.get(ctx, id)
	if err != nil {
		return Sniff{}, err
	}
	if imp.Kind != KindGenericCSV {
		return Sniff{}, inputErr("Column preview is only available for CSV files.")
	}
	f, err := os.Open(s.filePath(id))
	if err != nil {
		return Sniff{}, stateErr("The uploaded file is no longer available.")
	}
	defer f.Close()
	sn, err := sniffCSV(f, delimiter)
	if err != nil {
		return sn, inputErr("%s", err.Error())
	}
	return sn, nil
}

// Delete removes an import that is not committed, with its staged rows and
// file. Committed imports must be rolled back first.
func (s *Service) Delete(ctx context.Context, id int64) error {
	imp, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	switch imp.Status {
	case StatusCommitted:
		return stateErr("This import's plays are in your history. Roll it back first.")
	case StatusAnalyzing, StatusCommitting, StatusRollingBack:
		return stateErr("A job is running for this import. Cancel it or wait for it to finish.")
	}
	if err := s.clearStaging(ctx, id); err != nil {
		return err
	}
	_ = os.Remove(s.filePath(id))
	_, err = s.db.W.ExecContext(ctx, `DELETE FROM imports WHERE id=?`, id)
	return err
}

// Cancel stops the running analysis or commit of id. A cancelled commit
// removes every play it had added.
func (s *Service) Cancel(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil || s.active.id != id {
		return stateErr("No job is running for this import.")
	}
	if s.active.phase == StatusRollingBack {
		return stateErr("A rollback cannot be cancelled; it would leave part of the import in your history.")
	}
	s.active.userCancel.Store(true)
	s.active.cancel()
	return nil
}

// run starts fn as the single background job.
func (s *Service) run(id int64, phase, unit string, fn func(ctx context.Context, j *job)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil {
		return errors.New("import service not started")
	}
	if s.active != nil {
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(s.ctx)
	j := &job{id: id, phase: phase, unit: unit, cancel: cancel}
	s.active = j
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			if v := recover(); v != nil {
				s.log.Error("import job panicked", "import_id", id, "panic", v, "stack", string(debug.Stack()))
				_ = s.setStatus(context.Background(), id, StatusFailed, "Internal error; see the server log.")
			}
			s.mu.Lock()
			if s.active == j {
				s.active = nil
			}
			s.mu.Unlock()
			cancel()
		}()
		fn(ctx, j)
	}()
	return nil
}

// shutdown reports whether a job stopped because Waywatch is stopping. The
// next start recovers such imports.
func (s *Service) shutdown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx != nil && s.ctx.Err() != nil
}

// cleanupCtx is used for undo work after a cancel: it survives the job's
// own cancellation but not a shutdown.
func (s *Service) cleanupCtx() (context.Context, context.CancelFunc) {
	s.mu.Lock()
	parent := s.ctx
	s.mu.Unlock()
	return context.WithTimeout(parent, 10*time.Minute)
}
