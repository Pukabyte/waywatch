// Package library tracks the individual items of every media server
// library and computes library analytics from them.
//
// A sync job reads each server's libraries page by page through the
// optional providers.LibraryItemLister interface. It runs on a schedule
// (WAYWATCH_LIBRARY_SYNC_INTERVAL, default 6 hours), one server at a time,
// with small pages, a pause between pages and one of the shared provider
// request slots per page, so it never competes with live polling for more
// than one slot. A pass saves its position after every page and resumes
// after a restart. Memory use does not depend on library size: each page is
// written and forgotten, and removals are found with SQL over the pass
// generation stored on every row.
//
// The first complete pass of a server is its baseline: items found then are
// the existing library and are neither recorded as additions nor announced.
// Later passes record additions (new item ids), removals (items missing from
// two complete passes in a row, or from two removal checks in a row where the
// adapter supports those; see presence.go) and restorations, and publish one
// events.TopicLibraryAdded digest per pass for the "new media added"
// notification. Nothing here ever changes anything on a media server.
package library

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/itemtags"
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// ProviderSource returns the live provider of a server and bounds provider
// requests. *sessions.Tracker implements it.
type ProviderSource interface {
	Provider(serverID int64) (providers.Provider, error)
	Acquire(ctx context.Context) (release func(), ok bool)
}

// Options tune the sync job. Zero values use the defaults.
type Options struct {
	// Interval between complete passes of a server. Zero picks 24h for a
	// server whose adapter supports incremental passes and 6h otherwise; a
	// positive value applies to every server. Negative disables the
	// scheduled complete pass; manual runs still work.
	Interval time.Duration
	// IncrementalInterval between incremental passes (default 15m). Negative
	// disables incremental passes, including those triggered by events.
	IncrementalInterval time.Duration
	// RemovalInterval between removal checks of a server whose adapter can
	// look up item ids directly (default 1h). Negative disables them; complete
	// passes still find removals.
	RemovalInterval time.Duration
	// Debounce is how long after the last library-changed event an
	// incremental pass starts (default 30s).
	Debounce time.Duration
	// PageSize is the number of items requested per page. Zero uses 200, the
	// adapters' largest page; a set value always wins.
	PageSize int
	// PageDelay is the least pause between two pages of the same server
	// (default 500ms). The pause grows to twice the time the last page took
	// (at most maxPageDelay), so a slow server is read at most a third of the time.
	PageDelay time.Duration
	// Window limits scheduled complete passes to a daily span of local time. A
	// pass that is running when the window closes stops after its current page
	// and resumes when it opens again. Quick passes, removal checks and manual
	// runs ignore it. The zero value is always open.
	Window Window
	// Tick is how often due servers are checked (default 1 minute).
	Tick time.Duration
	// RetryAfter is how long a failed pass waits before it resumes (default 15 minutes).
	RetryAfter time.Duration
	// PageTimeout bounds one page request (default 60s).
	PageTimeout time.Duration
}

func (o *Options) defaults() {
	if o.IncrementalInterval == 0 {
		o.IncrementalInterval = 15 * time.Minute
	}
	if o.RemovalInterval == 0 {
		o.RemovalInterval = time.Hour
	}
	if o.Debounce <= 0 {
		o.Debounce = 30 * time.Second
	}
	if o.PageDelay == 0 {
		o.PageDelay = 500 * time.Millisecond
	}
	if o.Tick <= 0 {
		o.Tick = time.Minute
	}
	if o.RetryAfter <= 0 {
		o.RetryAfter = 15 * time.Minute
	}
	if o.PageTimeout <= 0 {
		o.PageTimeout = 60 * time.Second
	}
}

// Default complete pass intervals and quick pass settings.
const (
	fullIntervalIncremental = 24 * time.Hour
	fullIntervalDefault     = 6 * time.Hour
	incrementalOverlap      = 5 * time.Minute
)

// maxPagesPerLibrary stops a listing that never ends (a misbehaving server
// returning a cursor forever). 80 000 pages are two million items at the
// smallest page size (25) and eight million at the usual 100.
const maxPagesPerLibrary = 80000

// maxPagesPerTurn bounds one server's uninterrupted work. Each committed page
// has a durable cursor, so yielding here lets another due server make progress
// without losing the current pass.
const maxPagesPerTurn = 10

// slowPage is a page time after which the next page is requested at half the
// size, down to minPageSize. A long query holds the server's database for its
// whole length; short ones let playback writes in between. Pages that answer
// within fastPage grow back by half, up to the configured size.
const (
	slowPage    = 4 * time.Second
	fastPage    = time.Second
	minPageSize = 25
)

