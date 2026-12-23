package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/imports"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// importRoutes are the historical data import endpoints (docs/imports.md).
func (s *Server) importRoutes() []route {
	perm := P(auth.PermHistoryImport)
	return []route{
		{"GET", "/api/v1/imports/schedules", "Imports", "Automatic history import schedules", false, perm, s.listImportSchedules},
		{"PATCH", "/api/v1/imports/schedules/{server}", "Imports", "Enable or change an automatic Emby, Plex or Silo history import schedule (recent seven days)", false, perm, s.updateImportSchedule},
		{"GET", "/api/v1/imports/sources", "Imports", "Supported sources, unsupported ones with the reason, servers that can provide history and the CSV fields", false, perm, s.importSources},
		{"GET", "/api/v1/imports", "Imports", "Imports, newest first", false, perm, s.listImports},
		{"POST", "/api/v1/imports/upload", "Imports", "Upload a file as a new import (?kind=&name=; the request body is the file, at most 1 GiB)", false, perm, s.uploadImport},
		{"POST", "/api/v1/imports/pull", "Imports", "Read history from a configured server and analyze it (body: server_id, time_zone, since)", false, perm, s.pullImport},
		{"GET", "/api/v1/imports/targets/{server}/users", "Imports", "Media users of a server, for manual user mapping (?q=)", false, perm, s.importTargetUsers},
		{"GET", "/api/v1/imports/{id}", "Imports", "One import: status, progress, summary and the first row errors", false, perm, s.getImport},
		{"GET", "/api/v1/imports/{id}/columns", "Imports", "Header and first rows of an uploaded CSV (?delimiter=)", false, perm, s.importColumns},
		{"POST", "/api/v1/imports/{id}/analyze", "Imports", "Parse the source into a preview (body: time_zone, csv)", false, perm, s.analyzeImport},
		{"GET", "/api/v1/imports/{id}/preview", "Imports", "Source servers and users with match suggestions, sample rows and what is still undecided", false, perm, s.previewImport},
		{"POST", "/api/v1/imports/{id}/mapping", "Imports", "Save the server and user mapping and the duplicate settings", false, perm, s.mappingImport},
		{"GET", "/api/v1/imports/{id}/duplicates", "Imports", "Rows that duplicate existing history under the saved mapping", false, perm, s.importDuplicates},
		{"POST", "/api/v1/imports/{id}/commit", "Imports", "Write the plays in the background (body: confirm=true); a cancel or failure removes them all", false, perm, s.commitImport},
		{"POST", "/api/v1/imports/{id}/cancel", "Imports", "Cancel the running analysis or commit", false, perm, s.cancelImport},
		{"POST", "/api/v1/imports/{id}/rollback", "Imports", "Delete every play the import created (body: confirm=true)", false, perm, s.rollbackImport},
		{"DELETE", "/api/v1/imports/{id}", "Imports", "Discard an import that is not committed", false, perm, s.deleteImport},
		{"GET", "/api/v1/history/{id}/provenance", "History", "Where an imported play came from", false, P(auth.PermHistoryView), s.playProvenance},
	}
}

func (s *Server) listImportSchedules(w http.ResponseWriter, r *http.Request) error {
	if err := s.importsReady(); err != nil {
		return err
	}
	list, err := s.Imports.ListHistorySchedules(r.Context())
	if err != nil {
		return err
	}
	out := make([]imports.HistorySchedule, 0, len(list))
	for _, x := range list {
		if principal(r).CanServer(x.ServerID) {
			out = append(out, x)
		}
	}
	return ok(w, map[string]any{"items": out})
}

