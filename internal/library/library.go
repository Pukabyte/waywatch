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
// two complete passes in a row) and restorations, and publish one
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
	// Interval between complete passes of a server (default 6h). Negative
	// disables the scheduled sync; manual runs still work.
	Interval time.Duration
	// PageSize is the number of items requested per page (default 100).
	PageSize int
	// PageDelay is the pause between two pages of the same server (default 500ms).
	PageDelay time.Duration
	// Tick is how often due servers are checked (default 1 minute).
	Tick time.Duration
	// RetryAfter is how long a failed pass waits before it resumes (default 15 minutes).
	RetryAfter time.Duration
	// PageTimeout bounds one page request (default 60s).
	PageTimeout time.Duration
}

func (o *Options) defaults() {
	if o.Interval == 0 {
		o.Interval = 6 * time.Hour
	}
	if o.PageSize <= 0 {
		o.PageSize = 100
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

// maxPagesPerLibrary stops a listing that never ends (a misbehaving server
// returning a cursor forever): 20 000 pages of 100 items is two million items.
const maxPagesPerLibrary = 20000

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
	manual  map[int64]bool // servers whose pass was requested now
	running int64          // server being synced, 0 when idle
	wg      sync.WaitGroup
}

// New creates the service. prov may be nil in tests that only query.
func New(db *database.DB, srv *servers.Store, prov ProviderSource, hub *events.Hub, log *slog.Logger, opts Options) *Service {
	opts.defaults()
	return &Service{db: db, servers: srv, prov: prov, hub: hub, log: log, opts: opts, now: time.Now,
		wake: make(chan struct{}, 1), manual: map[int64]bool{}}
}

// Interval is the configured interval between passes (negative = scheduled sync off).
func (s *Service) Interval() time.Duration { return s.opts.Interval }

// Start launches the scheduler. It stops when ctx ends; call Wait afterwards.
func (s *Service) Start(ctx context.Context) error {
	if s.prov == nil {
		return errors.New("library: no provider source")
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.loop(ctx)
	}()
	return nil
}

// Wait blocks until the scheduler has stopped.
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
		if !st.Enabled || !(manual || s.due(st)) {
			continue
		}
		s.mu.Lock()
		s.running = sv.ID
		s.mu.Unlock()
		err = s.syncServer(ctx, sv)
		s.mu.Lock()
		s.running = 0
		s.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			s.log.Warn("library sync failed", "server_id", sv.ID, "err", err)
		}
	}
}

// due reports whether a server needs a pass now.
func (s *Service) due(st *SyncState) bool {
	now := s.now().UnixMilli()
	if st.LastError != "" && st.LastAttemptAt != nil && now-*st.LastAttemptAt < s.opts.RetryAfter.Milliseconds() {
		return false
	}
	if st.Running || st.LastCompleteAt == nil {
		return true
	}
	if s.opts.Interval < 0 {
		return false
	}
	return now-*st.LastCompleteAt >= s.opts.Interval.Milliseconds()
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
	for _, lib := range libs {
		if lib.Done {
			continue
		}
		if err := s.syncLibrary(ctx, sv, lister, st, lib); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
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

func (s *Service) syncLibrary(ctx context.Context, sv *servers.Server, lister providers.LibraryItemLister, st *SyncState, lib passLibrary) error {
	cursor := lib.Cursor
	for pages := 0; ; pages++ {
		if pages >= maxPagesPerLibrary {
			return errors.New("the server kept returning more pages; stopped after " + strconv.Itoa(maxPagesPerLibrary))
		}
		if pages > 0 {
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
		page, err := lister.LibraryItems(cctx, providers.LibraryItemsRequest{LibraryID: lib.ID, Cursor: cursor, Limit: s.opts.PageSize})
		cancel()
		release()
		if err != nil {
			if providers.KindOf(err) == providers.ErrNotFound && cursor == "" {
				// The library disappeared after it was listed: nothing to read.
				return s.savePage(ctx, sv.ID, st, lib, nil, "", true, nil)
			}
			return err
		}
		if page.Next == cursor && page.Next != "" {
			return errors.New("the server returned the same page cursor twice")
		}
		done := page.Next == ""
		if err := s.savePage(ctx, sv.ID, st, lib, page.Items, page.Next, done, page.Total); err != nil {
			return err
		}
		if done {
			return nil
		}
		cursor = page.Next
		lib.Cursor = cursor
		if s.opts.PageDelay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(s.opts.PageDelay):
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
