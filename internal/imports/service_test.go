package imports

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// ---------------------------------------------------------------- fake Silo adapter

// pullFake controls the Silo adapter registered for these tests.
var pullFake = struct {
	mu       sync.Mutex
	support  providers.Support
	plays    []providers.HistoricalPlay
	block    chan struct{} // when set, ImportHistory waits on it or ctx
	sinceArg time.Time
	closed   int
}{support: providers.SupportNative}

type fakeSilo struct{}

// fakeEmby exercises automatic schedules without a live Playback Reporting
// server. It deliberately shares the pull fixture, while advertising Emby.
type fakeEmby struct{ fakeSilo }

type fakePlex struct{ fakeSilo }

func (fakeEmby) Kind() providers.Kind { return providers.KindEmby }
func (fakePlex) Kind() providers.Kind { return providers.KindPlex }

func (fakeSilo) Kind() providers.Kind { return providers.KindSilo }
func (fakeSilo) Info(context.Context) (providers.ServerInfo, error) {
	return providers.ServerInfo{ID: "silo-1", Name: "Silo"}, nil
}
func (fakeSilo) DetectCapabilities(context.Context) (providers.Capabilities, error) {
	pullFake.mu.Lock()
	defer pullFake.mu.Unlock()
	return providers.Capabilities{providers.CapHistoryImport: {Support: pullFake.support, Note: "test note"}}, nil
}
func (fakeSilo) Sessions(context.Context) ([]providers.Session, error) { return nil, nil }
func (fakeSilo) ImportHistory(ctx context.Context, o providers.HistoryImportOptions, emit func(providers.HistoricalPlay) error) error {
	pullFake.mu.Lock()
	plays, block := pullFake.plays, pullFake.block
	pullFake.sinceArg = o.Since
	pullFake.mu.Unlock()
	for _, h := range plays {
		if err := emit(h); err != nil {
			return err
		}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	o.RowError("session x", errors.New("bad row"))
	return nil
}

func (fakeSilo) Close() error {
	pullFake.mu.Lock()
	pullFake.closed++
	pullFake.mu.Unlock()
	return nil
}

func init() {
	providers.Register(providers.Registration{Kind: providers.KindSilo, Name: "Silo (test)",
		New: func(providers.Config) (providers.Provider, error) { return fakeSilo{}, nil }})
	providers.Register(providers.Registration{Kind: providers.KindEmby, Name: "Emby (test)",
		New: func(providers.Config) (providers.Provider, error) { return fakeEmby{}, nil }})
	providers.Register(providers.Registration{Kind: providers.KindPlex, Name: "Plex (test)",
		New: func(providers.Config) (providers.Provider, error) { return fakePlex{}, nil }})
}

// ---------------------------------------------------------------- harness

type testEnv struct {
	t     *testing.T
	ctx   context.Context
	stop  context.CancelFunc
	db    *database.DB
	st    *servers.Store
	svc   *Service
	dir   string
	alice int64 // media user on server 1 with the backup's user id
	bobX  int64 // media user on server 1 named "bob" with another id
}

func allowAll(int64) bool { return true }

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	box, _ := security.NewSecretBox(make([]byte, 32))
	st := servers.NewStore(db, box)
	e := &testEnv{t: t, ctx: ctx, stop: cancel, db: db, st: st, dir: dir}
	sid, err := st.Create(ctx, servers.Input{Name: "Home", Provider: providers.KindJellyfin, URL: "http://192.0.2.5:8096", APIKey: "k"},
		&providers.ServerInfo{ID: "f00dfeedf00dfeedf00dfeedf00dfeed", Name: "Home"}, nil)
	if err != nil || sid != 1 {
		t.Fatalf("server: %d %v", sid, err)
	}
	if _, err := st.Create(ctx, servers.Input{Name: "Silo", Provider: providers.KindSilo, URL: "http://192.0.2.6:8080", APIKey: "k"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	e.alice = e.mediaUser(1, "5d1e0c2b9a8f4e7d8c6b5a4f3e2d1c0b", "Alice")
	e.bobX = e.mediaUser(1, "ffffffffffffffffffffffffffffffff", "bob")
	e.start()
	t.Cleanup(func() {
		e.stop()
		e.svc.Wait()
		db.Close()
	})
	return e
}

func (e *testEnv) start() {
	e.svc = NewService(e.db, e.st, e.dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.svc.now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
	if err := e.svc.Start(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) mediaUser(server int64, remote, name string) int64 {
	var id int64
	if err := e.db.W.QueryRow(`INSERT INTO media_users(server_id,remote_id,name,first_seen_at,last_seen_at) VALUES(?,?,?,0,0) RETURNING id`, server, remote, name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *testEnv) wait(id int64, statuses ...string) *Import {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		imp, err := e.svc.Get(e.ctx, id)
		if err != nil {
			e.t.Fatal(err)
		}
		for _, s := range statuses {
			if imp.Status == s && !e.svc.isActive(id) {
				return imp
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	imp, _ := e.svc.Get(e.ctx, id)
	e.t.Fatalf("import %d is %s (%s), want %v", id, imp.Status, imp.Message, statuses)
	return nil
}

func (e *testEnv) upload(kind Kind, file string) *Import {
	e.t.Helper()
	imp, err := e.svc.CreateUpload(e.ctx, kind, file, bytes.NewReader(readFile(e.t, file)), "admin")
	if err != nil {
		e.t.Fatal(err)
	}
	return imp
}

func (e *testEnv) count(q string, args ...any) int64 {
	e.t.Helper()
	var n int64
	if err := e.db.R.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func ptr(v int64) *int64 { return &v }

const backupServer = "f00dfeedf00dfeedf00dfeedf00dfeed"
const aliceKey = "id:5d1e0c2b9a8f4e7d8c6b5a4f3e2d1c0b"
const bobKey = "id:6e2f1d3c0b9a5f8e9d7c6b5a4f3e2d1c"

// ---------------------------------------------------------------- tests

func TestImportLifecycle(t *testing.T) {
	e := newTestEnv(t)
	imp := e.upload(KindJellystat, "jellystat_backup.synthesized.jsonl")
	if imp.Status != StatusUploaded || imp.FileSize == 0 {
		t.Fatalf("%+v", imp)
	}
	if err := e.svc.Analyze(e.ctx, imp.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	imp = e.wait(imp.ID, StatusReady)
	sum := imp.Summary
	if sum.Rows != 6 || sum.Staged != 3 || sum.Invalid != 2 || sum.DuplicatesInFile != 1 || imp.ErrorCount != 2 || len(imp.Errors) != 2 {
		t.Fatalf("summary %+v errors %v", sum, imp.Errors)
	}
	if sum.WithAddress != 2 || sum.ApproxStart != 3 || *sum.FirstStartedAt != time.Date(2025, 11, 20, 18, 0, 20, 0, time.UTC).UnixMilli() {
		t.Errorf("summary %+v", sum)
	}

	// An existing live play that matches alice's episode a minute later.
	epStart := time.Date(2026, 1, 2, 21, 0, 12, 0, time.UTC).Add(-2412 * time.Second).UnixMilli()
	if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,started_at,last_seen_at,watched_ms,play_method,state,outcome,title,item_type,item_remote_id,user_name,media_user_id)
		VALUES(1,?,?,1000,'direct_play','ended','completed','Pilot','episode','e0000000000000000000000000000001','Alice',?)`, epStart+60_000, epStart, e.alice); err != nil {
		t.Fatal(err)
	}

	p, err := e.svc.Preview(e.ctx, imp.ID, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Servers) != 1 || p.Servers[0].ServerKey != backupServer || p.Servers[0].SuggestedID == nil || *p.Servers[0].SuggestedID != 1 || p.Servers[0].SuggestedBy != "server_id" {
		t.Fatalf("servers %+v", p.Servers)
	}
	if !p.Mapping.SkipProbableDuplicates || p.Mapping.DuplicateWindowMinutes != 5 || !p.CanCreateUsers {
		t.Errorf("defaults %+v", p.Mapping)
	}
	if len(p.Sample) != 3 || p.Sample[0].Play.RemoteAddress != "" {
		t.Errorf("sample must hide addresses until they are opted in: %+v", p.Sample)
	}
	cands := map[string][]Candidate{}
	for _, u := range p.Users {
		cands[u.UserKey] = u.Candidates
		if u.Decision != nil {
			t.Errorf("%s decided without confirmation", u.UserKey)
		}
	}
	if c := cands[aliceKey]; len(c) != 1 || c[0].Match != "id" || c[0].MediaUserID != e.alice {
		t.Errorf("alice candidates %+v", c)
	}
	if c := cands[bobKey]; len(c) != 1 || c[0].Match != "name" || c[0].MediaUserID != e.bobX {
		t.Errorf("bob candidates %+v", c)
	}

	// Nothing is decided: commit is refused.
	var se *StateError
	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); !errors.As(err, &se) {
		t.Fatalf("commit before mapping: %v", err)
	}
	m := p.Mapping
	m.Servers = []ServerDecision{{ServerKey: backupServer, TargetServerID: ptr(1)}}
	m.Users = []UserDecision{{ServerKey: backupServer, UserKey: aliceKey, Action: ActionMap, MediaUserID: ptr(e.alice)}}
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, allowAll); err != nil {
		t.Fatal(err)
	}
	// A name match is only a suggestion: bob is still undecided.
	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); !errors.As(err, &se) || !strings.Contains(se.Msg, "1 left") {
		t.Fatalf("commit with an undecided user: %v", err)
	}

	// Invalid mappings.
	var ie *InputError
	bad := []Mapping{
		{Servers: []ServerDecision{{ServerKey: "nope", TargetServerID: ptr(1)}}},
		{Servers: []ServerDecision{{ServerKey: backupServer, TargetServerID: ptr(99)}}},
		{Servers: []ServerDecision{{ServerKey: backupServer, TargetServerID: ptr(1)}}, Users: []UserDecision{{ServerKey: backupServer, UserKey: aliceKey, Action: ActionMap, MediaUserID: ptr(999)}}},
		{Servers: []ServerDecision{{ServerKey: backupServer, TargetServerID: ptr(1)}}, Users: []UserDecision{{ServerKey: backupServer, UserKey: "id:x", Action: ActionSkip}}},
		{Servers: []ServerDecision{{ServerKey: backupServer}}, Users: []UserDecision{{ServerKey: backupServer, UserKey: aliceKey, Action: ActionCreate}}},
		{DuplicateWindowMinutes: 500},
		{DefaultUserAction: ActionMap},
	}
	for i, b := range bad {
		if err := e.svc.SetMapping(e.ctx, imp.ID, b, allowAll); !errors.As(err, &ie) {
			t.Errorf("bad mapping %d: %v", i, err)
		}
	}
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, func(int64) bool { return false }); !errors.As(err, &ie) {
		t.Errorf("mapping outside scope: %v", err)
	}

	m.Users = append(m.Users, UserDecision{ServerKey: backupServer, UserKey: bobKey, Action: ActionUnlinked})
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, allowAll); err != nil {
		t.Fatal(err)
	}
	d, err := e.svc.Duplicates(e.ctx, imp.ID)
	if err != nil || d.Checked != 3 || d.Probable != 1 || d.Existing != 0 {
		t.Fatalf("duplicates %+v %v", d, err)
	}
	if err := e.svc.Delete(e.ctx, 12345); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete unknown: %v", err)
	}

	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	imp = e.wait(imp.ID, StatusCommitted)
	r := imp.Summary.Result
	if r == nil || r.Imported != 2 || r.ProbableDuplicates != 1 || r.ExistingDuplicates != 0 {
		t.Fatalf("result %+v", r)
	}
	if len(imp.Targets) != 1 || imp.Targets[0] != 1 {
		t.Errorf("targets %v", imp.Targets)
	}
	if n := e.count(`SELECT COUNT(*) FROM import_rows WHERE import_id=?`, imp.ID); n != 0 {
		t.Errorf("staging kept %d rows", n)
	}
	if _, err := os.Stat(e.svc.filePath(imp.ID)); !os.IsNotExist(err) {
		t.Error("uploaded file kept after commit")
	}

	// The committed plays carry provenance and leave unknown values unknown.
	var (
		mu                            *int64
		user, src, prov, ip, endR     string
		stopped, dur, estBytes, pause *int64
		outcome                       *string
	)
	err = e.db.R.QueryRow(`SELECT media_user_id,user_name,source,provenance,ip_address,end_reason,stopped_at,media_duration_ms,est_bytes,outcome,paused_ms
		FROM plays WHERE import_id=? AND import_key='jellystat:1201'`, imp.ID).Scan(&mu, &user, &src, &prov, &ip, &endR, &stopped, &dur, &estBytes, &outcome, &pause)
	if err != nil {
		t.Fatal(err)
	}
	if mu == nil || *mu != e.alice || user != "alice" || src != "import:jellystat" || ip != "" || endR != "imported" {
		t.Errorf("row: mu=%v user=%q src=%q ip=%q end=%q", mu, user, src, ip, endR)
	}
	if stopped != nil || estBytes != nil {
		t.Errorf("unknown stop/bytes were filled in: %v %v", stopped, estBytes)
	}
	var pv map[string]any
	if err := json.Unmarshal([]byte(prov), &pv); err != nil {
		t.Fatal(err)
	}
	if pv["import_id"] != float64(imp.ID) || pv["source_kind"] != string(KindJellystat) || pv["original_id"] != "1201" || pv["start_approximate"] != true {
		t.Errorf("provenance %v", pv)
	}
	if nr, _ := pv["not_recorded"].([]any); len(nr) == 0 {
		t.Errorf("provenance must list what the source did not record: %v", pv)
	}
	var bobMU *int64
	if err := e.db.R.QueryRow(`SELECT media_user_id FROM plays WHERE import_id=? AND user_name='bob'`, imp.ID).Scan(&bobMU); err != nil || bobMU != nil {
		t.Errorf("bob must stay unlinked: %v %v", bobMU, err)
	}
	if err := e.svc.Delete(e.ctx, imp.ID); !errors.As(err, &se) {
		t.Errorf("delete committed import: %v", err)
	}

	// Importing the same backup again finds every row already imported.
	again := e.upload(KindJellystat, "jellystat_backup.synthesized.jsonl")
	if err := e.svc.Analyze(e.ctx, again.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	e.wait(again.ID, StatusReady)
	m2 := Mapping{Servers: m.Servers, DefaultUserAction: ActionUnlinked, DuplicateWindowMinutes: 5, SkipProbableDuplicates: true}
	if err := e.svc.SetMapping(e.ctx, again.ID, m2, allowAll); err != nil {
		t.Fatal(err)
	}
	if d, _ := e.svc.Duplicates(e.ctx, again.ID); d.Existing != 2 || d.Probable != 1 {
		t.Errorf("re-import duplicates %+v", d)
	}
	if err := e.svc.Commit(e.ctx, again.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	if r := e.wait(again.ID, StatusCommitted).Summary.Result; r.Imported != 0 || r.ExistingDuplicates != 2 {
		t.Errorf("re-import result %+v", r)
	}

	// Rollback removes exactly the first import's plays.
	if err := e.svc.Rollback(e.ctx, imp.ID, func(int64) bool { return false }); !errors.As(err, &ie) {
		t.Errorf("rollback outside scope: %v", err)
	}
	if err := e.svc.Rollback(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	rb := e.wait(imp.ID, StatusRolledBack)
	if rb.Summary.Result.RolledBack != 2 || rb.RolledBackAt == nil {
		t.Errorf("rollback %+v", rb.Summary.Result)
	}
	if n := e.count(`SELECT COUNT(*) FROM plays`); n != 1 {
		t.Errorf("%d plays left, want the live one", n)
	}
	if err := e.svc.Rollback(e.ctx, imp.ID, allowAll); !errors.As(err, &se) {
		t.Errorf("second rollback: %v", err)
	}
	if err := e.svc.Delete(e.ctx, imp.ID); err != nil {
		t.Errorf("delete rolled back: %v", err)
	}
	list, _ := e.svc.List(e.ctx)
	if len(list) != 1 || list[0].ID != again.ID {
		t.Errorf("list %+v", list)
	}
}

func TestServerPullClosesEphemeralProvider(t *testing.T) {
	e := newTestEnv(t)
	pullFake.mu.Lock()
	pullFake.plays = nil
	pullFake.closed = 0
	pullFake.mu.Unlock()
	imp, err := e.svc.CreatePull(e.ctx, 2, Options{}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusReady)
	pullFake.mu.Lock()
	closed := pullFake.closed
	pullFake.mu.Unlock()
	if closed != 2 {
		t.Fatalf("provider Close calls = %d, want 2", closed)
	}
}

func TestCreatePullDoesNotLeaveUploadedImportWhenBusy(t *testing.T) {
	e := newTestEnv(t)
	block := make(chan struct{})
	pullFake.mu.Lock()
	pullFake.block = block
	pullFake.plays = nil
	pullFake.mu.Unlock()
	first, err := e.svc.CreatePull(e.ctx, 2, Options{}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	for !e.svc.isActive(first.ID) {
		time.Sleep(time.Millisecond)
	}
	if _, err := e.svc.CreatePull(e.ctx, 2, Options{}, "admin"); err == nil {
		t.Fatal("second pull started while first active")
	}
	if got := e.count(`SELECT count(*) FROM imports WHERE status=?`, StatusUploaded); got != 0 {
		t.Fatalf("uploaded imports left after busy pull: %d", got)
	}
	close(block)
	e.wait(first.ID, StatusReady)
	pullFake.mu.Lock()
	pullFake.block = nil
	pullFake.mu.Unlock()
}

func TestCreateUserAndAddresses(t *testing.T) {
	e := newTestEnv(t)
	imp := e.upload(KindJellystat, "jellystat_backup.synthesized.jsonl")
	if err := e.svc.Analyze(e.ctx, imp.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusReady)
	m := Mapping{
		Servers: []ServerDecision{{ServerKey: backupServer, TargetServerID: ptr(1)}},
		Users: []UserDecision{
			{ServerKey: backupServer, UserKey: aliceKey, Action: ActionSkip},
			{ServerKey: backupServer, UserKey: bobKey, Action: ActionCreate},
		},
		IncludeAddresses: true,
	}
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, allowAll); err != nil {
		t.Fatal(err)
	}
	// The privacy setting applies to imported addresses too.
	e.svc.AddressFilter = func(a string) string { return "net:" + a }
	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	r := e.wait(imp.ID, StatusCommitted).Summary.Result
	if r.Imported != 1 || r.SkippedUsers != 2 || r.UsersCreated != 1 {
		t.Fatalf("result %+v", r)
	}
	var name, ip string
	if err := e.db.R.QueryRow(`SELECT mu.name, p.ip_address FROM plays p JOIN media_users mu ON mu.id=p.media_user_id WHERE p.import_id=?`, imp.ID).Scan(&name, &ip); err != nil {
		t.Fatal(err)
	}
	if name != "bob" || ip != "net:192.0.2.44" {
		t.Errorf("created user %q ip %q", name, ip)
	}
	if n := e.count(`SELECT COUNT(*) FROM media_users WHERE server_id=1 AND remote_id='6e2f1d3c0b9a5f8e9d7c6b5a4f3e2d1c'`); n != 1 {
		t.Errorf("media user created %d times", n)
	}
}

func TestOptionValidation(t *testing.T) {
	e := newTestEnv(t)
	var ie *InputError
	tsv := e.upload(KindPlaybackReporting, "playback_reporting_backup.synthesized.tsv")
	if err := e.svc.Analyze(e.ctx, tsv.ID, Options{}); !errors.As(err, &ie) || !strings.Contains(ie.Msg, "time zone") {
		t.Errorf("TSV without a time zone: %v", err)
	}
	if err := e.svc.Analyze(e.ctx, tsv.ID, Options{TimeZone: "Mars/Olympus"}); err == nil {
		t.Error("unknown time zone accepted")
	}
	csv := e.upload(KindGenericCSV, "generic.synthesized.csv")
	if err := e.svc.Analyze(e.ctx, csv.ID, Options{}); !errors.As(err, &ie) {
		t.Errorf("CSV without columns: %v", err)
	}
	sn, err := e.svc.Sniff(e.ctx, csv.ID, "")
	if err != nil || sn.Delimiter != ";" {
		t.Fatalf("sniff %+v %v", sn, err)
	}
	if err := e.svc.Analyze(e.ctx, csv.ID, Options{TimeZone: "America/New_York", CSV: genericOptions()}); err != nil {
		t.Fatal(err)
	}
	got := e.wait(csv.ID, StatusReady)
	if got.Summary.Staged != 3 || got.ErrorCount != 1 {
		t.Errorf("csv summary %+v", got.Summary)
	}
	// Users without ids cannot be created on the server.
	m := Mapping{Servers: []ServerDecision{{ServerKey: "", TargetServerID: ptr(1)}}, Users: []UserDecision{{ServerKey: "", UserKey: "name:alice", Action: ActionCreate}}}
	if err := e.svc.SetMapping(e.ctx, csv.ID, m, allowAll); !errors.As(err, &ie) {
		t.Errorf("create a user without id: %v", err)
	}
	p, _ := e.svc.Preview(e.ctx, csv.ID, allowAll)
	if len(p.Servers) != 1 || p.Servers[0].SuggestedBy != "" {
		t.Errorf("preview %+v", p.Servers)
	}

	if _, err := e.svc.CreateUpload(e.ctx, KindServerPull, "x", strings.NewReader("x"), "admin"); err == nil {
		t.Error("upload of a pull kind accepted")
	}
	e.svc.MaxUpload = 10
	if _, err := e.svc.CreateUpload(e.ctx, KindJellystat, "big", strings.NewReader(strings.Repeat("x", 11)), "admin"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized upload: %v", err)
	}
	entries, _ := os.ReadDir(e.svc.dir)
	for _, de := range entries {
		if !strings.HasSuffix(de.Name(), ".upload") {
			t.Errorf("leftover temp file %s", de.Name())
		}
	}
}

func TestServerPull(t *testing.T) {
	e := newTestEnv(t)
	start := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)
	pullFake.mu.Lock()
	pullFake.support = providers.SupportNative
	pullFake.plays = []providers.HistoricalPlay{
		{Key: "silo:a", SourceID: "a", Source: "silo", UserID: "u1", UserName: "carol", StartedAt: start, StoppedAt: start.Add(time.Hour), WatchedMS: 3_000_000,
			Item: providers.MediaItem{ID: "i1", Title: "Film", Type: providers.ItemMovie}},
		{Key: "silo:b", SourceID: "b", Source: "silo", UserID: "u1", UserName: "carol", StartedAt: start.Add(24 * time.Hour), WatchedMS: 10,
			Item: providers.MediaItem{ID: "i2", Title: "Other"}},
	}
	pullFake.block = nil
	pullFake.mu.Unlock()

	imp, err := e.svc.CreatePull(e.ctx, 2, Options{Since: start.Add(-time.Hour).UnixMilli()}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	imp = e.wait(imp.ID, StatusReady)
	if imp.Summary.Staged != 2 || imp.ErrorCount != 1 || imp.SourceServerName != "Silo" {
		t.Fatalf("%+v", imp)
	}
	pullFake.mu.Lock()
	since := pullFake.sinceArg
	pullFake.mu.Unlock()
	if !since.Equal(start.Add(-time.Hour)) {
		t.Errorf("since %v", since)
	}
	p, err := e.svc.Preview(e.ctx, imp.ID, allowAll)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Servers) != 1 || p.Servers[0].ServerKey != "server:2" || p.Servers[0].SuggestedBy != "source" {
		t.Errorf("servers %+v", p.Servers)
	}

	// Cancelling a running analysis returns the import to uploaded.
	block := make(chan struct{})
	pullFake.mu.Lock()
	pullFake.block = block
	pullFake.mu.Unlock()
	if err := e.svc.Analyze(e.ctx, imp.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Analyze(e.ctx, imp.ID, Options{}); err == nil {
		t.Error("second job started while one runs")
	}
	if err := e.svc.Cancel(imp.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.wait(imp.ID, StatusUploaded); !strings.Contains(got.Message, "cancelled") {
		t.Errorf("message %q", got.Message)
	}
	if n := e.count(`SELECT COUNT(*) FROM import_rows WHERE import_id=?`, imp.ID); n != 0 {
		t.Errorf("cancelled analysis left %d staged rows", n)
	}
	close(block)

	// A server that cannot provide history is refused before an import is created.
	pullFake.mu.Lock()
	pullFake.support = providers.SupportUnavailable
	pullFake.block = nil
	pullFake.mu.Unlock()
	var ie *InputError
	if _, err := e.svc.CreatePull(e.ctx, 2, Options{}, "admin"); !errors.As(err, &ie) || !strings.Contains(ie.Msg, "test note") {
		t.Errorf("unsupported server: %v", err)
	}
	// Jellyfin and Emby store local times: a time zone is required.
	if _, err := e.svc.CreatePull(e.ctx, 1, Options{}, "admin"); !errors.As(err, &ie) {
		t.Errorf("pull without time zone: %v", err)
	}
	if list, _ := e.svc.List(e.ctx); len(list) != 1 {
		t.Errorf("%d imports, want 1", len(list))
	}
}

// A title that was opened but not watched is imported as a short attempt.
func TestImportMarksShortPlays(t *testing.T) {
	e := newTestEnv(t)
	start := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)
	play := func(id string, watched time.Duration) providers.HistoricalPlay {
		return providers.HistoricalPlay{Key: "silo:" + id, SourceID: id, Source: "silo", UserName: "carol", StartedAt: start, StoppedAt: start.Add(time.Hour),
			WatchedMS: watched.Milliseconds(), Item: providers.MediaItem{ID: id, DurationMS: (2 * time.Hour).Milliseconds(), Title: id, Type: providers.ItemMovie}}
	}
	pullFake.mu.Lock()
	pullFake.support, pullFake.block = providers.SupportNative, nil
	pullFake.plays = []providers.HistoricalPlay{play("opened", 0), play("watched", 50*time.Minute)}
	pullFake.mu.Unlock()
	imp, err := e.svc.CreatePull(e.ctx, 2, Options{}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusReady)
	m := Mapping{Servers: []ServerDecision{{ServerKey: "server:2", TargetServerID: ptr(2)}}, DefaultUserAction: ActionUnlinked}
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, allowAll); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	e.wait(imp.ID, StatusCommitted)
	for title, state := range map[string]string{"opened": "short", "watched": "ended"} {
		if n := e.count(`SELECT COUNT(*) FROM plays WHERE title=? AND state=?`, title, state); n != 1 {
			t.Errorf("%s: %d plays with state %s, want 1", title, n, state)
		}
	}
}

func TestCancelledCommitRemovesPlays(t *testing.T) {
	e := newTestEnv(t)
	// Enough rows for several batches.
	var buf bytes.Buffer
	buf.WriteString("When;What;RowId\n")
	for i := 0; i < 3*batchSize; i++ {
		buf.WriteString(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format("2006-01-02 15:04:05"))
		buf.WriteString(";Title " + strings.Repeat("x", i%7) + ";r" + strconv.Itoa(i) + "\n")
	}
	imp, err := e.svc.CreateUpload(e.ctx, KindGenericCSV, "big.csv", &buf, "admin")
	if err != nil {
		t.Fatal(err)
	}
	o := &CSVOptions{Delimiter: ";", TimeFormat: "local", DurationUnit: "s", Columns: map[string]string{"started_at": "When", "title": "What", "source_id": "RowId"}}
	if err := e.svc.Analyze(e.ctx, imp.ID, Options{TimeZone: "UTC", CSV: o}); err != nil {
		t.Fatal(err)
	}
	if got := e.wait(imp.ID, StatusReady); got.Summary.Staged != 3*batchSize {
		t.Fatalf("staged %d", got.Summary.Staged)
	}
	m := Mapping{Servers: []ServerDecision{{ServerKey: "", TargetServerID: ptr(1)}}, DefaultUserAction: ActionUnlinked}
	if err := e.svc.SetMapping(e.ctx, imp.ID, m, allowAll); err != nil {
		t.Fatal(err)
	}

	// Simulate a restart in the middle of a commit: status committing with
	// some plays already written.
	if _, err := e.db.W.Exec(`UPDATE imports SET status='committing' WHERE id=?`, imp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`INSERT INTO plays(server_id,started_at,last_seen_at,state,outcome,title,item_type,import_id,import_key,source)
		VALUES(1,1,1,'ended','unknown','x','other',?,'csv:id:partial','import:csv')`, imp.ID); err != nil {
		t.Fatal(err)
	}
	e.stop()
	e.svc.Wait()
	e.ctx, e.stop = context.WithCancel(context.Background())
	e.start()
	if got, _ := e.svc.Get(e.ctx, imp.ID); got.Status != StatusReady {
		t.Fatalf("after restart: %s", got.Status)
	}
	if n := e.count(`SELECT COUNT(*) FROM plays WHERE import_id=?`, imp.ID); n != 0 {
		t.Fatalf("restart kept %d partial plays", n)
	}

	// Commit and cancel; whatever was written is removed again.
	if err := e.svc.Commit(e.ctx, imp.ID, allowAll); err != nil {
		t.Fatal(err)
	}
	_ = e.svc.Cancel(imp.ID) // may race with a fast commit
	got := e.wait(imp.ID, StatusReady, StatusCommitted)
	n := e.count(`SELECT COUNT(*) FROM plays WHERE import_id=?`, imp.ID)
	t.Logf("commit ended as %s with %d plays", got.Status, n)
	switch got.Status {
	case StatusReady:
		if n != 0 || !strings.Contains(got.Message, "cancelled") {
			t.Errorf("cancelled commit kept %d plays (%s)", n, got.Message)
		}
	case StatusCommitted:
		if n != 3*batchSize {
			t.Errorf("committed %d plays", n)
		}
	}
}

func TestExpire(t *testing.T) {
	e := newTestEnv(t)
	imp := e.upload(KindJellystat, "jellystat_backup.synthesized.jsonl")
	if _, err := e.db.W.Exec(`UPDATE imports SET updated_at=? WHERE id=?`, e.svc.now().Add(-48*time.Hour).UnixMilli(), imp.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.expire(e.ctx)
	got, _ := e.svc.Get(e.ctx, imp.ID)
	if got.Status != StatusExpired {
		t.Errorf("status %s", got.Status)
	}
	if _, err := os.Stat(e.svc.filePath(imp.ID)); !os.IsNotExist(err) {
		t.Error("expired upload kept")
	}
}
