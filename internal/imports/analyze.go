package imports

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// stager validates parsed rows and writes them to import_rows in batches.
type stager struct {
	s        *Service
	ctx      context.Context
	importID int64
	now      time.Time
	// serverKey/serverName override the row's own (server pulls).
	serverKey, serverName string

	buf   []stagedRow
	seq   int64
	sum   Summary
	errs  []RowError
	nErrs int64
}

type stagedRow struct {
	key, serverKey, serverName, userKey, userID, userName, itemID, title string
	started                                                              int64
	data                                                                 []byte
	approxStart, derivedStop, approxWatched, address                     bool
}

// userKey identifies a source user: by id when the source has one, by name
// otherwise. Names are only ever used to group rows, never to merge accounts.
func userKey(h *providers.HistoricalPlay) string {
	switch {
	case h.UserID != "":
		return "id:" + h.UserID
	case h.UserName != "":
		return "name:" + strings.ToLower(h.UserName)
	}
	return ""
}

func (st *stager) rowErr(row, msg string) {
	st.sum.Rows++
	st.sum.Invalid++
	st.nErrs++
	if len(st.errs) < maxRowErrors {
		st.errs = append(st.errs, RowError{Row: clean(row, 80), Message: clean(msg, 300)})
	}
}

func (st *stager) note(n string) {
	if len(st.sum.Notes) < 20 {
		st.sum.Notes = append(st.sum.Notes, n)
	}
}

func (st *stager) add(h providers.HistoricalPlay) error {
	if st.serverKey != "" {
		h.ServerKey, h.ServerName = st.serverKey, st.serverName
	}
	if err := validate(&h, st.now); err != nil {
		st.rowErr(rowLabel(&h), err.Error())
		return nil
	}
	st.sum.Rows++
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	st.seq++
	st.buf = append(st.buf, stagedRow{
		key: h.Key, serverKey: clean(h.ServerKey, 200), serverName: clean(h.ServerName, 200), userKey: clean(userKey(&h), 300),
		userID: clean(h.UserID, 200), userName: h.UserName, itemID: clean(h.Item.ID, 200), title: h.Item.Title,
		started: h.StartedAt.UnixMilli(), data: data,
		approxStart: h.StartApprox, derivedStop: h.StopDerived, approxWatched: h.WatchedApprox, address: h.RemoteAddress != "",
	})
	if len(st.buf) >= batchSize {
		return st.flush()
	}
	return nil
}

func rowLabel(h *providers.HistoricalPlay) string {
	if h.SourceID != "" {
		return "row " + h.SourceID
	}
	if h.Item.Title != "" {
		return h.Item.Title
	}
	return h.Key
}

// flush writes the buffer in one short transaction. Rows whose key is
// already staged are duplicates within the source.
func (st *stager) flush() error {
	if len(st.buf) == 0 {
		return nil
	}
	err := st.s.db.Tx(st.ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(st.ctx, `INSERT INTO import_rows(import_id,seq,source_key,server_key,server_name,user_key,user_id,user_name,item_id,title,started_at,data)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(import_id,source_key) DO NOTHING`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		base := st.seq - int64(len(st.buf))
		for i, r := range st.buf {
			res, err := stmt.ExecContext(st.ctx, st.importID, base+int64(i)+1, r.key, r.serverKey, r.serverName, r.userKey, r.userID, r.userName, r.itemID, r.title, r.started, string(r.data))
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				st.sum.DuplicatesInFile++
				continue
			}
			st.sum.Staged++
			for _, c := range []struct {
				on bool
				n  *int64
			}{{r.approxStart, &st.sum.ApproxStart}, {r.derivedStop, &st.sum.DerivedStop}, {r.approxWatched, &st.sum.ApproxWatched}, {r.address, &st.sum.WithAddress}} {
				if c.on {
					*c.n++
				}
			}
			if st.sum.FirstStartedAt == nil || r.started < *st.sum.FirstStartedAt {
				st.sum.FirstStartedAt = ptrInt64(r.started)
			}
			if st.sum.LastStartedAt == nil || r.started > *st.sum.LastStartedAt {
				st.sum.LastStartedAt = ptrInt64(r.started)
			}
		}
		return nil
	})
	st.buf = st.buf[:0]
	return err
}

// location resolves the time zone option.
func location(name string) (*time.Location, error) {
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil || len(name) > 64 {
		return nil, inputErr("Unknown time zone %q.", truncate(name, 64))
	}
	return loc, nil
}