// nextLimit is the page size after a page that took the given time.
func nextLimit(cur, limit int, took time.Duration) int {
	switch {
	case took > slowPage:
		cur /= 2
	case took < fastPage:
		cur += max(1, cur/2)
	}
	return min(limit, max(cur, minPageSize))
}

// maxPageDelay caps the pause the adaptive throttle puts between pages.
const maxPageDelay = 30 * time.Second

// Service runs the sync job and answers analytics queries.
type Service struct {
	db      *database.DB
	servers *servers.Store
	prov    ProviderSource
	hub     *events.Hub
	log     *slog.Logger
	opts    Options
	now     func() time.Time

	wake    chan struct{}
	mu      sync.Mutex
	manual  map[int64]bool      // servers whose pass was requested now
	changed map[int64]time.Time // servers that announced a library change, by last event
	timers  map[int64]*time.Timer
	pages   map[pageKey]int
	running int64 // server being synced, 0 when idle
	wg      sync.WaitGroup

	presence  map[int64]*presenceState // used by the scheduler loop only
	manualRun bool                     // the pass in progress was asked for; scheduler loop only
}

// New creates the service. prov may be nil in tests that only query.
func New(db *database.DB, srv *servers.Store, prov ProviderSource, hub *events.Hub, log *slog.Logger, opts Options) *Service {
	opts.defaults()
	return &Service{db: db, servers: srv, prov: prov, hub: hub, log: log, opts: opts, now: time.Now,
		wake: make(chan struct{}, 1), manual: map[int64]bool{},
		changed: map[int64]time.Time{}, timers: map[int64]*time.Timer{}, pages: map[pageKey]int{},
		presence: map[int64]*presenceState{}}
}

// Interval is the interval between complete passes of a server without
// incremental support (negative = scheduled sync off).
func (s *Service) Interval() time.Duration { return s.fullInterval(false) }

// fullInterval is the time between complete passes of a server.
func (s *Service) fullInterval(incremental bool) time.Duration {
	switch {
	case s.opts.Interval != 0:
		return s.opts.Interval
	case incremental:
		return fullIntervalIncremental
	}
	return fullIntervalDefault
}

// NotifyLibraryChanged records that a server announced a library change. An
// incremental pass starts once no further event arrived for the debounce
// time; any number of events in that window cause one pass.
func (s *Service) NotifyLibraryChanged(serverID int64) {
	if s.opts.IncrementalInterval < 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed[serverID] = s.now()
	if t := s.timers[serverID]; t != nil {
		t.Reset(s.opts.Debounce)
		return
	}
	s.timers[serverID] = time.AfterFunc(s.opts.Debounce, func() {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	})
}

// incrementalCapable reports whether the server's adapter can list only
// changed items.
func (s *Service) incrementalCapable(serverID int64) bool {
	if s.prov == nil {
		return false
	}
	prov, err := s.prov.Provider(serverID)
	if err != nil {
		return false
	}
	return supportsIncremental(prov)
}

func supportsIncremental(prov any) bool {
	il, ok := prov.(providers.IncrementalItemLister)
	return ok && il.SupportsChangedSince()
}

// pageSize is the page size for a server's listings.
func (s *Service) pageSize() int {
	if s.opts.PageSize > 0 {
		return s.opts.PageSize
	}
	return 200 // the adapters' largest page: a deep offset costs the same however many rows follow, so fewer pages is less load
}

// Start launches the scheduler, the search indexer and the upkeep of item names. They stop when ctx ends; call Wait afterwards.
func (s *Service) Start(ctx context.Context) error {
	if s.prov == nil {
		return errors.New("library: no provider source")
	}
	s.wg.Add(3)
	go func() {
		defer s.wg.Done()
		s.loop(ctx)
	}()
	go func() {
		defer s.wg.Done()
		itemtags.Maintain(ctx, s.db, s.log)
	}()
	go func() {
		defer s.wg.Done()
		s.indexLoop(ctx)
	}()
	return nil
}

// Wait blocks until all that Start launched has stopped.
func (s *Service) Wait() { s.wg.Wait() }

