package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/notify"
	"github.com/TaakoOfficial/waywatch/internal/rules"
)

// ruleRoutes are the automated rules endpoints. Enforcing rules additionally
// need streams.message / streams.terminate; that is checked per rule.
func (s *Server) ruleRoutes() []route {
	return []route{
		{"GET", "/api/v1/rules/catalog", "Rules", "Conditions with parameters, filters and allowed actions; per-server action support; enforcement settings; agents and probe checks rules can be limited to", false, P(auth.PermRulesView), s.rulesCatalog},
		{"GET", "/api/v1/rules", "Rules", "List automated rules", false, P(auth.PermRulesView), s.listRules},
		{"POST", "/api/v1/rules", "Rules", "Create an automated rule (dry-run unless dry_run is false; enforce needs the stream permissions)", false, P(auth.PermRulesManage), s.createRule},
		{"GET", "/api/v1/rules/log", "Rules", "Rule activity log, newest first (rule_id, status, before, limit)", false, P(auth.PermRulesView), s.listRuleLog},
		{"POST", "/api/v1/rules/test", "Rules", "Test a rule without acting: mode=now (current sessions) or replay (days of history)", false, P(auth.PermRulesManage), s.testRule},
		{"GET", "/api/v1/rules/settings", "Rules", "Global enforcement switches (rules.view or settings.manage)", false, nil, s.getRuleSettings},
		{"PATCH", "/api/v1/rules/settings", "Rules", "Change the global enforcement switches (turning one on needs confirm: true)", false, P(auth.PermSettingsManage), s.updateRuleSettings},
		{"GET", "/api/v1/rules/{id}", "Rules", "Get an automated rule", false, P(auth.PermRulesView), s.getRule},
		{"PATCH", "/api/v1/rules/{id}", "Rules", "Replace an automated rule", false, P(auth.PermRulesManage), s.updateRule},
		{"DELETE", "/api/v1/rules/{id}", "Rules", "Delete an automated rule (its log entries are kept)", false, P(auth.PermRulesManage), s.deleteRule},
	}
}

// ruleTestLimiter bounds rule tests (a replay scans history) per account.
var ruleTestLimiter = newRateLimiter(20, time.Minute)

// rulesErr maps rules errors to API errors.
func rulesErr(err error) error {
	var ve *rules.ValidationError
	switch {
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, rules.ErrNotFound):
		return notFound("Rule not found.")
	case errors.Is(err, rules.ErrAuthority):
		return forbidden(err.Error())
	}
	return err
}

func (s *Server) rulesEngine() (*rules.Engine, error) {
	if s.Rules == nil {
		return nil, &apiError{Status: 503, Code: "unavailable", Message: "The rules engine is not running."}
	}
	return s.Rules, nil
}

// automatedRuleVisible: server-scoped accounts only see rules limited to their
// servers.
func automatedRuleVisible(p *auth.Principal, r *rules.Rule) bool {
	if p.ServerScope == nil {
		return true
	}
	if r.Filters.ServerIDs == nil {
		return false
	}
	for _, id := range r.Filters.ServerIDs {
		if !p.CanServer(id) {
			return false
		}
	}
	return true
}

// requireGlobalRules refuses server-scoped accounts: a rule can observe and
// notify about every server, so a scoped account could otherwise route other
// servers' activity to a destination it controls.
func requireGlobalRules(p *auth.Principal) error {
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change automated rules.")
	}
	return nil
}

type serverActionSupport struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	Message       bool   `json:"message"`
	MessageReason string `json:"message_reason,omitempty"`
	Stop          bool   `json:"stop"`
	StopReason    string `json:"stop_reason,omitempty"`
}

