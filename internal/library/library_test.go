package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/retention"
	"github.com/TaakoOfficial/waywatch/internal/security"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// ---------------------------------------------------------------- fakes

type fakeLister struct {
	mu        sync.Mutex
	libs      []providers.Library
	items     map[string][]providers.LibraryItem // by library id
	failAfter int                                // fail the call after this many successful page calls (0 = never)
	calls     int
	limits    []int
	changed   map[string][]providers.LibraryItem // returned for a ChangedSince listing
	sinces    []time.Time
	noLibs    bool
	// totalEveryPage repeats Total on every page, as Jellyfin 10.11 does.
	totalEveryPage bool
}

func (f *fakeLister) Kind() providers.Kind { return providers.KindJellyfin }
func (f *fakeLister) Info(context.Context) (providers.ServerInfo, error) {
	return providers.ServerInfo{}, nil
}
func (f *fakeLister) DetectCapabilities(context.Context) (providers.Capabilities, error) {
	return nil, nil
}
func (f *fakeLister) Sessions(context.Context) ([]providers.Session, error) { return nil, nil }
func (f *fakeLister) Libraries(context.Context) ([]providers.Library, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]providers.Library(nil), f.libs...), nil
}

func (f *fakeLister) LibraryItems(_ context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.limits = append(f.limits, req.Limit)
	if f.failAfter > 0 && f.calls > f.failAfter {
		return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrUnreachable, Op: "items", Hint: "The server did not answer."}
	}
	all, ok := f.items[req.LibraryID]
	if !req.ChangedSince.IsZero() {
		f.sinces = append(f.sinces, req.ChangedSince)
		all, ok = f.changed[req.LibraryID], true
	}
	if !ok {
		return providers.LibraryItemsPage{}, &providers.Error{Kind: providers.ErrNotFound, Op: "items"}
	}
	off := 0
	if req.Cursor != "" {
		off, _ = strconv.Atoi(req.Cursor)
	}
	end := min(off+req.Limit, len(all))
	page := providers.LibraryItemsPage{Items: append([]providers.LibraryItem(nil), all[off:end]...)}
	if end < len(all) {
		page.Next = strconv.Itoa(end)
	}
	if off == 0 || f.totalEveryPage {
		n := int64(len(all))
		page.Total = &n
	}
	return page, nil
}

func (f *fakeLister) set(lib string, items ...providers.LibraryItem) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[lib] = items
}

type source struct {
	prov     map[int64]providers.Provider
	slots    chan struct{}
	inFlight atomic.Int64
	maxSeen  atomic.Int64
	acquired atomic.Int64
}

func (s *source) Provider(id int64) (providers.Provider, error) {
	if p, ok := s.prov[id]; ok {
		return p, nil
	}
	return nil, errors.New("not connected")
}

func (s *source) Acquire(ctx context.Context) (func(), bool) {
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	s.acquired.Add(1)
	n := s.inFlight.Add(1)
	for {
		m := s.maxSeen.Load()
		if n <= m || s.maxSeen.CompareAndSwap(m, n) {
			break
		}
	}
	return func() { s.inFlight.Add(-1); <-s.slots }, true
}

// ---------------------------------------------------------------- harness

type harness struct {
	t    *testing.T
	ctx  context.Context
	db   *database.DB
	svc  *Service
	srv  *servers.Store
	src  *source
	hub  *events.Hub
	sub  *events.Subscription
	fake *fakeLister
	id   int64
	now  time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, _ := security.NewSecretBox(make([]byte, 32))
	st := servers.NewStore(db, box)
	caps := providers.Capabilities{
		providers.CapLibraryItems: {Support: providers.SupportNative},
		providers.CapLibraries:    {Support: providers.SupportNative},
	}
	id, err := st.Create(ctx, servers.Input{Name: "Home", Provider: providers.KindJellyfin, URL: "http://192.168.1.5:8096", APIKey: "k"}, nil, caps)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeLister{
		libs:  []providers.Library{{ID: "movies", Name: "Movies", Kind: "movies"}, {ID: "shows", Name: "Shows", Kind: "tvshows"}},
		items: map[string][]providers.LibraryItem{"movies": nil, "shows": nil},
	}
	src := &source{prov: map[int64]providers.Provider{id: fake}, slots: make(chan struct{}, 2)}
	hub := events.NewHub()
	h := &harness{t: t, ctx: ctx, db: db, srv: st, src: src, hub: hub, fake: fake, id: id, now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	h.sub = hub.Subscribe(16, func(e events.Event) bool { return e.Topic == events.TopicLibraryAdded })
	t.Cleanup(h.sub.Close)
	h.svc = New(db, st, src, hub, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{PageSize: 2, PageDelay: -1})
	h.svc.now = func() time.Time { return h.now }
	return h
}

func movie(id, title string, year int, size int64, genres ...string) providers.LibraryItem {
	return providers.LibraryItem{ID: id, Type: providers.ItemMovie, Title: title, Year: &year, SizeBytes: &size,
		AddedAt: time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC), Width: 1920, Height: 1080, VideoCodec: "h264", Container: "mkv",
		AudioCodecs: []string{"aac"}, Genres: genres, ProviderIDs: providers.ProviderIDs{IMDb: "tt" + id}}
}

