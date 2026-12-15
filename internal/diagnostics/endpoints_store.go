package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// Endpoint is a configured test endpoint.
type Endpoint struct {
	ID           int64          `json:"id"`
	ServerID     int64          `json:"server_id"`
	Label        string         `json:"label"`
	Kind         string         `json:"kind"`
	URL          string         `json:"url"`
	TestPath     string         `json:"test_path"`
	Limits       Limits         `json:"limits"`
	AllowPrivate bool           `json:"allow_private"`
	CreatedAt    int64          `json:"created_at"`
	UpdatedAt    int64          `json:"updated_at"`
	LastResult   *ResultSummary `json:"last_result"`
}

// ResultSummary is a stored result without its body.
type ResultSummary struct {
	ID   int64 `json:"id"`
	TS   int64 `json:"ts"`
	OK   bool  `json:"ok"`
	Body any   `json:"result,omitempty"`
}

// EndpointKinds are the allowed endpoint kinds.
var EndpointKinds = []string{"public", "cdn", "origin", "proxy", "other"}

// EndpointInput creates or replaces an endpoint.
type EndpointInput struct {
	ServerID int64  `json:"server_id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	TestPath string `json:"test_path"`
	Limits   Limits `json:"limits"`
}

// ValidationError is a user-facing input problem.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// ErrNotFound is returned for unknown endpoints and plays.
var ErrNotFound = errors.New("not found")

// Validate normalizes the input.
func (in *EndpointInput) Validate() error {
	in.Label = strings.TrimSpace(in.Label)
	if in.Label == "" || utf8.RuneCountInString(in.Label) > 100 {
		return invalid("label must be 1 to 100 characters")
	}
	if in.Kind == "" {
		in.Kind = "public"
	}
	ok := false
	for _, k := range EndpointKinds {
		ok = ok || k == in.Kind
	}
	if !ok {
		return invalid("kind must be one of %s", strings.Join(EndpointKinds, ", "))
	}
	in.URL = strings.TrimSpace(in.URL)
	u, err := url.Parse(in.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return invalid("url must be an absolute http:// or https:// URL")
	}
	if u.User != nil {
		return invalid("url must not contain a username or password")
	}
	if u.Fragment != "" || len(in.URL) > 1000 {
		return invalid("url must not contain a fragment and must be at most 1000 characters")
	}
	in.TestPath = strings.TrimSpace(in.TestPath)
	if in.TestPath != "" {
		if !strings.HasPrefix(in.TestPath, "/") || strings.HasPrefix(in.TestPath, "//") || strings.Contains(in.TestPath, "\\") || len(in.TestPath) > 1000 {
			return invalid("test_path must be a path on the endpoint's host starting with /, for example /diag/test-64mb.bin")
		}
		tu, err := u.Parse(in.TestPath)
		if err != nil || tu.Host != u.Host || tu.Fragment != "" {
			return invalid("test_path must stay on the endpoint's host")
		}
	}
	if err := in.Limits.Normalize(); err != nil {
		return invalid("%s", err.Error())
	}
	return nil
}

const epCols = `id,server_id,label,kind,url,test_path,max_bytes,max_seconds,parallel,max_mbps,allow_private,created_at,updated_at`

func scanEndpoint(row interface{ Scan(...any) error }) (*Endpoint, error) {
	var e Endpoint
	if err := row.Scan(&e.ID, &e.ServerID, &e.Label, &e.Kind, &e.URL, &e.TestPath, &e.Limits.MaxBytes, &e.Limits.MaxSeconds,
		&e.Limits.Parallel, &e.Limits.MaxMbps, &e.AllowPrivate, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return nil, err
	}
	return &e, nil
}

// Endpoints lists endpoints, optionally of one server or within a scope.
func (s *Service) Endpoints(ctx context.Context, serverID int64, scope []int64) ([]*Endpoint, error) {
	q := `SELECT ` + epCols + ` FROM diag_endpoints`
	var where []string
	var args []any
	if serverID > 0 {
		where, args = append(where, "server_id=?"), append(args, serverID)
	}
	if scope != nil {
		w, a := inScope("server_id", scope)
		where, args = append(where, w), append(args, a...)
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.db.R.QueryContext(ctx, q+` ORDER BY server_id, label COLLATE NOCASE`, args...)
	if err != nil {
		return nil, err
	}
	out := []*Endpoint{}
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, e := range out {
		var r ResultSummary
		var body string
		err := s.db.R.QueryRowContext(ctx, `SELECT id, ts, ok, result FROM diag_endpoint_results WHERE endpoint_id=? ORDER BY ts DESC, id DESC LIMIT 1`, e.ID).Scan(&r.ID, &r.TS, &r.OK, &body)
		if err == nil {
			var v any
			if json.Unmarshal([]byte(body), &v) == nil {
				r.Body = v
			}
			e.LastResult = &r
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return out, nil
}

// Endpoint returns one endpoint.
func (s *Service) Endpoint(ctx context.Context, id int64) (*Endpoint, error) {
	e, err := scanEndpoint(s.db.R.QueryRowContext(ctx, `SELECT `+epCols+` FROM diag_endpoints WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return e, err
}

const maxEndpointsPerServer = 20