func (s *Server) rulesCatalog(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	p := principal(r)
	list, err := s.Servers.List(r.Context())
	if err != nil {
		return err
	}
	support := []serverActionSupport{}
	for _, sv := range list {
		if !p.CanServer(sv.ID) || !sv.Enabled {
			continue
		}
		st := &rules.ServerState{ID: sv.ID, Name: sv.Name, Provider: string(sv.Provider), Caps: sv.Capabilities}
		row := serverActionSupport{ID: sv.ID, Name: sv.Name, Provider: string(sv.Provider)}
		row.Message, row.MessageReason = rules.ServerSupport(st, rules.ActMessage)
		row.Stop, row.StopReason = rules.ServerSupport(st, rules.ActStop)
		support = append(support, row)
	}
	out := map[string]any{
		"conditions":      rules.Conditions(),
		"servers":         support,
		"settings":        eng.Settings(),
		"max_replay_days": rules.MaxReplayDays,
		"templates":       rules.Templates(),
	}
	if infraTargetsAllowed(p) {
		agents, checks, err := s.infraTargetsFor(r)
		if err != nil {
			return err
		}
		out["agents"], out["checks"] = agents, checks
	}
	return ok(w, out)
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	list, err := eng.Store.List(r.Context())
	if err != nil {
		return err
	}
	p := principal(r)
	out := []*rules.Rule{}
	for _, rule := range list {
		if automatedRuleVisible(p, rule) {
			out = append(out, rule)
		}
	}
	return ok(w, map[string]any{"rules": out})
}

func (s *Server) getRule(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	rule, err := eng.Store.Get(r.Context(), id)
	if err != nil {
		return rulesErr(err)
	}
	if !automatedRuleVisible(principal(r), rule) {
		return notFound("Rule not found.")
	}
	return ok(w, rule)
}

// prepareRule validates input and checks the caller may save it. Enforcing
// rules act on the authority of the account that saves them.
func (s *Server) prepareRule(r *http.Request, in rules.RuleInput) (*rules.Rule, error) {
	p := principal(r)
	if err := requireGlobalRules(p); err != nil {
		return nil, err
	}
	rule, err := rules.Normalize(in)
	if err != nil {
		return nil, rulesErr(err)
	}
	if err := rules.CheckAuthority(p, rule); err != nil {
		return nil, rulesErr(err)
	}
	for _, a := range rule.Actions {
		for _, id := range a.ChannelIDs {
			if _, err := s.Notify.Store.GetChannel(r.Context(), id); err != nil {
				if errors.Is(err, notify.ErrChannelNotFound) {
					return nil, badRequest(fmt.Sprintf("notification channel %d does not exist", id))
				}
				return nil, err
			}
		}
	}
	for _, id := range rule.Filters.ServerIDs {
		if _, err := s.Servers.Get(r.Context(), id); err != nil {
			return nil, badRequest(fmt.Sprintf("server %d does not exist", id))
		}
	}
	for _, id := range rule.Filters.AgentIDs {
		if s.Infra == nil {
			return nil, badRequest("infrastructure monitoring is not running")
		}
		if _, err := s.Infra.GetAgent(r.Context(), id); err != nil {
			return nil, badRequest(fmt.Sprintf("agent %d does not exist", id))
		}
	}
	for _, id := range rule.Filters.CheckIDs {
		if s.Infra == nil {
			return nil, badRequest("infrastructure monitoring is not running")
		}
		if _, err := s.Infra.GetCheck(r.Context(), id); err != nil {
			return nil, badRequest(fmt.Sprintf("probe check %d does not exist", id))
		}
	}
	if rule.Enforce {
		acct := p.AccountID
		rule.EnforceAccountID = &acct
	}
	return rule, nil
}

func auditRule(rule *rules.Rule) map[string]any {
	kinds := make([]string, 0, len(rule.Actions))
	for _, a := range rule.Actions {
		kinds = append(kinds, string(a.Kind))
	}
	return map[string]any{"rule_id": rule.ID, "condition": rule.Condition, "enabled": rule.Enabled, "dry_run": rule.DryRun,
		"enforce": rule.Enforce, "actions": kinds, "params": rule.Params, "server_ids": rule.Filters.ServerIDs}
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	var in rules.RuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := s.prepareRule(r, in)
	if err != nil {
		return err
	}
	id, err := eng.Store.Create(r.Context(), rule)
	if err != nil {
		return err
	}
	rule.ID = id
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "rule.created", rule.Name, auditRule(rule))
	if err := eng.Reload(r.Context()); err != nil {
		return err
	}
	saved, err := eng.Store.Get(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) updateRule(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := eng.Store.Get(r.Context(), id); err != nil {
		return rulesErr(err)
	}
	var in rules.RuleInput
	if err := decode(r, &in); err != nil {
		return err
	}
	rule, err := s.prepareRule(r, in)
	if err != nil {
		return err
	}
	if err := eng.Store.Update(r.Context(), id, rule); err != nil {
		return rulesErr(err)
	}
	rule.ID = id
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "rule.updated", rule.Name, auditRule(rule))
	if err := eng.Reload(r.Context()); err != nil {
		return err
	}
	saved, err := eng.Store.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, saved)
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	p := principal(r)
	if err := requireGlobalRules(p); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	rule, err := eng.Store.Get(r.Context(), id)
	if err != nil {
		return rulesErr(err)
	}
	if err := eng.Store.Delete(r.Context(), id); err != nil {
		return rulesErr(err)
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "rule.deleted", rule.Name, map[string]any{"rule_id": id})
	if err := eng.Reload(r.Context()); err != nil {
		return err
	}
	return ok(w, map[string]bool{"ok": true})
}