func episode(id, series, title string, s, e int) providers.LibraryItem {
	return providers.LibraryItem{ID: id, Type: providers.ItemEpisode, Title: title, ParentID: series, ParentTitle: "Show " + series,
		SeasonNumber: &s, EpisodeNumber: &e, Width: 3840, Height: 2160, VideoCodec: "hevc", HDR: "HDR10", Container: "mkv"}
}

// run performs one manual pass and advances the clock.
func (h *harness) run() {
	h.t.Helper()
	h.svc.RunNow(h.id)
	h.svc.runDue(h.ctx)
	h.now = h.now.Add(time.Hour)
}

func (h *harness) state() *SyncState {
	h.t.Helper()
	st, err := h.svc.state(h.ctx, h.id)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

func (h *harness) count(q string, args ...any) int64 {
	h.t.Helper()
	var n int64
	if err := h.db.R.QueryRow(q, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) digest() *AddedDigest {
	select {
	case e := <-h.sub.C:
		d := e.Data.(*AddedDigest)
		return d
	default:
		return nil
	}
}

// ---------------------------------------------------------------- tests

func TestFirstPassIsABaselineWithoutEvents(t *testing.T) {
	h := newHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100, "Drama"), movie("m2", "Beta", 2002, 200), movie("m3", "Gamma", 2003, 300))
	h.fake.set("shows", providers.LibraryItem{ID: "s1", Type: providers.ItemSeries, Title: "Show s1", Genres: []string{"Comedy"}},
		episode("e1", "s1", "Pilot", 1, 1))
	h.run()

	st := h.state()
	if st.LastCompleteAt == nil || st.BaselineAt == nil || st.Running || st.CompletePasses != 1 || st.LastError != "" {
		t.Fatalf("state after first pass: %+v", st)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items`); n != 5 {
		t.Fatalf("items = %d, want 5", n)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_item_events`); n != 0 {
		t.Fatalf("baseline recorded %d events", n)
	}
	if d := h.digest(); d != nil {
		t.Fatalf("baseline published a digest: %+v", d)
	}
	// Small pages: every request asked for PageSize items, and every page
	// took one shared slot (plus one for the library list).
	for _, l := range h.fake.limits {
		if l != 2 {
			t.Fatalf("page limit %d, want 2", l)
		}
	}
	if got := h.src.acquired.Load(); got != int64(h.fake.calls)+1 {
		t.Fatalf("acquired %d slots for %d pages", got, h.fake.calls)
	}
	if h.src.maxSeen.Load() != 1 {
		t.Fatalf("held %d slots at once, want 1", h.src.maxSeen.Load())
	}
	var res string
	_ = h.db.R.QueryRow(`SELECT resolution FROM library_items WHERE remote_id='e1'`).Scan(&res)
	if res != "4K" {
		t.Fatalf("resolution = %q", res)
	}
}