func (s *Server) updateImportSchedule(w http.ResponseWriter, r *http.Request) error {
	if err := s.importsReady(); err != nil {
		return err
	}
	id, err := pathID(r, "server")
	if err != nil {
		return err
	}
	if !principal(r).CanServer(id) {
		return notFound("Server not found.")
	}
	var body struct {
		Enabled         *bool   `json:"enabled"`
		IntervalSeconds *int64  `json:"interval_seconds"`
		TimeZone        *string `json:"time_zone"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	x := imports.HistorySchedule{ServerID: id}
	list, err := s.Imports.ListHistorySchedules(r.Context())
	if err != nil {
		return err
	}
	for _, current := range list {
		if current.ServerID == id {
			x = current
			break
		}
	}
	if body.Enabled != nil {
		x.Enabled = *body.Enabled
	}
	if body.IntervalSeconds != nil {
		x.IntervalSeconds = *body.IntervalSeconds
	}
	if body.TimeZone != nil {
		x.TimeZone = *body.TimeZone
	}
	if err := s.Imports.SetHistorySchedule(r.Context(), x); err != nil {
		return importErr(err)
	}
	return ok(w, map[string]bool{"ok": true})
}

// importErr converts import service errors to API errors.
func importErr(err error) error {
	var se *imports.StateError
	var ie *imports.InputError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, imports.ErrNotFound):
		return notFound("Import not found.")
	case errors.Is(err, imports.ErrBusy):
		return &apiError{Status: http.StatusConflict, Code: "busy", Message: err.Error()}
	case errors.Is(err, imports.ErrTooLarge):
		return &apiError{Status: http.StatusRequestEntityTooLarge, Code: "too_large", Message: "The file is larger than the 1 GiB upload limit."}
	case errors.As(err, &se):
		return &apiError{Status: http.StatusConflict, Code: "conflict", Message: se.Msg}
	case errors.As(err, &ie):
		return badRequest(ie.Msg)
	}
	var pe *providers.Error
	if errors.As(err, &pe) {
		msg := "The media server request failed (" + string(pe.Kind) + ")."
		return &apiError{Status: http.StatusBadGateway, Code: "provider_" + string(pe.Kind), Message: msg, Hint: pe.Hint}
	}
	return err
}

func (s *Server) importsReady() error {
	if s.Imports == nil {
		return &apiError{Status: http.StatusServiceUnavailable, Code: "unavailable", Message: "Imports are not available."}
	}
	return nil
}

func scopeOf(r *http.Request) func(int64) bool {
	p := principal(r)
	return p.CanServer
}

func (s *Server) importSources(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	list, err := s.Servers.List(r.Context())
	if err != nil {
		return err
	}
	type pullServer struct {
		ID        int64                      `json:"id"`
		Name      string                     `json:"name"`
		Provider  providers.Kind             `json:"provider"`
		Available bool                       `json:"available"`
		Status    providers.CapabilityStatus `json:"status"`
	}
	servers := []pullServer{}
	for _, sv := range list {
		if !p.CanServer(sv.ID) {
			continue
		}
		st, ok := sv.Capabilities[providers.CapHistoryImport]
		if !ok {
			st = providers.CapabilityStatus{Support: providers.SupportUnknown}
		}
		servers = append(servers, pullServer{ID: sv.ID, Name: sv.Name, Provider: sv.Provider, Available: st.Support.Available(), Status: st})
	}
	return ok(w, map[string]any{
		"sources":        imports.Sources,
		"not_supported":  imports.NotSupported,
		"servers":        servers,
		"csv_fields":     imports.GenericFields,
		"max_upload":     imports.DefaultMaxUpload,
		"server_version": s.Version,
	})
}

func (s *Server) listImports(w http.ResponseWriter, r *http.Request) error {
	if err := s.importsReady(); err != nil {
		return err
	}
	list, err := s.Imports.List(r.Context())
	if err != nil {
		return err
	}
	p := principal(r)
	if p.ServerScope != nil {
		out := []*imports.Import{}
		for _, imp := range list {
			// The list omits targets; load them for the visibility check.
			if full, err := s.Imports.Get(r.Context(), imp.ID); err == nil && importVisible(p, full) {
				imp.Targets = full.Targets
				out = append(out, imp)
			}
		}
		list = out
	}
	return ok(w, map[string]any{"items": list})
}

// importVisible reports whether the caller may see and act on an import.
// Uploads are not tied to a server until they are mapped, so accounts
// restricted to specific servers only see imports they created, and only
// while the source server, the mapped targets and the servers written to
// all lie within their scope.
func importVisible(p *auth.Principal, imp *imports.Import) bool {
	if p.ServerScope == nil {
		return true
	}
	if imp.CreatedBy != p.Username {
		return false
	}
	if imp.SourceServerID != nil && !p.CanServer(*imp.SourceServerID) {
		return false
	}
	for _, d := range imp.Mapping.Servers {
		if d.TargetServerID != nil && !p.CanServer(*d.TargetServerID) {
			return false
		}
	}
	for _, id := range imp.Targets {
		if !p.CanServer(id) {
			return false
		}
	}
	return true
}

func (s *Server) uploadImport(w http.ResponseWriter, r *http.Request) error {
	if err := s.importsReady(); err != nil {
		return err
	}
	if r.ContentLength > s.Imports.MaxUpload {
		return importErr(imports.ErrTooLarge)
	}
	// Large files take longer than the server-wide read timeout.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Hour))
	q := r.URL.Query()
	p := principal(r)
	imp, err := s.Imports.CreateUpload(r.Context(), imports.Kind(q.Get("kind")), q.Get("name"), r.Body, p.Username)
	if err != nil {
		return importErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "import.uploaded", strconv.FormatInt(imp.ID, 10),
		map[string]any{"kind": imp.Kind, "file_name": imp.FileName, "bytes": imp.FileSize})
	writeJSON(w, http.StatusCreated, imp)
	return nil
}

func (s *Server) pullImport(w http.ResponseWriter, r *http.Request) error {
	if err := s.importsReady(); err != nil {
		return err
	}
	var body struct {
		ServerID int64  `json:"server_id"`
		TimeZone string `json:"time_zone"`
		Since    int64  `json:"since"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	p := principal(r)
	if body.ServerID <= 0 || !p.CanServer(body.ServerID) {
		return notFound("Server not found.")
	}
	imp, err := s.Imports.CreatePull(r.Context(), body.ServerID, imports.Options{TimeZone: body.TimeZone, Since: body.Since}, p.Username)
	if err != nil {
		return importErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "import.pulled", strconv.FormatInt(imp.ID, 10), map[string]any{"server_id": body.ServerID})
	writeJSON(w, http.StatusCreated, imp)
	return nil
}

// importID returns the {id} of an import the caller may see.
func (s *Server) importID(r *http.Request) (int64, error) {
	if err := s.importsReady(); err != nil {
		return 0, err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return 0, err
	}
	if p := principal(r); p.ServerScope != nil {
		imp, err := s.Imports.Get(r.Context(), id)
		if err != nil {
			return 0, importErr(err)
		}
		if !importVisible(p, imp) {
			return 0, importErr(imports.ErrNotFound)
		}
	}
	return id, nil
}

func (s *Server) getImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	imp, err := s.Imports.Get(r.Context(), id)
	if err != nil {
		return importErr(err)
	}
	return ok(w, imp)
}