// RunNow asks for a pass of serverID as soon as the job is free.
func (s *Service) RunNow(serverID int64) {
	s.mu.Lock()
	s.manual[serverID] = true
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Running returns the server currently being synced (0 when idle).
func (s *Service) Running() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *Service) loop(ctx context.Context) {
	t := time.NewTicker(s.opts.Tick)
	defer t.Stop()
	// First check shortly after start, so trackers have connected.
	first := time.NewTimer(min(s.opts.Tick, 30*time.Second))
	defer first.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
		case <-t.C:
		case <-s.wake:
		}
		s.runDue(ctx)
	}
}

// runDue syncs every server that is due, one at a time.
func (s *Service) runDue(ctx context.Context) {
	list, err := s.servers.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("library sync: list servers", "err", err)
		}
		return
	}
	yielded := false
	for _, sv := range list {
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		manual := s.manual[sv.ID]
		delete(s.manual, sv.ID)
		s.mu.Unlock()
		if !sv.Enabled || !sv.Capabilities.Has(providers.CapLibraryItems) {
			continue
		}
		st, err := s.state(ctx, sv.ID)
		if err != nil {
			s.log.Warn("library sync: read state", "server_id", sv.ID, "err", err)
			continue
		}
		if !st.Enabled {
			continue
		}
		incr := s.incrementalCapable(sv.ID)
		run := s.syncServer
		full := manual || s.due(st, incr)
		if full && !manual && !s.opts.Window.Open(s.now()) {
			full = false // outside the sync window; quick passes and removal checks still run
		}
		s.manualRun = manual
		if !full {
			switch {
			case incr && s.incrementalDue(st):
				run = s.syncIncremental
			case s.presenceDue(st):
				run = s.checkPresence
			default:
				continue
			}
		}
		s.mu.Lock()
		s.running = sv.ID
		s.mu.Unlock()
		err = run(ctx, sv)
		s.mu.Lock()
		s.running = 0
		s.mu.Unlock()
		if errors.Is(err, errYield) {
			yielded = true
			if manual { // still a manual run in its next turn, so a closed window does not stop it
				s.mu.Lock()
				s.manual[sv.ID] = true
				s.mu.Unlock()
			}
			continue
		}
		if err != nil && ctx.Err() == nil && !errors.Is(err, errWindow) {
			s.log.Warn("library sync failed", "server_id", sv.ID, "err", err)
		}
	}
	if yielded {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// incrementalDue reports whether a server needs a quick pass now. The caller
// has checked that the adapter supports it. It needs a baseline (a complete
// pass) and no complete pass in progress; a quick pass in progress resumes.
func (s *Service) incrementalDue(st *SyncState) bool {
	if s.opts.IncrementalInterval < 0 || st.Running || st.BaselineAt == nil {
		return false
	}
	now := s.now()
	nowMS := now.UnixMilli()
	if st.incrFailedAt != nil && nowMS-*st.incrFailedAt < s.opts.RetryAfter.Milliseconds() {
		return false
	}
	s.mu.Lock()
	ev, announced := s.changed[st.ServerID]
	s.mu.Unlock()
	if announced && now.Sub(ev) >= s.opts.Debounce {
		return true
	}
	if st.incrRunning {
		return true
	}
	base := st.LastIncrementalAt
	if base == nil {
		base = st.LastCompleteAt
	}
	return base != nil && nowMS-*base >= s.opts.IncrementalInterval.Milliseconds()
}

// due reports whether a server needs a complete pass now. incremental says
// whether a quick pass is available for it, which makes complete passes rare.
func (s *Service) due(st *SyncState, incremental bool) bool {
	now := s.now().UnixMilli()
	if st.LastError != "" && st.LastAttemptAt != nil && now-*st.LastAttemptAt < s.opts.RetryAfter.Milliseconds() {
		return false
	}
	if st.Running || st.LastCompleteAt == nil {
		return true
	}
	iv := s.fullInterval(incremental)
	if iv < 0 {
		return false
	}
	return now-*st.LastCompleteAt >= iv.Milliseconds()
}

// syncServer runs (or resumes) one pass of a server.
func (s *Service) syncServer(ctx context.Context, sv *servers.Server) error {
	prov, err := s.prov.Provider(sv.ID)
	if err != nil {
		return s.fail(ctx, sv.ID, "The server is not connected.")
	}
	lister, ok := prov.(providers.LibraryItemLister)
	if !ok {
		return s.fail(ctx, sv.ID, "This server's adapter cannot list library items.")
	}
	st, err := s.state(ctx, sv.ID)
	if err != nil {
		return err
	}
	if !st.Running {
		libs, err := s.listLibraries(ctx, prov, sv)
		if err != nil {
			return s.fail(ctx, sv.ID, describe("list libraries", err))
		}
		if st, err = s.beginPass(ctx, sv.ID, libs); err != nil {
			return err
		}
	}
	libs, err := s.passLibraries(ctx, sv.ID, st.Generation)
	if err != nil {
		return err
	}
	budget := maxPagesPerTurn
	for _, lib := range libs {
		if lib.Done {
			continue
		}
		if budget == 0 {
			return errYield
		}
		if err := s.syncLibrary(ctx, sv, lister, st, lib, false, &budget); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, errYield) || errors.Is(err, errWindow) {
				return err
			}
			if errors.Is(err, errDisabled) {
				return nil // resumes from the saved position when turned on again
			}
			return s.fail(ctx, sv.ID, describe("list items of "+lib.Name, err))
		}
	}
	added, err := s.finishPass(ctx, sv.ID, st)
	if err != nil {
		return err
	}
	if len(added.Items) > 0 && s.hub != nil {
		added.ServerName = sv.Name
		s.hub.Publish(events.Event{Topic: events.TopicLibraryAdded, ServerID: sv.ID, At: s.now(), Data: added})
	}
	return nil
}

