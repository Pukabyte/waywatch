package api

import (
	"net/http"
	"os"

	"github.com/TaakoOfficial/waywatch/internal/apimonitor"
	"github.com/TaakoOfficial/waywatch/internal/auth"
)

func (s *Server) getAPIMonitor(w http.ResponseWriter, r *http.Request) error {
	v, e := apimonitor.Load(os.Getenv("WAYWATCH_API_MONITOR_DIR"))
	if e != nil {
		return badRequest(e.Error())
	}
	if v.Available && !principal(r).CanServer(v.ServerID) {
		return forbidden("This monitor belongs to a server outside your scope.")
	}
	return ok(w, v)
}
func (s *Server) updateAPIMonitor(w http.ResponseWriter, r *http.Request) error {
	if e := requireGlobalRules(principal(r)); e != nil {
		return e
	}
	var c apimonitor.Config
	if e := decode(r, &c); e != nil {
		return e
	}
	if e := apimonitor.Save(os.Getenv("WAYWATCH_API_MONITOR_DIR"), c); e != nil {
		return badRequest(e.Error())
	}
	v, err := apimonitor.Load(os.Getenv("WAYWATCH_API_MONITOR_DIR"))
	if err != nil {
		return badRequest(err.Error())
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "api_monitor.updated", v.Username, map[string]any{"enabled": c.Enabled, "thresholds": c.Thresholds, "cooldown_seconds": c.Cooldown, "quiet_seconds": c.Quiet})
	return s.getAPIMonitor(w, r)
}