func (s *Server) importColumns(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	sn, err := s.Imports.Sniff(r.Context(), id, r.URL.Query().Get("delimiter"))
	if err != nil {
		return importErr(err)
	}
	return ok(w, sn)
}

func (s *Server) analyzeImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	var opt imports.Options
	if err := decode(r, &opt); err != nil {
		return err
	}
	if err := s.Imports.Analyze(r.Context(), id, opt); err != nil {
		return importErr(err)
	}
	imp, err := s.Imports.Get(r.Context(), id)
	if err != nil {
		return importErr(err)
	}
	writeJSON(w, http.StatusAccepted, imp)
	return nil
}

func (s *Server) previewImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	pv, err := s.Imports.Preview(r.Context(), id, scopeOf(r))
	if err != nil {
		return importErr(err)
	}
	if !principal(r).Can(auth.PermUsersViewIP) {
		for i := range pv.Sample {
			pv.Sample[i].Play.RemoteAddress = ""
		}
	}
	return ok(w, pv)
}

func (s *Server) mappingImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	var m imports.Mapping
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return badRequest("Invalid JSON body: " + err.Error())
	}
	if err := s.Imports.SetMapping(r.Context(), id, m, scopeOf(r)); err != nil {
		return importErr(err)
	}
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) importDuplicates(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	d, err := s.Imports.Duplicates(r.Context(), id)
	if err != nil {
		return importErr(err)
	}
	return ok(w, d)
}