// syncIncremental runs (or resumes) one quick pass of a server: it lists only
// the items changed since the last pass and upserts them. It never changes
// the pass generation or any removal counter, and a failure is only logged
// and retried later; it never marks the complete pass as failed.
func (s *Service) syncIncremental(ctx context.Context, sv *servers.Server) error {
	prov, err := s.prov.Provider(sv.ID)
	if err != nil {
		return err
	}
	lister, ok := prov.(providers.LibraryItemLister)
	if !ok {
		return nil
	}
	st, err := s.state(ctx, sv.ID)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		if ctx.Err() == nil {
			s.failIncremental(ctx, sv.ID)
		}
		return err
	}
	if !st.incrRunning || st.incrSince == nil {
		libs, err := s.listLibraries(ctx, prov, sv)
		if err != nil {
			return fail(err)
		}
		// A quick pass covers everything since the last pass started, with an
		// overlap for items the server wrote just around that moment.
		var base int64
		switch {
		case st.LastIncrementalAt != nil:
			base = *st.LastIncrementalAt
		case st.PassStartedAt != nil:
			base = *st.PassStartedAt
		case st.LastCompleteAt != nil:
			base = *st.LastCompleteAt
		}
		since := time.UnixMilli(base).Add(-incrementalOverlap)
		if st, err = s.beginIncremental(ctx, sv.ID, libs, since); err != nil {
			return err
		}
	}
	// Events announced after the pass began stay pending, also when it resumes
	// after a yield: libraries already read may not have shown the change.
	started := s.now()
	if st.incrStartedAt != nil {
		started = time.UnixMilli(*st.incrStartedAt)
	}
	libs, err := s.incrementalLibraries(ctx, sv.ID)
	if err != nil {
		return err
	}
	budget := maxPagesPerTurn
	for _, lib := range libs {
		if lib.Done {
			continue
		}
		if budget == 0 {
			return errYield
		}
		if err := s.syncLibrary(ctx, sv, lister, st, lib, true, &budget); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, errYield) {
				return err
			}
			if errors.Is(err, errDisabled) {
				return nil
			}
			return fail(err)
		}
	}
	s.clearAnnouncement(sv.ID, started)
	added, err := s.finishIncremental(ctx, sv.ID, st)
	if err != nil {
		return err
	}
	if len(added.Items) > 0 && s.hub != nil {
		added.ServerName = sv.Name
		s.hub.Publish(events.Event{Topic: events.TopicLibraryAdded, ServerID: sv.ID, At: s.now(), Data: added})
	}
	return nil
}

// clearAnnouncement forgets a library-changed announcement made before t.
func (s *Service) clearAnnouncement(serverID int64, t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ev, ok := s.changed[serverID]; ok && !ev.After(t) {
		delete(s.changed, serverID)
		if tm := s.timers[serverID]; tm != nil {
			tm.Stop()
			delete(s.timers, serverID)
		}
	}
}

// listLibraries returns the libraries to read. A server that can list items
// but not libraries (a Silo key with only admin:monitor:read) is read as one
// listing of every library.
func (s *Service) listLibraries(ctx context.Context, prov providers.Provider, sv *servers.Server) ([]providers.Library, error) {
	ll, ok := prov.(providers.LibraryLister)
	if !ok || !sv.Capabilities.Has(providers.CapLibraries) {
		return []providers.Library{{ID: "", Name: "All libraries"}}, nil
	}
	release, ok := s.prov.Acquire(ctx)
	if !ok {
		return nil, ctx.Err()
	}
	defer release()
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	libs, err := ll.Libraries(cctx)
	if err != nil {
		return nil, err
	}
	out := libs[:0]
	for _, l := range libs {
		if l.ID != "" {
			out = append(out, l)
		}
	}
	return out, nil
}

