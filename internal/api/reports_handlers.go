package api

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/reports"
)

// reportSendLimiter bounds "send now" per report.
var reportSendLimiter = newRateLimiter(3, time.Minute)

func (s *Server) reportRoutes() []route {
	return []route{
		{"GET", "/api/v1/reports/sections", "Reports", "Report sections, frequencies and ranges", false, P(auth.PermReportsView), s.reportCatalog},
		{"GET", "/api/v1/reports/channels", "Reports", "Notification channels a report can be sent to (names and kinds only)", false, P(auth.PermReportsManage), s.reportChannels},
		{"GET", "/api/v1/reports", "Reports", "List scheduled reports", false, P(auth.PermReportsView), s.listReports},
		{"POST", "/api/v1/reports", "Reports", "Create a scheduled report", false, P(auth.PermReportsManage), s.createReport},
		{"POST", "/api/v1/reports/preview", "Reports", "Build a report definition now for the period it would cover and return HTML, text and data; sends nothing", false, P(auth.PermReportsView), s.previewReport},
		{"GET", "/api/v1/reports/{id}", "Reports", "Get a scheduled report", false, P(auth.PermReportsView), s.getReport},
		{"PATCH", "/api/v1/reports/{id}", "Reports", "Replace a scheduled report", false, P(auth.PermReportsManage), s.updateReport},
		{"DELETE", "/api/v1/reports/{id}", "Reports", "Delete a scheduled report and its run history", false, P(auth.PermReportsManage), s.deleteReport},
		{"POST", "/api/v1/reports/{id}/send", "Reports", "Build and send a report now to its channels (one attempt per channel)", false, P(auth.PermReportsManage), s.sendReport},
		{"GET", "/api/v1/reports/{id}/runs", "Reports", "Run history, newest first (before, limit)", false, P(auth.PermReportsView), s.listReportRuns},
		{"GET", "/api/v1/reports/{id}/download", "Reports", "Download a report (?format=html|csv|json; optional run_id regenerates that run's period from current data)", false, P(auth.PermReportsView), s.downloadReport},
	}
}

func reportsErr(err error) error {
	if msg, ok := reports.IsValidation(err); ok {
		return badRequest(msg)
	}
	switch {
	case errors.Is(err, reports.ErrNotFound):
		return notFound("Report not found.")
	case errors.Is(err, reports.ErrRunNotFound):
		return notFound("Report run not found.")
	case errors.Is(err, reports.ErrBusy):
		return &apiError{Status: http.StatusConflict, Code: "busy", Message: "This report is already being sent. Try again when it has finished."}
	}
	return err
}

// reportVisible reports whether a server-scoped account may see a report:
// only reports restricted to servers it can access.
func reportVisible(p *auth.Principal, r *reports.Report) bool {
	if p.ServerScope == nil {
		return true
	}
	if r.ServerIDs == nil {
		return false
	}
	for _, id := range r.ServerIDs {
		if !p.CanServer(id) {
			return false
		}
	}
	return true
}

// requireGlobalReports refuses server-scoped accounts: reports are delivered
// to global notification channels.
func requireGlobalReports(p *auth.Principal) error {
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change or send reports.")
	}
	return nil
}

func (s *Server) visibleReport(r *http.Request) (*reports.Report, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return nil, err
	}
	rep, err := s.Reports.Get(r.Context(), id)
	if err != nil {
		return nil, reportsErr(err)
	}
	if !reportVisible(principal(r), rep) {
		return nil, notFound("Report not found.")
	}
	return rep, nil
}

func (s *Server) reportCatalog(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{
		"sections":    reports.Sections,
		"frequencies": []reports.Frequency{reports.Daily, reports.Weekly, reports.Monthly},
		"ranges":      []reports.RangeKind{reports.PreviousDay, reports.PreviousWeek, reports.PreviousMonth},
		"limits":      map[string]int{"max_reports": reports.MaxReports, "top_n_min": 3, "top_n_max": 25, "channels_max": 20},
	})
}

func (s *Server) reportChannels(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Notify.Store.ListChannels(r.Context())
	if err != nil {
		return err
	}
	out := make([]reports.ChannelRef, 0, len(list))
	for _, c := range list {
		out = append(out, reports.ChannelRef{ID: c.ID, Name: c.Name, Kind: string(c.Kind), Enabled: c.Enabled})
	}
	return ok(w, map[string]any{"channels": out})
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Reports.List(r.Context())
	if err != nil {
		return err
	}
	p := principal(r)
	out := []*reports.Report{}
	for _, rep := range list {
		if reportVisible(p, rep) {
			out = append(out, rep)
		}
	}
	return ok(w, map[string]any{"reports": out})
}