func (s *Service) validateOptions(kind Kind, provider providers.Kind, opt *Options) error {
	if _, err := location(opt.TimeZone); err != nil {
		return err
	}
	needsTZ := kind == KindPlaybackReporting || (kind == KindServerPull && provider != providers.KindSilo && provider != providers.KindPlex) ||
		(kind == KindGenericCSV && opt.CSV != nil && opt.CSV.TimeFormat == "local")
	if needsTZ && opt.TimeZone == "" {
		return inputErr("Choose the time zone of the media server host: this source stores local times without a time zone.")
	}
	if kind == KindGenericCSV {
		if err := opt.CSV.Validate(); err != nil {
			return inputErr("%s", err.Error())
		}
	} else {
		opt.CSV = nil
	}
	if kind != KindServerPull {
		opt.Since = 0
	}
	if opt.Since < 0 {
		return inputErr("Invalid start date.")
	}
	return nil
}

// Analyze (re)parses an uploaded import with opt into the staging table.
func (s *Service) Analyze(ctx context.Context, id int64, opt Options) error {
	imp, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	var prov providers.Kind
	if imp.Kind == KindServerPull {
		if imp.SourceServerID == nil {
			return stateErr("The server this import reads from has been deleted.")
		}
		srv, err := s.servers.Get(ctx, *imp.SourceServerID)
		if err != nil {
			return err
		}
		prov = srv.Provider
	}
	if err := s.validateOptions(imp.Kind, prov, &opt); err != nil {
		return err
	}
	if imp.Kind != KindServerPull {
		if _, err := os.Stat(s.filePath(id)); err != nil {
			return stateErr("The uploaded file is no longer available. Upload it again.")
		}
	}
	ob, _ := json.Marshal(opt)
	if _, err := s.db.W.ExecContext(ctx, `UPDATE imports SET options=? WHERE id=? AND status IN (?,?,?)`, string(ob), id, StatusUploaded, StatusReady, StatusFailed); err != nil {
		return err
	}
	if err := s.transition(ctx, id, StatusAnalyzing, StatusUploaded, StatusReady, StatusFailed); err != nil {
		return err
	}
	unit := "bytes"
	if imp.Kind == KindServerPull {
		unit = "rows"
	}
	err = s.run(id, StatusAnalyzing, unit, func(ctx context.Context, j *job) { s.analyze(ctx, j, imp, opt) })
	if err != nil {
		_ = s.setStatus(context.WithoutCancel(ctx), id, imp.Status, imp.Message)
	}
	return err
}

