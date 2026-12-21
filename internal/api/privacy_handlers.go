package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/privacy"
	"github.com/TaakoOfficial/waywatch/internal/retention"
)

// privacyRoutes are the privacy and data retention endpoints.
func (s *Server) privacyRoutes() []route {
	return []route{
		{"GET", "/api/v1/privacy/settings", "Privacy", "Privacy settings: how client IP addresses are stored and how they are shown without users.view_ip", false, P(auth.PermSettingsManage), s.getPrivacySettings},
		{"PATCH", "/api/v1/privacy/settings", "Privacy", "Replace the privacy settings (ip_storage: full|truncated|none, ip_masking: hidden|network)", false, P(auth.PermSettingsManage), s.updatePrivacySettings},
		{"GET", "/api/v1/privacy/storage", "Privacy", "Database size, reusable free space and the row count of every table", false, P(auth.PermSettingsManage), s.getStorage},
		{"POST", "/api/v1/privacy/storage/compact", "Privacy", "Compact the database (VACUUM) and enable incremental auto-vacuum (body: confirm=true)", false, P(auth.PermSettingsManage), s.compactStorage},
		{"GET", "/api/v1/retention", "Privacy", "Retention policies with their period, default, rows due at the next run, and the last run", false, P(auth.PermSettingsManage), s.listRetention},
		{"POST", "/api/v1/retention/preview", "Privacy", "Preview policy changes ({policies: {key: days|null}}); nothing is saved or deleted", false, P(auth.PermSettingsManage), s.previewRetention},
		{"PATCH", "/api/v1/retention", "Privacy", "Change policies ({policies, confirm}); a shorter period that deletes data needs confirm=true, otherwise 409 with the preview", false, P(auth.PermSettingsManage), s.updateRetention},
		{"POST", "/api/v1/retention/run", "Privacy", "Run the retention job now and return its report", false, P(auth.PermSettingsManage), s.runRetention},
		{"POST", "/api/v1/privacy/history/preview", "Privacy", "Count the finished plays a deletion would remove (server_id, user_id, from, to)", false, P(auth.PermHistoryDelete), s.previewHistoryDelete},
		{"POST", "/api/v1/privacy/history/delete", "Privacy", "Delete finished plays by server, user and date range (confirm=true, expected_plays from the preview)", false, P(auth.PermHistoryDelete), s.deleteHistoryBulk},
		{"GET", "/api/v1/privacy/users/{id}/forget", "Privacy", "Preview forgetting a media user: plays, timelines, IP addresses and devices", false, P(auth.PermHistoryDelete), s.previewForgetUser},
		{"POST", "/api/v1/privacy/users/{id}/forget", "Privacy", "Forget a media user in Waywatch (confirm=true); their media server account is not touched", false, P(auth.PermHistoryDelete), s.forgetUser},
	}
}

// ipView returns how IP addresses are shown to the caller: unchanged with
// users.view_ip, otherwise as the privacy settings say (hidden or network).
// Every response that contains a client or sign-in address goes through it.
func (s *Server) ipView(r *http.Request) func(string) string {
	return s.Privacy.Viewer(r.Context(), principal(r).Can(auth.PermUsersViewIP))
}

func (s *Server) getPrivacySettings(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{
		"settings": s.Privacy.Settings(r.Context()),
		"defaults": privacy.Defaults(),
		// True only when an administrator loaded a local geolocation database (docs/privacy.md); never an outside service.
		"geolocation": s.Geo.Enabled(r.Context()),
	})
}

func (s *Server) updatePrivacySettings(w http.ResponseWriter, r *http.Request) error {
	var in privacy.Settings
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := in.Validate(); err != nil {
		return badRequest(err.Error())
	}
	prev := s.Privacy.Settings(r.Context())
	if err := s.Privacy.Update(r.Context(), in); err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "privacy.settings_updated", "",
		map[string]any{"from": prev, "to": in})
	return ok(w, map[string]any{"settings": in})
}

func (s *Server) getStorage(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Retention.Storage(r.Context())
	if err != nil {
		return err
	}
	return ok(w, st)
}

func (s *Server) compactStorage(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Confirm {
		return badRequest("Compacting pauses all writes while it runs and needs free disk space up to the database size; confirm with confirm: true.")
	}
	before, after, err := s.Retention.Compact(r.Context())
	if errors.Is(err, retention.ErrRunning) {
		return &apiError{Status: 409, Code: "busy", Message: err.Error()}
	}
	if err != nil {
		return &apiError{Status: 500, Code: "compact_failed", Message: "Compacting the database failed: " + err.Error(),
			Hint: "Check that the data directory has free space at least the size of the database."}
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "storage.compacted", "",
		map[string]any{"before_bytes": before.DatabaseBytes, "after_bytes": after.DatabaseBytes})
	return ok(w, map[string]any{"before": before, "after": after})
}

func (s *Server) listRetention(w http.ResponseWriter, r *http.Request) error {
	ps, err := s.Retention.Policies(r.Context())
	if err != nil {
		return err
	}
	last, err := s.Retention.LastRun(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"policies": ps, "last_run": last, "schedule": "daily"})
}

type retentionBody struct {
	Policies map[string]*int `json:"policies"`
	Confirm  bool            `json:"confirm"`
}

func retentionErr(err error) error {
	var ve *retention.ValidationError
	if errors.As(err, &ve) {
		return badRequest(ve.Msg)
	}
	return err
}