func TestLaterPassesRecordAdditionsRemovalsAndDigest(t *testing.T) {
	h := newHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100), movie("m2", "Beta", 2002, 200))
	h.run()

	// m3 and an episode are added; m2 disappears.
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100), movie("m3", "Gamma", 2003, 300))
	h.fake.set("shows", episode("e1", "s1", "Pilot", 1, 1))
	h.run()
	d := h.digest()
	if d == nil || d.Count != 2 || d.Movies != 1 || d.Episodes != 1 || d.Series != 1 || len(d.Items) != 2 || d.ServerName != "Home" {
		t.Fatalf("digest = %+v", d)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_item_events WHERE kind='added'`); n != 2 {
		t.Fatalf("added events = %d", n)
	}
	// Missing once is not removed yet.
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE removed_at IS NOT NULL`); n != 0 {
		t.Fatalf("removed after one missing pass: %d", n)
	}
	h.run()
	if d := h.digest(); d != nil {
		t.Fatalf("pass without additions published %+v", d)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE remote_id='m2' AND removed_at IS NOT NULL`); n != 1 {
		t.Fatal("m2 not removed after two missing passes")
	}
	if n := h.count(`SELECT COUNT(*) FROM library_item_events WHERE kind='removed' AND title='Beta'`); n != 1 {
		t.Fatal("removal not recorded")
	}
	if st := h.state(); st.LastRemoved != 1 || st.LastAdded != 0 {
		t.Fatalf("state = %+v", st)
	}

	// m2 comes back: restored, not announced as new.
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100), movie("m2", "Beta", 2002, 200), movie("m3", "Gamma", 2003, 300))
	h.run()
	if d := h.digest(); d != nil {
		t.Fatalf("restored item announced: %+v", d)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_item_events WHERE kind='restored'`); n != 1 {
		t.Fatal("restoration not recorded")
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE removed_at IS NOT NULL`); n != 0 {
		t.Fatal("restored item still removed")
	}
}

// A total repeated on every page of a library is counted once: the server's
// items_total is the sum of each library's latest total.
func TestItemsTotalCountsARepeatedTotalOnce(t *testing.T) {
	h := newHarness(t)
	h.fake.totalEveryPage = true
	var movies []providers.LibraryItem
	for i := range 5 {
		movies = append(movies, movie(fmt.Sprintf("m%d", i), fmt.Sprintf("Movie %d", i), 2000+i, 10))
	}
	h.fake.set("movies", movies...)
	h.fake.set("shows", episode("e1", "s1", "Pilot", 1, 1), episode("e2", "s1", "Two", 1, 2), episode("e3", "s1", "Three", 1, 3))
	h.run()
	st := h.state()
	if st.LastCompleteAt == nil || st.ItemsSeen != 8 {
		t.Fatalf("state: %+v", st)
	}
	if st.ItemsTotal == nil || *st.ItemsTotal != 8 {
		t.Fatalf("items_total = %v, want 8", st.ItemsTotal)
	}
}

func TestPassResumesAfterAnErrorWithoutLosingPosition(t *testing.T) {
	h := newHarness(t)
	var items []providers.LibraryItem
	for i := range 7 {
		items = append(items, movie(fmt.Sprintf("m%d", i), fmt.Sprintf("Movie %d", i), 2000+i, 10))
	}
	h.fake.set("movies", items...)
	h.fake.failAfter = 2
	h.svc.RunNow(h.id)
	h.svc.runDue(h.ctx)
	st := h.state()
	if !st.Running || st.LastError == "" || st.LastCompleteAt != nil || st.ItemsSeen != 4 {
		t.Fatalf("state after failure: %+v", st)
	}
	if st.ItemsTotal == nil || *st.ItemsTotal != 7 {
		t.Fatalf("items_total = %v", st.ItemsTotal)
	}
	// Within the retry delay nothing runs on schedule.
	if h.svc.due(st, false) {
		t.Fatal("due right after an error")
	}
	h.now = h.now.Add(20 * time.Minute)
	if !h.svc.due(h.state(), false) {
		t.Fatal("not due after the retry delay")
	}
	calls := h.fake.calls
	h.fake.failAfter = 0
	h.svc.runDue(h.ctx)
	st = h.state()
	if st.Running || st.LastCompleteAt == nil || st.LastError != "" || st.Generation != 1 {
		t.Fatalf("state after resume: %+v", st)
	}
	// Resumed at the saved cursor: 2 more movie pages (items 4-6) and the
	// shows page, not the whole library again.
	if got := h.fake.calls - calls; got != 3 {
		t.Fatalf("resume used %d calls, want 3", got)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items`); n != 7 {
		t.Fatalf("items = %d", n)
	}
}

func TestScheduleAndPerServerDisable(t *testing.T) {
	h := newHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100))
	h.svc.runDue(h.ctx) // never synced: due
	if h.state().CompletePasses != 1 {
		t.Fatal("first pass did not run")
	}
	h.now = h.now.Add(time.Hour)
	h.svc.runDue(h.ctx)
	if h.state().CompletePasses != 1 {
		t.Fatal("ran before the interval")
	}
	h.now = h.now.Add(6 * time.Hour)
	if err := h.svc.SetEnabled(h.ctx, h.id, false); err != nil {
		t.Fatal(err)
	}
	h.svc.RunNow(h.id)
	h.svc.runDue(h.ctx)
	if h.state().CompletePasses != 1 {
		t.Fatal("disabled server synced")
	}
	if err := h.svc.SetEnabled(h.ctx, h.id, true); err != nil {
		t.Fatal(err)
	}
	h.svc.runDue(h.ctx)
	if h.state().CompletePasses != 2 {
		t.Fatal("did not run after the interval")
	}
}