func (s *Server) testRule(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	p := principal(r)
	if err := requireGlobalRules(p); err != nil {
		return err
	}
	if allowed, retry := ruleTestLimiter.allow(fmt.Sprintf("acct:%d", p.AccountID)); !allowed {
		tooMany(w, retry)
		return nil
	}
	var body struct {
		Rule rules.RuleInput `json:"rule"`
		Mode string          `json:"mode"`
		Days int             `json:"days"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	rule, err := rules.Normalize(body.Rule)
	if err != nil {
		return rulesErr(err)
	}
	var res *rules.TestResult
	switch body.Mode {
	case rules.ModeNow, "":
		res, err = eng.TestNow(r.Context(), rule, p)
	case rules.ModeReplay:
		if body.Days == 0 {
			body.Days = 7
		}
		res, err = eng.Replay(r.Context(), rule, body.Days, p)
	default:
		return badRequest("mode must be now or replay")
	}
	if err != nil {
		return rulesErr(err)
	}
	return ok(w, res)
}

func (s *Server) listRuleLog(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	f := rules.LogFilter{RuleID: queryInt(r, "rule_id"), Status: r.URL.Query().Get("status"), Before: queryInt(r, "before"),
		Limit: int(queryInt(r, "limit")), Scope: principal(r).ServerScope}
	switch f.Status {
	case "", rules.StatusTriggered, rules.StatusDryRun, rules.StatusCooldown:
	default:
		return badRequest("status must be triggered, dry_run or cooldown")
	}
	list, err := eng.Store.ListLog(r.Context(), f)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"entries": list})
}

func (s *Server) getRuleSettings(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	// Readable by rule viewers and by whoever may change the switches.
	if p := principal(r); !p.Can(auth.PermRulesView) && !p.Can(auth.PermSettingsManage) {
		return forbidden("You do not have permission to do this.")
	}
	return ok(w, eng.Settings())
}

func (s *Server) updateRuleSettings(w http.ResponseWriter, r *http.Request) error {
	eng, err := s.rulesEngine()
	if err != nil {
		return err
	}
	p := principal(r)
	if p.ServerScope != nil {
		return forbidden("Accounts restricted to specific servers cannot change global settings.")
	}
	var body struct {
		AllowMessages *bool `json:"allow_messages"`
		AllowStops    *bool `json:"allow_stops"`
		Confirm       bool  `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	prev, err := eng.Store.Settings(r.Context())
	if err != nil {
		return err
	}
	next := prev
	if body.AllowMessages != nil {
		next.AllowMessages = *body.AllowMessages
	}
	if body.AllowStops != nil {
		next.AllowStops = *body.AllowStops
	}
	turningOn := (next.AllowMessages && !prev.AllowMessages) || (next.AllowStops && !prev.AllowStops)
	if turningOn && !body.Confirm {
		return badRequest("Allowing automated actions against viewers must be confirmed (confirm: true).")
	}
	next.UpdatedAt, next.UpdatedBy = database.NowMS(), p.Username
	if err := eng.Store.SaveSettings(r.Context(), next); err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, p, s.clientIP(r), "rules.enforcement.updated", "",
		map[string]any{"allow_messages": next.AllowMessages, "allow_stops": next.AllowStops,
			"previous_allow_messages": prev.AllowMessages, "previous_allow_stops": prev.AllowStops})
	if err := eng.Reload(r.Context()); err != nil {
		return err
	}
	return ok(w, eng.Settings())
}