type confirmBody struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) commitImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	var body confirmBody
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Confirm {
		return badRequest("Confirm the import (confirm=true).")
	}
	if err := s.Imports.Commit(r.Context(), id, scopeOf(r)); err != nil {
		return importErr(err)
	}
	p := principal(r)
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "import.committed", strconv.FormatInt(id, 10), nil)
	imp, err := s.Imports.Get(r.Context(), id)
	if err != nil {
		return importErr(err)
	}
	writeJSON(w, http.StatusAccepted, imp)
	return nil
}

func (s *Server) cancelImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	if err := s.Imports.Cancel(id); err != nil {
		return importErr(err)
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "import.cancelled", strconv.FormatInt(id, 10), nil)
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) rollbackImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	var body confirmBody
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Confirm {
		return badRequest("Confirm the rollback (confirm=true).")
	}
	if err := s.Imports.Rollback(r.Context(), id, scopeOf(r)); err != nil {
		return importErr(err)
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "import.rolled_back", strconv.FormatInt(id, 10), nil)
	imp, err := s.Imports.Get(r.Context(), id)
	if err != nil {
		return importErr(err)
	}
	writeJSON(w, http.StatusAccepted, imp)
	return nil
}

func (s *Server) deleteImport(w http.ResponseWriter, r *http.Request) error {
	id, err := s.importID(r)
	if err != nil {
		return err
	}
	if err := s.Imports.Delete(r.Context(), id); err != nil {
		return importErr(err)
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "import.deleted", strconv.FormatInt(id, 10), nil)
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) importTargetUsers(w http.ResponseWriter, r *http.Request) error {
	if err := s.importsReady(); err != nil {
		return err
	}
	sid, err := pathID(r, "server")
	if err != nil {
		return err
	}
	if !principal(r).CanServer(sid) {
		return notFound("Server not found.")
	}
	q := r.URL.Query().Get("q")
	if len(q) > 100 {
		return badRequest("search text is too long")
	}
	users, err := s.Imports.TargetUsers(r.Context(), sid, q)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": users})
}

// playProvenance returns where a play came from. Live plays report
// imported=false.
func (s *Server) playProvenance(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var serverID int64
	var source, prov string
	var importID sql.NullInt64
	var importKey, kind, fileName, status, createdBy sql.NullString
	var createdAt, committedAt sql.NullInt64
	err = s.DB.R.QueryRowContext(r.Context(), `SELECT p.server_id,p.source,p.provenance,p.import_id,p.import_key,
		i.kind,i.file_name,i.status,i.created_by,i.created_at,i.committed_at
		FROM plays p LEFT JOIN imports i ON i.id=p.import_id WHERE p.id=?`, id).
		Scan(&serverID, &source, &prov, &importID, &importKey, &kind, &fileName, &status, &createdBy, &createdAt, &committedAt)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !principal(r).CanServer(serverID)) {
		return notFound("Play not found.")
	}
	if err != nil {
		return err
	}
	out := map[string]any{"play_id": id, "source": source, "imported": importKey.Valid}
	var details map[string]any
	if json.Unmarshal([]byte(prov), &details) == nil && importKey.Valid {
		out["details"] = details
	}
	if importID.Valid {
		out["import"] = map[string]any{"id": importID.Int64, "kind": kind.String, "file_name": fileName.String, "status": status.String,
			"created_by": createdBy.String, "created_at": createdAt.Int64, "committed_at": nullableInt(committedAt)}
	}
	return ok(w, out)
}

func nullableInt(v sql.NullInt64) any {
	if !v.Valid {
		return nil
	}
	return v.Int64
}