func (s *Server) getReport(w http.ResponseWriter, r *http.Request) error {
	rep, err := s.visibleReport(r)
	if err != nil {
		return err
	}
	return ok(w, rep)
}

func (s *Server) createReport(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalReports(p); err != nil {
		return err
	}
	var in reports.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	rep, err := s.Reports.Create(r.Context(), in)
	if err != nil {
		return reportsErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "report.created", rep.Name, map[string]any{"report_id": rep.ID, "channel_ids": rep.ChannelIDs})
	writeJSON(w, http.StatusCreated, rep)
	return nil
}

func (s *Server) updateReport(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalReports(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var in reports.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	rep, err := s.Reports.Update(r.Context(), id, in)
	if err != nil {
		return reportsErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "report.updated", rep.Name, map[string]any{"report_id": rep.ID, "channel_ids": rep.ChannelIDs, "enabled": rep.Enabled})
	return ok(w, rep)
}

func (s *Server) deleteReport(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalReports(p); err != nil {
		return err
	}
	rep, err := s.visibleReport(r)
	if err != nil {
		return err
	}
	if err := s.Reports.Delete(r.Context(), rep.ID); err != nil {
		return reportsErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "report.deleted", rep.Name, map[string]any{"report_id": rep.ID})
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) previewReport(w http.ResponseWriter, r *http.Request) error {
	var in reports.Input
	if err := decode(r, &in); err != nil {
		return err
	}
	p, err := s.Reports.CurrentPeriod(in)
	if err != nil {
		return reportsErr(err)
	}
	d, err := s.Reports.Build(r.Context(), in, p, principal(r).ServerScope)
	if err != nil {
		return reportsErr(err)
	}
	html, err := reports.RenderHTML(d, reports.LogoDataURI)
	if err != nil {
		return err
	}
	lead, text, fields := reports.RenderSummary(d)
	return ok(w, map[string]any{"html": html, "text": text, "lead": lead, "fields": fields, "data": d,
		"notice": "Built from current data for the period the report would cover if it ran now; nothing was sent."})
}

func (s *Server) sendReport(w http.ResponseWriter, r *http.Request) error {
	p := principal(r)
	if err := requireGlobalReports(p); err != nil {
		return err
	}
	rep, err := s.visibleReport(r)
	if err != nil {
		return err
	}
	if allowed, retry := reportSendLimiter.allow(strconv.FormatInt(rep.ID, 10)); !allowed {
		tooMany(w, retry)
		return nil
	}
	run, err := s.Reports.SendNow(r.Context(), rep.ID, p.Username)
	if err != nil {
		return reportsErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "report.sent", rep.Name, map[string]any{"report_id": rep.ID, "run_id": run.ID, "status": run.Status})
	return ok(w, run)
}

func (s *Server) listReportRuns(w http.ResponseWriter, r *http.Request) error {
	rep, err := s.visibleReport(r)
	if err != nil {
		return err
	}
	runs, err := s.Reports.Runs(r.Context(), rep.ID, queryInt(r, "before"), int(queryInt(r, "limit")))
	if err != nil {
		return reportsErr(err)
	}
	return ok(w, map[string]any{"runs": runs})
}

func (s *Server) downloadReport(w http.ResponseWriter, r *http.Request) error {
	rep, err := s.visibleReport(r)
	if err != nil {
		return err
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "html"
	}
	if format != "html" && format != "csv" && format != "json" {
		return badRequest("format must be html, csv or json")
	}
	var run *reports.Run
	if v := r.URL.Query().Get("run_id"); v != "" {
		runID, err := strconv.ParseInt(v, 10, 64)
		if err != nil || runID <= 0 {
			return badRequest("invalid run_id")
		}
		if run, err = s.Reports.Run(r.Context(), rep.ID, runID); err != nil {
			return reportsErr(err)
		}
	}
	d, err := s.Reports.BuildReport(r.Context(), rep, run, principal(r).ServerScope)
	if err != nil {
		return reportsErr(err)
	}
	var buf bytes.Buffer
	var ctype string
	switch format {
	case "html":
		html, err := reports.RenderHTML(d, reports.LogoDataURI)
		if err != nil {
			return err
		}
		buf.WriteString(html)
		ctype = "text/html; charset=utf-8"
		// If the file is opened from the API directly, it still cannot run
		// anything or load remote resources.
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'")
	case "csv":
		if err := reports.RenderCSV(&buf, d); err != nil {
			return err
		}
		ctype = "text/csv; charset=utf-8"
	case "json":
		if err := reports.RenderJSON(&buf, d); err != nil {
			return err
		}
		ctype = "application/json; charset=utf-8"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+reports.FileName(d, format)+`"`)
	_, _ = w.Write(buf.Bytes())
	return nil
}