func (s *Service) analyze(ctx context.Context, j *job, imp *Import, opt Options) {
	id := imp.ID
	fail := func(status, msg string) {
		if s.shutdown() {
			return // recovered on the next start
		}
		cctx, cancel := s.cleanupCtx()
		defer cancel()
		_ = s.clearStaging(cctx, id)
		_ = s.setStatus(cctx, id, status, msg)
	}
	if err := s.clearStaging(ctx, id); err != nil {
		if j.userCancel.Load() {
			// Cancelled before reading started.
			fail(StatusUploaded, "Analysis cancelled.")
		} else {
			fail(StatusFailed, "Could not clear the previous analysis: "+err.Error())
		}
		return
	}
	loc, _ := location(opt.TimeZone)
	st := &stager{s: s, ctx: ctx, importID: id, now: s.now()}
	var err error
	if imp.Kind == KindServerPull {
		err = s.pull(ctx, j, imp, opt, loc, st)
	} else {
		err = s.parseFile(ctx, j, imp, opt, loc, st)
	}
	if err == nil {
		err = st.flush()
	}
	if err != nil {
		switch {
		case j.userCancel.Load():
			fail(StatusUploaded, "Analysis cancelled.")
		case s.shutdown():
		default:
			fail(StatusFailed, "Analysis failed: "+userMessage(err))
		}
		return
	}
	if st.sum.Staged == 0 {
		st.note("No plays could be read from this source.")
	}
	sb, _ := json.Marshal(st.sum)
	eb, _ := json.Marshal(st.errs)
	if st.errs == nil {
		eb = []byte("[]")
	}
	_, err = s.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE imports SET status=?, summary=?, errors=?, error_count=?, mapping='{}', message='', updated_at=? WHERE id=?`,
		StatusReady, string(sb), string(eb), st.nErrs, s.now().UnixMilli(), id)
	if err != nil {
		s.log.Error("save import analysis", "import_id", id, "err", err)
	}
}

func (s *Service) parseFile(ctx context.Context, j *job, imp *Import, opt Options, loc *time.Location, st *stager) error {
	parse, err := parserFor(imp.Kind)
	if err != nil {
		return err
	}
	f, err := os.Open(s.filePath(imp.ID))
	if err != nil {
		return errors.New("the uploaded file is no longer available")
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil {
		j.total.Store(fi.Size())
	}
	return parse(ctx, countingReader{r: f, n: &j.done}, opt, loc, sink{emit: st.add, rowErr: st.rowErr, note: st.note})
}

// pull reads history from the configured server through its adapter.
func (s *Service) pull(ctx context.Context, j *job, imp *Import, opt Options, loc *time.Location, st *stager) error {
	prov, srv, err := s.importer(ctx, *imp.SourceServerID)
	if err != nil {
		return err
	}
	// Server-pull imports create a provider for this one operation. Providers
	// that use a local database keep a handle open, so release it before the
	// import job exits instead of leaking a handle on every pull.
	if closer, ok := prov.(interface{ Close() error }); ok {
		defer func() {
			if err := closer.Close(); err != nil {
				s.log.Warn("close history import provider", "server_id", srv.ID, "err", err)
			}
		}()
	}
	st.serverKey, st.serverName = serverPullKey(srv.ID), srv.Name
	o := providers.HistoryImportOptions{Location: loc, RowError: func(row string, err error) { st.rowErr(row, err.Error()) }}
	if opt.Since > 0 {
		o.Since = time.UnixMilli(opt.Since)
	}
	switch srv.Provider {
	case providers.KindSilo:
	case providers.KindPlex:
		st.note("Plex's history records only when an item was marked watched. Each entry is imported as a completed play starting at that time, with no watched time, stop time, play method or client.")
	default:
		st.note("Playback Reporting records when it first saw a play (Jellyfin: about 20 seconds after the start). Jellyfin's table has no stop time or pauses; those are imported as unknown.")
	}
	return prov.ImportHistory(ctx, o, func(h providers.HistoricalPlay) error {
		j.done.Add(1)
		return st.add(h)
	})
}

func serverPullKey(id int64) string { return "server:" + strconv.FormatInt(id, 10) }

// importer builds the adapter for a stored server and checks that it can
// read history now. A missing plugin is reported with the server's own note.
func (s *Service) importer(ctx context.Context, serverID int64) (providers.HistoryImporter, *servers.Server, error) {
	srv, cfg, err := s.servers.ProviderConfig(ctx, serverID)
	if err != nil {
		return nil, nil, err
	}
	p, err := providers.New(srv.Provider, cfg)
	if err != nil {
		return nil, nil, err
	}
	hi, ok := p.(providers.HistoryImporter)
	if !ok {
		return nil, nil, inputErr("Waywatch cannot read history from %s servers.", srv.Provider)
	}
	caps, err := p.DetectCapabilities(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("check the server: %w", err)
	}
	st := caps[providers.CapHistoryImport]
	if !st.Support.Available() {
		msg := "This server cannot provide play history."
		if st.Support == providers.SupportPluginAbsent {
			msg = "The Playback Reporting plugin is not installed or not active on this server."
		}
		if st.Note != "" {
			msg += " " + st.Note
		}
		return nil, nil, inputErr("%s", msg)
	}
	return hi, srv, nil
}

// CreatePull creates a server-pull import and starts reading.
func (s *Service) CreatePull(ctx context.Context, serverID int64, opt Options, actor string) (*Import, error) {
	srv, err := s.servers.Get(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if err := s.validateOptions(KindServerPull, srv.Provider, &opt); err != nil {
		return nil, err
	}
	if n, err := s.openImports(ctx); err != nil {
		return nil, err
	} else if n >= maxOpenImports {
		return nil, stateErr("There are already %d unfinished imports. Commit or delete some first.", n)
	}
	// Check the plugin before creating anything, so a missing plugin is a
	// clear error rather than a failed import.
	check, _, err := s.importer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if closer, ok := check.(interface{ Close() error }); ok {
		_ = closer.Close()
	}
	now := s.now().UnixMilli()
	ob, _ := json.Marshal(opt)
	var id int64
	err = s.db.W.QueryRowContext(ctx, `INSERT INTO imports(kind,status,file_name,source_server_id,options,created_by,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?) RETURNING id`, string(KindServerPull), StatusUploaded, srv.Name, serverID, string(ob), actor, now, now).Scan(&id)
	if err != nil {
		return nil, err
	}
	if err := s.Analyze(ctx, id, opt); err != nil {
		// Analyze can refuse a pull while another import owns the single job
		// slot. Do not leave that just-created Uploaded import consuming one
		// of the open-import limit.
		cctx, cancel := s.cleanupCtx()
		_ = s.Delete(cctx, id)
		cancel()
		return nil, err
	}
	return s.Get(ctx, id)
}

// userMessage shortens an error for display, keeping provider hints.
func userMessage(err error) string {
	var pe *providers.Error
	if errors.As(err, &pe) && pe.Hint != "" {
		return pe.Hint
	}
	var ie *InputError
	if errors.As(err, &ie) {
		return ie.Msg
	}
	return clean(err.Error(), 400)
}