func (s *Server) previewRetention(w http.ResponseWriter, r *http.Request) error {
	var in retentionBody
	if err := decode(r, &in); err != nil {
		return err
	}
	changes, err := s.Retention.Preview(r.Context(), in.Policies)
	if err != nil {
		return retentionErr(err)
	}
	return ok(w, map[string]any{"changes": changes})
}

func (s *Server) updateRetention(w http.ResponseWriter, r *http.Request) error {
	var in retentionBody
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.Policies) == 0 {
		return badRequest("No policy changes given.")
	}
	changes, err := s.Retention.Update(r.Context(), in.Policies, in.Confirm)
	var ce *retention.ConfirmationError
	if errors.As(err, &ce) {
		var b errorBody
		b.Error.Code = "confirmation_required"
		b.Error.Message = "A shorter retention period deletes existing data at the next run."
		b.Error.Hint = "Review the counts in changes, then repeat the request with confirm: true."
		writeJSON(w, http.StatusConflict, map[string]any{"error": b.Error, "changes": ce.Changes})
		return nil
	}
	if err != nil {
		return retentionErr(err)
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "retention.updated", "",
		map[string]any{"changes": changes, "confirmed": in.Confirm})
	return ok(w, map[string]any{"changes": changes})
}

func (s *Server) runRetention(w http.ResponseWriter, r *http.Request) error {
	rep, err := s.Retention.Run(r.Context(), "manual")
	if errors.Is(err, retention.ErrRunning) {
		return &apiError{Status: 409, Code: "busy", Message: err.Error()}
	}
	if err != nil {
		return err
	}
	affected := map[string]int64{}
	for _, res := range rep.Results {
		if res.Affected > 0 {
			affected[res.Key] = res.Affected
		}
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "retention.run", "", map[string]any{"affected": affected})
	return ok(w, rep)
}

// ---------------------------------------------------------------- selective deletion

type historyDeleteBody struct {
	ServerID      *int64 `json:"server_id"`
	UserID        *int64 `json:"user_id"`
	From          *int64 `json:"from"`
	To            *int64 `json:"to"`
	Confirm       bool   `json:"confirm"`
	ExpectedPlays *int64 `json:"expected_plays"`
}

// historyFilterFor validates a deletion filter and limits it to the caller's servers.
func historyFilterFor(p *auth.Principal, in historyDeleteBody) (privacy.HistoryFilter, error) {
	f := privacy.HistoryFilter{ServerID: in.ServerID, UserID: in.UserID, From: in.From, To: in.To, Scope: p.ServerScope}
	if in.ServerID != nil && !p.CanServer(*in.ServerID) {
		return f, notFound("Server not found.")
	}
	if in.From != nil && in.To != nil && *in.From >= *in.To {
		return f, badRequest("The start of the date range must be before its end.")
	}
	if f.ServerID == nil && f.UserID == nil && f.From == nil && f.To == nil {
		return f, badRequest("Choose a server, a user or a date range.")
	}
	return f, nil
}

func (s *Server) previewHistoryDelete(w http.ResponseWriter, r *http.Request) error {
	var in historyDeleteBody
	if err := decode(r, &in); err != nil {
		return err
	}
	f, err := historyFilterFor(principal(r), in)
	if err != nil {
		return err
	}
	c, err := s.Privacy.PreviewHistory(r.Context(), f)
	if err != nil {
		return err
	}
	return ok(w, c)
}

func (s *Server) deleteHistoryBulk(w http.ResponseWriter, r *http.Request) error {
	var in historyDeleteBody
	if err := decode(r, &in); err != nil {
		return err
	}
	p := principal(r)
	f, err := historyFilterFor(p, in)
	if err != nil {
		return err
	}
	if !in.Confirm || in.ExpectedPlays == nil {
		return badRequest("Deleting history must be confirmed: send confirm: true and expected_plays from the preview.")
	}
	c, err := s.Privacy.PreviewHistory(r.Context(), f)
	if err != nil {
		return err
	}
	if c.Plays != *in.ExpectedPlays {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{"code": "preview_changed", "message": "The matching history changed since the preview.",
				"hint": "Review the new counts and confirm again."},
			"preview": c,
		})
		return nil
	}
	done, err := s.Privacy.DeleteHistory(r.Context(), f)
	details := map[string]any{"server_id": in.ServerID, "user_id": in.UserID, "from": in.From, "to": in.To,
		"plays": done.Plays, "events": done.Events}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "history.bulk_deleted", "", details)
	if err != nil {
		return err
	}
	return ok(w, done)
}

func (s *Server) previewForgetUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	c, err := s.Privacy.PreviewForget(r.Context(), id, principal(r).ServerScope)
	if errors.Is(err, privacy.ErrNotFound) {
		return notFound("User not found.")
	}
	if err != nil {
		return err
	}
	return ok(w, c)
}

func (s *Server) forgetUser(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Confirm {
		return badRequest("Forgetting a user deletes their history in Waywatch; confirm with confirm: true.")
	}
	p := principal(r)
	c, err := s.Privacy.ForgetUser(r.Context(), id, p.ServerScope)
	if errors.Is(err, privacy.ErrNotFound) {
		return notFound("User not found.")
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "privacy.user_forgotten", strconv.FormatInt(id, 10),
		map[string]any{"server_id": c.ServerID, "plays": c.Plays, "events": c.Events, "devices": c.Devices, "kept_active": c.Active})
	if err != nil {
		return err
	}
	return ok(w, c)
}