func TestServerWithoutCapabilityIsSkipped(t *testing.T) {
	h := newHarness(t)
	id, err := h.srv.Create(h.ctx, servers.Input{Name: "Old", Provider: providers.KindJellyfin, URL: "http://192.168.1.6:8096", APIKey: "k"}, nil,
		providers.Capabilities{providers.CapLibraryItems: {Support: providers.SupportUnavailable, Note: "Needs an admin key."}})
	if err != nil {
		t.Fatal(err)
	}
	h.src.prov[id] = h.fake
	h.svc.RunNow(id)
	h.svc.runDue(h.ctx)
	st, _ := h.svc.state(h.ctx, id)
	if st.Generation != 0 {
		t.Fatal("unsupported server synced")
	}
	list, err := h.svc.Status(h.ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, s := range list {
		if s.ServerID == id {
			found = true
			if s.Supported || s.Reason != "Needs an admin key." {
				t.Fatalf("status = %+v", s)
			}
		}
	}
	if !found {
		t.Fatal("server missing from status")
	}
	// Scope hides other servers.
	list, _ = h.svc.Status(h.ctx, Filter{Scope: []int64{h.id}})
	if len(list) != 1 || list[0].ServerID != h.id {
		t.Fatalf("scoped status = %+v", list)
	}
}

func TestDisablingStopsAPassInProgress(t *testing.T) {
	h := newHarness(t)
	var items []providers.LibraryItem
	for i := range 6 {
		items = append(items, movie(fmt.Sprintf("m%d", i), "M", 2000, 1))
	}
	h.fake.set("movies", items...)
	h.svc.opts.PageDelay = time.Millisecond
	// The sync is turned off while a pass is in progress: the first page
	// is read, then the job stops at the next one.
	st, err := h.svc.beginPass(h.ctx, h.id, h.fake.libs)
	if err != nil {
		t.Fatal(err)
	}
	libs, _ := h.svc.passLibraries(h.ctx, h.id, st.Generation)
	if err := h.svc.SetEnabled(h.ctx, h.id, false); err != nil {
		t.Fatal(err)
	}
	sv, _ := h.srv.Get(h.ctx, h.id)
	err = h.svc.syncLibrary(h.ctx, sv, h.fake, st, libs[0], false, nil)
	if !errors.Is(err, errDisabled) {
		t.Fatalf("err = %v, want errDisabled", err)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items`); n != 2 {
		t.Fatalf("items after stop = %d, want one page", n)
	}
}

func TestManualPassRunsToTheEndOutsideTheWindow(t *testing.T) {
	h := newHarness(t)
	long := make([]providers.LibraryItem, 21) // two per page, so the pass needs a second turn
	for i := range long {
		long[i] = movie(fmt.Sprintf("long-%d", i), "Long", 2000, 1)
	}
	h.fake.set("movies", long...)
	h.svc.opts.Window, _ = ParseWindow("02:00-06:00") // the harness clock says 12:00

	h.svc.runDue(h.ctx)
	if h.fake.calls != 0 {
		t.Fatalf("a scheduled pass read %d pages outside its window", h.fake.calls)
	}
	h.svc.RunNow(h.id)
	h.svc.runDue(h.ctx)
	h.svc.runDue(h.ctx)
	if st := h.state(); st.Running || st.CompletePasses != 1 || st.ItemsSeen != int64(len(long)) {
		t.Fatalf("the manual pass stopped half way: %+v", st)
	}

	// The manual run does not leave the window open for scheduled passes.
	h.now = h.now.Add(48 * time.Hour)
	h.svc.runDue(h.ctx)
	if st := h.state(); st.Running || st.CompletePasses != 1 {
		t.Fatalf("a scheduled pass started outside its window: %+v", st)
	}
}

func TestLongPassYieldsToOtherDueServersAndResumes(t *testing.T) {
	h := newHarness(t)
	long := make([]providers.LibraryItem, 21)
	for i := range long {
		long[i] = movie(fmt.Sprintf("long-%d", i), "Long", 2000, 1)
	}
	h.fake.set("movies", long...)

	add := func(name, id string) (int64, *fakeLister) {
		t.Helper()
		caps := providers.Capabilities{
			providers.CapLibraryItems: {Support: providers.SupportNative},
			providers.CapLibraries:    {Support: providers.SupportNative},
		}
		serverID, err := h.srv.Create(h.ctx, servers.Input{Name: name, Provider: providers.KindJellyfin, URL: "http://192.168.1.6:8096", APIKey: "k"}, nil, caps)
		if err != nil {
			t.Fatal(err)
		}
		f := &fakeLister{libs: []providers.Library{{ID: "movies", Name: "Movies", Kind: "movies"}}, items: map[string][]providers.LibraryItem{"movies": []providers.LibraryItem{movie(id, name, 2000, 1)}}}
		h.src.prov[serverID] = f
		return serverID, f
	}
	secondID, second := add("Second", "second")
	thirdID, third := add("Third", "third")

	h.svc.runDue(h.ctx)
	if got := h.fake.calls; got != maxPagesPerTurn {
		t.Fatalf("long pass calls = %d, want turn budget %d", got, maxPagesPerTurn)
	}
	if second.calls != 1 || third.calls != 1 {
		t.Fatalf("other due servers did not run: second=%d third=%d", second.calls, third.calls)
	}
	longState, err := h.svc.state(h.ctx, h.id)
	if err != nil {
		t.Fatal(err)
	}
	if !longState.Running || longState.ItemsSeen != int64(maxPagesPerTurn*2) || longState.CompletePasses != 0 {
		t.Fatalf("yielded pass state = %+v", longState)
	}
	for _, id := range []int64{secondID, thirdID} {
		st, err := h.svc.state(h.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if st.Running || st.CompletePasses != 1 {
			t.Fatalf("server %d state = %+v", id, st)
		}
	}

	// The next turn resumes from the committed cursor. Completion happens only
	// after all remaining pages, so no removal cleanup ran during the yield.
	h.svc.runDue(h.ctx)
	longState, err = h.svc.state(h.ctx, h.id)
	if err != nil {
		t.Fatal(err)
	}
	if longState.Running || longState.CompletePasses != 1 || longState.ItemsSeen != int64(len(long)) {
		t.Fatalf("resumed pass state = %+v", longState)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE server_id=? AND (removed_at IS NOT NULL OR missing_syncs<>0)`, h.id); n != 0 {
		t.Fatalf("yield caused premature cleanup for %d items", n)
	}
}

func TestPageLimitAllowsLargeProviderPagesAndStillBoundsCursor(t *testing.T) {
	h := newHarness(t)
	h.fake.set("movies", movie("m1", "One", 2000, 1))
	st, err := h.svc.beginPass(h.ctx, h.id, h.fake.libs[:1])
	if err != nil {
		t.Fatal(err)
	}
	sv, err := h.srv.Get(h.ctx, h.id)
	if err != nil {
		t.Fatal(err)
	}
	key := pageKey{serverID: h.id, generation: st.Generation, libraryID: "movies"}
	setPages := func(n int) {
		h.svc.mu.Lock()
		h.svc.pages[key] = n
		h.svc.mu.Unlock()
	}

	// A 25-item provider can legitimately need more than 20,000 pages.
	setPages(20000)
	if err := h.svc.syncLibrary(h.ctx, sv, h.fake, st, passLibrary{ID: "movies", Name: "Movies"}, false, nil); err != nil {
		t.Fatalf("valid page after 20,000 = %v", err)
	}
	setPages(maxPagesPerLibrary)
	if err := h.svc.syncLibrary(h.ctx, sv, h.fake, st, passLibrary{ID: "movies", Name: "Movies"}, false, nil); err == nil {
		t.Fatalf("cursor did not stop after %d pages", maxPagesPerLibrary)
	}
	// The stop is not permanent: the next attempt has a full allowance again.
	if err := h.svc.syncLibrary(h.ctx, sv, h.fake, st, passLibrary{ID: "movies", Name: "Movies"}, false, nil); err != nil {
		t.Fatalf("attempt after the stop = %v", err)
	}
}

func TestRetentionPrunesOnlyRemovedItems(t *testing.T) {
	h := newHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100), movie("m2", "Beta", 2002, 200))
	h.run()
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100))
	h.run()
	h.run()
	cutoff := h.now.Add(time.Hour).UnixMilli()
	p, ok := retention.Lookup("library_removed_items")
	if !ok {
		t.Fatal("policy not registered")
	}
	n, err := p.Count(h.ctx, h.db.W, cutoff)
	if err != nil || n != 1 {
		t.Fatalf("count = %d, %v", n, err)
	}
	if _, err := p.Prune(h.ctx, h.db.W, cutoff, 100); err != nil {
		t.Fatal(err)
	}
	if _, ok := retention.Lookup("library_item_events"); !ok {
		t.Fatal("events policy not registered")
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items`); n != 1 {
		t.Fatalf("items after prune = %d", n)
	}
	// The removal event keeps its text after its item is pruned.
	if n := h.count(`SELECT COUNT(*) FROM library_item_events WHERE kind='removed' AND item_id IS NULL AND title='Beta'`); n != 1 {
		t.Fatal("removal event lost")
	}
}

func TestAddedItemLabelDoesNotRepeatTheYear(t *testing.T) {
	y := int64(2025)
	for _, tc := range []struct {
		title, want string
	}{
		{"Late Arrival", "Late Arrival (2025)"},
		{"Late Arrival (2025)", "Late Arrival (2025)"}, // Jellyfin without online metadata
		{"Late Arrival (2024)", "Late Arrival (2024) (2025)"},
	} {
		if got := (AddedItem{Type: "movie", Title: tc.title, Year: &y}).Label(); got != tc.want {
			t.Errorf("Label(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------- incremental

type incrLister struct {
	*fakeLister
	supported bool
}

func (f *incrLister) SupportsChangedSince() bool { return f.supported }

func newIncrHarness(t *testing.T) (*harness, *incrLister) {
	t.Helper()
	h := newHarness(t)
	il := &incrLister{fakeLister: h.fake, supported: true}
	h.fake.changed = map[string][]providers.LibraryItem{}
	h.src.prov[h.id] = il
	h.svc.opts.RetryAfter = 15 * time.Minute
	return h, il
}

func TestIncrementalPassRecordsAdditionsUpdatesAndNeverRemoves(t *testing.T) {
	h, il := newIncrHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100), movie("m2", "Beta", 2002, 100))
	h.run() // baseline
	gen := h.state().Generation
	h.digest()

	// m2 is absent from the changed listing, m3 is new, m1 changed.
	h.fake.changed["movies"] = []providers.LibraryItem{movie("m1", "Alpha Remastered", 2001, 100), movie("m3", "Gamma", 2003, 100)}
	h.svc.NotifyLibraryChanged(h.id)
	h.now = h.now.Add(time.Minute) // past the debounce
	h.svc.runDue(h.ctx)

	st := h.state()
	if st.Generation != gen || st.CompletePasses != 1 || st.LastError != "" {
		t.Fatalf("incremental pass changed the complete pass state: %+v", st)
	}
	if st.LastIncrementalAt == nil || st.incrRunning {
		t.Fatalf("incremental state not saved: %+v", st)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_item_events WHERE kind='added'`); n != 1 {
		t.Fatalf("additions = %d, want 1", n)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE title='Alpha Remastered'`); n != 1 {
		t.Fatal("changed item was not updated")
	}
	d := h.digest()
	if d == nil || d.Count != 1 || !d.Incremental {
		t.Fatalf("digest = %+v", d)
	}
	if len(il.sinces) == 0 || !il.sinces[0].Before(h.now) {
		t.Fatal("ChangedSince not sent")
	}
	// Many more incremental passes never remove m2.
	for range 5 {
		h.now = h.now.Add(20 * time.Minute)
		h.fake.changed["movies"] = nil
		h.svc.runDue(h.ctx)
	}
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE removed_at IS NOT NULL OR missing_syncs>0`); n != 0 {
		t.Fatalf("incremental passes produced %d removals/misses", n)
	}
	if h.state().Generation != gen {
		t.Fatal("generation changed")
	}
}