// CreateEndpoint stores an endpoint. allowPrivate must only be true when
// the caller may add media servers.
func (s *Service) CreateEndpoint(ctx context.Context, in EndpointInput, allowPrivate bool) (*Endpoint, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	if _, err := s.servers.Get(ctx, in.ServerID); err != nil {
		return nil, invalid("server %d does not exist", in.ServerID)
	}
	var n int
	if err := s.db.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM diag_endpoints WHERE server_id=?`, in.ServerID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= maxEndpointsPerServer {
		return nil, invalid("a server can have at most %d test endpoints", maxEndpointsPerServer)
	}
	now := s.now().UnixMilli()
	res, err := s.db.W.ExecContext(ctx, `INSERT INTO diag_endpoints(server_id,label,kind,url,test_path,max_bytes,max_seconds,parallel,max_mbps,allow_private,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, in.ServerID, in.Label, in.Kind, in.URL, in.TestPath, in.Limits.MaxBytes, in.Limits.MaxSeconds,
		in.Limits.Parallel, in.Limits.MaxMbps, allowPrivate, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.Endpoint(ctx, id)
}

// UpdateEndpoint replaces an endpoint. The server cannot change.
func (s *Service) UpdateEndpoint(ctx context.Context, id int64, in EndpointInput, allowPrivate bool) (*Endpoint, error) {
	old, err := s.Endpoint(ctx, id)
	if err != nil {
		return nil, err
	}
	in.ServerID = old.ServerID
	if err := in.Validate(); err != nil {
		return nil, err
	}
	_, err = s.db.W.ExecContext(ctx, `UPDATE diag_endpoints SET label=?, kind=?, url=?, test_path=?, max_bytes=?, max_seconds=?, parallel=?, max_mbps=?, allow_private=?, updated_at=? WHERE id=?`,
		in.Label, in.Kind, in.URL, in.TestPath, in.Limits.MaxBytes, in.Limits.MaxSeconds, in.Limits.Parallel, in.Limits.MaxMbps, allowPrivate, s.now().UnixMilli(), id)
	if err != nil {
		return nil, err
	}
	return s.Endpoint(ctx, id)
}

// DeleteEndpoint removes an endpoint and its results.
func (s *Service) DeleteEndpoint(ctx context.Context, id int64) error {
	res, err := s.db.W.ExecContext(ctx, `DELETE FROM diag_endpoints WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Results returns stored results of an endpoint, newest first.
func (s *Service) Results(ctx context.Context, endpointID int64, limit int) ([]ResultSummary, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, ts, ok, result FROM diag_endpoint_results WHERE endpoint_id=? ORDER BY ts DESC, id DESC LIMIT ?`, endpointID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResultSummary{}
	for rows.Next() {
		var r ResultSummary
		var body string
		if err := rows.Scan(&r.ID, &r.TS, &r.OK, &body); err != nil {
			return nil, err
		}
		var v any
		if json.Unmarshal([]byte(body), &v) == nil {
			r.Body = v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ErrBusy is returned when a test of the same endpoint is running or the
// global concurrency limit is reached; ErrTooSoon when the endpoint was
// tested moments ago.
var (
	ErrBusy    = errors.New("a test is already running")
	ErrTooSoon = errors.New("this endpoint was tested moments ago")
)

// RunEndpoint runs a bounded test and stores the result.
func (s *Service) RunEndpoint(ctx context.Context, id int64) (*Result, error) {
	e, err := s.Endpoint(ctx, id)
	if err != nil {
		return nil, err
	}
	s.runMu.Lock()
	if s.running[id] {
		s.runMu.Unlock()
		return nil, ErrBusy
	}
	if last, ok := s.lastRun[id]; ok && s.now().Sub(last) < s.opts.RunCooldown {
		s.runMu.Unlock()
		return nil, ErrTooSoon
	}
	select {
	case s.runSem <- struct{}{}:
	default:
		s.runMu.Unlock()
		return nil, ErrBusy
	}
	s.running[id] = true
	s.lastRun[id] = s.now()
	s.runMu.Unlock()
	defer func() {
		<-s.runSem
		s.runMu.Lock()
		delete(s.running, id)
		s.runMu.Unlock()
	}()

	var ca string
	_ = s.db.R.QueryRowContext(ctx, `SELECT ca_cert_pem FROM servers WHERE id=?`, e.ServerID).Scan(&ca)
	res := s.runner.Run(ctx, Target{URL: e.URL, TestPath: e.TestPath, AllowPrivate: e.AllowPrivate, ExtraCAPEM: ca, Limits: e.Limits})
	body, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	// Store with a fresh context so a client that disconnects mid-test
	// still leaves a record of the run.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.db.W.ExecContext(sctx, `INSERT INTO diag_endpoint_results(endpoint_id,ts,ok,result) VALUES(?,?,?,?)`, id, res.StartedAt, res.OK, string(body)); err != nil {
		return nil, err
	}
	_, _ = s.db.W.ExecContext(sctx, `DELETE FROM diag_endpoint_results WHERE endpoint_id=? AND id NOT IN (SELECT id FROM diag_endpoint_results WHERE endpoint_id=? ORDER BY ts DESC, id DESC LIMIT ?)`,
		id, id, s.opts.ResultsPerEndpoint)
	return res, nil
}

func inScope(col string, scope []int64) (string, []any) {
	ph := []string{"0"}
	args := []any{}
	for _, id := range scope {
		ph = append(ph, "?")
		args = append(args, id)
	}
	return col + " IN (" + strings.Join(ph, ",") + ")", args
}
