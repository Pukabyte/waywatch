package api

import (
	"net/http"

	"github.com/TaakoOfficial/waywatch/internal/apimonitor"
	"github.com/TaakoOfficial/waywatch/internal/auth"
)

func (s *Server) getAPIMonitor(w http.ResponseWriter, r *http.Request) error {
	v, err := apimonitor.Load(s.Config.APIMonitorDir)
	// Without a readable identity the server is unknown (0), so only accounts
	// that may see every server learn about the problem.
	if (v.Available || err != nil) && !principal(r).CanServer(v.ServerID) {
		return forbidden("This monitor belongs to a server outside your scope.")
	}
	if err != nil {
		v.Available, v.Problem = true, err.Error()
	}
	return ok(w, v)
}

func (s *Server) updateAPIMonitor(w http.ResponseWriter, r *http.Request) error {
	if err := requireGlobalRules(principal(r)); err != nil {
		return err
	}
	var c apimonitor.Config
	if err := decode(r, &c); err != nil {
		return err
	}
	if err := c.Validate(); err != nil {
		return badRequest(err.Error())
	}
	v, err := apimonitor.Load(s.Config.APIMonitorDir)
	if err != nil {
		return badRequest(err.Error())
	}
	if !v.Available {
		return badRequest("API request monitor is not configured")
	}
	if err := apimonitor.Save(s.Config.APIMonitorDir, c); err != nil {
		// The cause names paths on the host: log it, do not send it.
		s.Log.Error("save API request monitor settings", "err", err)
		return &apiError{Status: 500, Code: "internal", Message: "The alert settings could not be saved.",
			Hint: "Waywatch needs write access to the folder in WAYWATCH_API_MONITOR_DIR. The server log has the cause."}
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "api_monitor.updated", v.Username, map[string]any{"enabled": c.Enabled, "thresholds": c.Thresholds, "cooldown_seconds": c.Cooldown, "quiet_seconds": c.Quiet})
	return s.getAPIMonitor(w, r)
}