func TestFullPassStillRemovesAfterTwoMissedPasses(t *testing.T) {
	h, _ := newIncrHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100), movie("m2", "Beta", 2002, 100))
	h.run()
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100))
	h.run()
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE removed_at IS NOT NULL`); n != 0 {
		t.Fatal("removed after one miss")
	}
	h.run()
	if n := h.count(`SELECT COUNT(*) FROM library_items WHERE removed_at IS NOT NULL`); n != 1 {
		t.Fatal("not removed after two missed complete passes")
	}
}

func TestDebounceCoalescesEvents(t *testing.T) {
	h, il := newIncrHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100))
	h.run()
	h.svc.opts.IncrementalInterval = 12 * time.Hour // only events may start a pass here
	h.svc.NotifyLibraryChanged(h.id)
	h.now = h.now.Add(10 * time.Second)
	h.svc.NotifyLibraryChanged(h.id)
	h.svc.NotifyLibraryChanged(h.id)
	h.svc.runDue(h.ctx)
	if len(il.sinces) != 0 {
		t.Fatal("ran before the debounce elapsed")
	}
	h.now = h.now.Add(31 * time.Second)
	h.svc.runDue(h.ctx)
	passes := len(il.sinces)
	if passes == 0 {
		t.Fatal("no incremental pass after the debounce")
	}
	h.svc.runDue(h.ctx)
	if len(il.sinces) != passes {
		t.Fatal("events were not coalesced into one pass")
	}
}

func TestIncrementalNeedsSupportAndBaseline(t *testing.T) {
	h, il := newIncrHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100))
	h.svc.NotifyLibraryChanged(h.id)
	h.now = h.now.Add(time.Minute)
	h.svc.runDue(h.ctx) // no baseline: a complete pass runs, not an incremental one
	if st := h.state(); st.CompletePasses != 1 || len(il.sinces) != 0 {
		t.Fatalf("expected one complete pass and no incremental: %+v", st)
	}
	il.supported = false
	h.svc.NotifyLibraryChanged(h.id)
	h.now = h.now.Add(time.Hour)
	h.svc.runDue(h.ctx)
	if len(il.sinces) != 0 {
		t.Fatal("incremental pass ran for an unsupported server")
	}
}

func TestDueIntervals(t *testing.T) {
	h, _ := newIncrHarness(t)
	now := h.now.UnixMilli()
	st := &SyncState{LastCompleteAt: &now}
	h.now = h.now.Add(7 * time.Hour)
	if !h.svc.due(st, false) || h.svc.due(st, true) {
		t.Fatal("6h without incremental, 24h with")
	}
	h.now = h.now.Add(18 * time.Hour)
	if !h.svc.due(st, true) {
		t.Fatal("not due after 24h")
	}
	h.svc.opts.Interval = time.Hour // explicit value overrides both
	if !h.svc.due(st, true) {
		t.Fatal("explicit interval ignored")
	}
	if h.svc.pageSize() != 2 {
		t.Fatal("explicit page size must win")
	}
	h.svc.opts.PageSize = 0
	if h.svc.pageSize() != 200 {
		t.Fatal("default page size")
	}
	h.svc.opts.IncrementalInterval = -1
	base := now
	st = &SyncState{BaselineAt: &base, LastIncrementalAt: &base}
	if h.svc.incrementalDue(st) {
		t.Fatal("incremental disabled")
	}
}

func TestIncrementalResumesAfterAnError(t *testing.T) {
	h, il := newIncrHarness(t)
	h.fake.set("movies", movie("m1", "Alpha", 2001, 100))
	h.run()
	items := []providers.LibraryItem{movie("n1", "N1", 2010, 1), movie("n2", "N2", 2011, 1), movie("n3", "N3", 2012, 1)}
	h.fake.changed["movies"] = items
	h.fake.failAfter = h.fake.calls + 1 // first changed page ok (2 items), second fails
	h.now = h.now.Add(20 * time.Minute)
	h.svc.runDue(h.ctx)
	st := h.state()
	if !st.incrRunning || st.LastError != "" || st.Running {
		t.Fatalf("a failed quick pass must stay resumable without marking the complete pass: %+v", st)
	}
	h.fake.failAfter = 0
	h.now = h.now.Add(time.Minute)
	h.svc.runDue(h.ctx)
	if h.state().incrRunning == false || h.count(`SELECT COUNT(*) FROM library_items`) != 3 {
		t.Fatal("must wait for the retry delay")
	}
	h.now = h.now.Add(16 * time.Minute)
	h.svc.runDue(h.ctx)
	if h.state().incrRunning || h.count(`SELECT COUNT(*) FROM library_items`) != 4 {
		t.Fatalf("did not resume: running=%v", h.state().incrRunning)
	}
	if len(il.sinces) < 3 || !il.sinces[1].Equal(il.sinces[len(il.sinces)-1]) {
		t.Fatal("resumed pass must keep its changed-since time")
	}
}

func TestIncrementalPassYieldsAndResumesWithoutChangingFullPass(t *testing.T) {
	h, il := newIncrHarness(t)
	h.fake.set("movies", movie("base", "Base", 2000, 1))
	h.run()
	baseline := h.state()

	changed := make([]providers.LibraryItem, 21)
	for i := range changed {
		changed[i] = movie(fmt.Sprintf("changed-%d", i), "Changed", 2000, 1)
	}
	h.fake.changed["movies"] = changed
	h.now = h.now.Add(20 * time.Minute)
	h.svc.runDue(h.ctx)

	st := h.state()
	if !st.incrRunning || st.Running || st.Generation != baseline.Generation || st.CompletePasses != baseline.CompletePasses {
		t.Fatalf("yielded incremental state = %+v", st)
	}
	if got := h.count(`SELECT COUNT(*) FROM library_items`); got != 21 {
		t.Fatalf("items after yielded incremental = %d, want 21", got)
	}
	h.svc.runDue(h.ctx)
	st = h.state()
	if st.incrRunning || st.Generation != baseline.Generation || st.CompletePasses != baseline.CompletePasses {
		t.Fatalf("resumed incremental state = %+v", st)
	}
	if got := h.count(`SELECT COUNT(*) FROM library_items`); got != 22 {
		t.Fatalf("items after resumed incremental = %d, want 22", got)
	}
	if len(il.sinces) != 12 { // 10 pages, then the final page and empty shows page.
		t.Fatalf("incremental page calls = %d, want 12", len(il.sinces))
	}
}

func TestChangeAnnouncedWhileAQuickPassWaitsIsKept(t *testing.T) {
	h, il := newIncrHarness(t)
	h.fake.set("movies", movie("base", "Base", 2000, 1))
	h.run()
	changed := make([]providers.LibraryItem, 21)
	for i := range changed {
		changed[i] = movie(fmt.Sprintf("changed-%d", i), "Changed", 2000, 1)
	}
	h.fake.changed["movies"] = changed
	h.now = h.now.Add(20 * time.Minute)
	h.svc.runDue(h.ctx)
	if !h.state().incrRunning {
		t.Fatal("the quick pass did not yield")
	}

	// Pages read before the yield may miss this change, so finishing the pass
	// must not count as having handled it.
	h.now = h.now.Add(time.Second)
	h.svc.NotifyLibraryChanged(h.id)
	h.now = h.now.Add(time.Minute)
	h.svc.runDue(h.ctx)
	if h.state().incrRunning {
		t.Fatal("the quick pass did not finish")
	}
	calls := len(il.sinces)
	h.svc.runDue(h.ctx)
	if len(il.sinces) == calls {
		t.Fatal("the announced change did not start another quick pass")
	}
}

func TestCommittedPagesClearStaleSyncError(t *testing.T) {
	t.Run("complete", func(t *testing.T) {
		h := newHarness(t)
		st, err := h.svc.beginPass(h.ctx, h.id, h.fake.libs[:1])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.W.ExecContext(h.ctx, `UPDATE library_sync SET last_error='previous timeout' WHERE server_id=?`, h.id); err != nil {
			t.Fatal(err)
		}
		if err := h.svc.savePage(h.ctx, h.id, st, passLibrary{ID: "movies", Name: "Movies"},
			[]providers.LibraryItem{movie("m1", "Alpha", 2001, 100)}, "next", false, nil); err != nil {
			t.Fatal(err)
		}
		if got := h.state().LastError; got != "" {
			t.Fatalf("last error after committed complete page = %q, want empty", got)
		}
	})

	t.Run("incremental", func(t *testing.T) {
		h := newHarness(t)
		if _, err := h.svc.beginPass(h.ctx, h.id, h.fake.libs[:1]); err != nil {
			t.Fatal(err)
		}
		st, err := h.svc.beginIncremental(h.ctx, h.id, h.fake.libs[:1], h.now.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.W.ExecContext(h.ctx, `UPDATE library_sync SET last_error='previous timeout' WHERE server_id=?`, h.id); err != nil {
			t.Fatal(err)
		}
		if err := h.svc.saveIncrementalPage(h.ctx, h.id, st, passLibrary{ID: "movies", Name: "Movies"},
			[]providers.LibraryItem{movie("m1", "Alpha", 2001, 100)}, "next", false); err != nil {
			t.Fatal(err)
		}
		if got := h.state().LastError; got != "" {
			t.Fatalf("last error after committed incremental page = %q, want empty", got)
		}
	})
}

func TestPageRollbackPreservesSyncError(t *testing.T) {
	const prior = "previous timeout"

	t.Run("complete", func(t *testing.T) {
		h := newHarness(t)
		st, err := h.svc.beginPass(h.ctx, h.id, h.fake.libs[:1])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.W.ExecContext(h.ctx, `UPDATE library_sync SET last_error=? WHERE server_id=?`, prior, h.id); err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.W.ExecContext(h.ctx, `CREATE TRIGGER reject_library_error_clear
			BEFORE UPDATE OF last_error ON library_sync WHEN NEW.last_error = ''
			BEGIN SELECT RAISE(ABORT, 'reject error clear'); END`); err != nil {
			t.Fatal(err)
		}
		if err := h.svc.savePage(h.ctx, h.id, st, passLibrary{ID: "movies", Name: "Movies"}, nil, "next", false, nil); err == nil {
			t.Fatal("savePage succeeded despite transaction-aborting trigger")
		}
		if got := h.state().LastError; got != prior {
			t.Fatalf("last error after rolled-back complete page = %q, want %q", got, prior)
		}
	})

	t.Run("incremental", func(t *testing.T) {
		h := newHarness(t)
		if _, err := h.svc.beginPass(h.ctx, h.id, h.fake.libs[:1]); err != nil {
			t.Fatal(err)
		}
		st, err := h.svc.beginIncremental(h.ctx, h.id, h.fake.libs[:1], h.now.Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.W.ExecContext(h.ctx, `UPDATE library_sync SET last_error=? WHERE server_id=?`, prior, h.id); err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.W.ExecContext(h.ctx, `CREATE TRIGGER reject_library_error_clear
			BEFORE UPDATE OF last_error ON library_sync WHEN NEW.last_error = ''
			BEGIN SELECT RAISE(ABORT, 'reject error clear'); END`); err != nil {
			t.Fatal(err)
		}
		if err := h.svc.saveIncrementalPage(h.ctx, h.id, st, passLibrary{ID: "movies", Name: "Movies"}, nil, "next", false); err == nil {
			t.Fatal("saveIncrementalPage succeeded despite transaction-aborting trigger")
		}
		if got := h.state().LastError; got != prior {
			t.Fatalf("last error after rolled-back incremental page = %q, want %q", got, prior)
		}
	})
}