// errDisabled stops a pass whose server sync was turned off meanwhile.
var errDisabled = errors.New("library sync turned off")

// errYield ends a bounded scheduler turn after committed work. It is not a
// failure: the saved cursor makes the next turn resume the same pass.
var errYield = errors.New("library sync yielded")

// errWindow ends a complete pass whose sync window closed. The saved cursor
// resumes it when the window opens; the scheduler does not wake itself for it.
var errWindow = errors.New("library sync window closed")

// pageKey identifies one durable library listing. Page counts need not survive
// restart: the previous unbounded attempt also reset its guard after restart.
type pageKey struct {
	serverID    int64
	generation  int64
	incremental bool
	since       int64
	libraryID   string
}

func (s *Service) pageCount(k pageKey) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pages[k]
}

func (s *Service) pageDone(k pageKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pages[k]++
}

func (s *Service) clearPageCount(k pageKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pages, k)
}

func (s *Service) syncLibrary(ctx context.Context, sv *servers.Server, lister providers.LibraryItemLister, st *SyncState, lib passLibrary, incr bool, budget *int) error {
	cursor := lib.Cursor
	k := pageKey{serverID: sv.ID, generation: st.Generation, incremental: incr, libraryID: lib.ID}
	if incr && st.incrSince != nil {
		k.since = *st.incrSince
	}
	maxLimit := s.pageSize()
	req := providers.LibraryItemsRequest{LibraryID: lib.ID, Limit: maxLimit}
	save := func(items []providers.LibraryItem, next string, done bool, total *int64) error {
		if incr {
			return s.saveIncrementalPage(ctx, sv.ID, st, lib, items, next, done)
		}
		return s.savePage(ctx, sv.ID, st, lib, items, next, done, total)
	}
	if incr {
		req.ChangedSince = time.UnixMilli(*st.incrSince)
	}
	for turnPages := 0; ; turnPages++ {
		if s.pageCount(k) >= maxPagesPerLibrary {
			s.clearPageCount(k) // the retry gets a full allowance
			return errors.New("the server kept returning more pages; stopped after " + strconv.Itoa(maxPagesPerLibrary))
		}
		if turnPages > 0 {
			cur, err := s.state(ctx, sv.ID)
			if err != nil {
				return err
			}
			if !cur.Enabled {
				return errDisabled
			}
		}
		release, ok := s.prov.Acquire(ctx)
		if !ok {
			return ctx.Err()
		}
		cctx, cancel := context.WithTimeout(ctx, s.opts.PageTimeout)
		req.Cursor = cursor
		began := time.Now()
		page, err := lister.LibraryItems(cctx, req)
		took := time.Since(began)
		cancel()
		release()
		if err != nil {
			if providers.KindOf(err) == providers.ErrNotFound && cursor == "" {
				// The library disappeared after it was listed: nothing to read.
				return save(nil, "", true, nil)
			}
			return err
		}
		if page.Next == cursor && page.Next != "" {
			return errors.New("the server returned the same page cursor twice")
		}
		done := page.Next == ""
		if err := save(page.Items, page.Next, done, page.Total); err != nil {
			return err
		}
		s.pageDone(k)
		if budget != nil {
			*budget = *budget - 1
		}
		if done {
			s.clearPageCount(k)
			return nil
		}
		if budget != nil && *budget == 0 {
			return errYield
		}
		cursor = page.Next
		lib.Cursor = cursor
		req.Limit = nextLimit(req.Limit, maxLimit, took)
		if !incr && !s.manualRun && !s.opts.Window.Open(s.now()) {
			return errWindow
		}
		if s.opts.PageDelay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(max(s.opts.PageDelay, min(2*took, maxPageDelay))):
			}
		}
	}
}

// describe turns a provider error into a short message for the UI.
func describe(what string, err error) string {
	var pe *providers.Error
	if errors.As(err, &pe) && pe.Hint != "" {
		return "Could not " + what + ": " + pe.Hint
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Could not " + what + ": the server did not answer in time."
	}
	// Never echo request URLs: drop the URL a transport error carries.
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return "Could not " + what + ": " + strings.TrimSpace(msg)
}
