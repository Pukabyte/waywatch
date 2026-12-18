package rules

import (
	"fmt"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// gate is everything an action decision depends on besides the rule.
type gate struct {
	settings Settings
	// authority is the account enforcement acts for: the account that
	// enabled it (live) or the caller (tests). Nil when it is gone.
	authority    *auth.Principal
	authorityErr string
	servers      map[int64]*ServerState
}

// capabilityFor maps enforcement actions to provider capabilities.
func capabilityFor(k ActionKind) providers.Capability {
	if k == ActStop {
		return providers.CapStopPlayback
	}
	return providers.CapSendMessage
}

func actionVerb(k ActionKind) string {
	switch k {
	case ActMessage:
		return "sending messages to viewers"
	case ActStop:
		return "stopping streams"
	}
	return string(k)
}

// ServerSupport reports whether Waywatch can run action k on a server and,
// if not, why. Unsupported provider actions are never presented as working.
func ServerSupport(s *ServerState, k ActionKind) (bool, string) {
	if !k.IsEnforcement() {
		return true, ""
	}
	if s == nil {
		return false, "the server is not configured or is disabled"
	}
	if s.Caps.Has(capabilityFor(k)) {
		return true, ""
	}
	reason := fmt.Sprintf("%s does not support %s", providerName(s.Provider), actionVerb(k))
	if st, ok := s.Caps[capabilityFor(k)]; ok && st.Note != "" {
		reason += ": " + st.Note
	} else if !ok || st.Support == providers.SupportUnknown {
		reason = fmt.Sprintf("support for %s on %s has not been detected yet", actionVerb(k), s.Name)
	}
	return false, reason
}

func providerName(p string) string {
	switch p {
	case "emby":
		return "Emby"
	case "jellyfin":
		return "Jellyfin"
	case "silo":
		return "Silo"
	case "plex":
		return "Plex"
	}
	if p == "" {
		return "This server"
	}
	return p
}

// enforcementBlock returns why an enforcement action may not run against
// target, or "" when every check passes. The order of the checks is the
// order shown to administrators.
func enforcementBlock(r *Rule, def *ConditionDef, k ActionKind, g gate, target Session) string {
	switch {
	case def.Observation:
		return "observations for review never act on viewers"
	case !r.Enforce:
		return "enforcement is not enabled for this rule"
	case !g.settings.allows(k):
		return fmt.Sprintf("%s is turned off globally (Settings > Rule enforcement)", strings.ToUpper(actionVerb(k)[:1])+actionVerb(k)[1:])
	case g.authority == nil:
		if g.authorityErr != "" {
			return g.authorityErr
		}
		return "no account authorizes enforcement for this rule; save it again with an account that holds the stream permissions"
	case !g.authority.Can(requiredPermission(k)):
		return fmt.Sprintf("%s, who enabled enforcement, no longer holds the %s permission", g.authority.Username, requiredPermission(k))
	case !g.authority.CanServer(target.ServerID):
		return fmt.Sprintf("%s, who enabled enforcement, has no access to %s", g.authority.Username, target.ServerName)
	}
	if ok, why := ServerSupport(g.servers[target.ServerID], k); !ok {
		return why
	}
	return ""
}

// planned is one action result plus what is needed to run it.
type planned struct {
	ActionResult
	action Action
}

// plan decides every action of r for match m. With dryRun nothing is
// marked to run: results are "would" (every check passes) or "skipped"
// (with the reason it would be skipped).
func plan(r *Rule, def *ConditionDef, m Match, g gate, dryRun bool) []planned {
	var out []planned
	for _, a := range r.Actions {
		switch a.Kind {
		case ActNotify:
			res := ActionResult{Kind: ActNotify, Target: fmt.Sprintf("%d %s", len(a.ChannelIDs), plural(len(a.ChannelIDs), "channel", "channels"))}
			if dryRun {
				res.Status, res.Reason = ResWould, "dry run: nothing is sent"
			} else {
				res.Status = ResQueued
			}
			out = append(out, planned{ActionResult: res, action: a})
		case ActMessage, ActStop:
			if len(m.Targets) == 0 {
				out = append(out, planned{ActionResult: ActionResult{Kind: a.Kind, Status: ResSkipped, Reason: "no live session to act on"}, action: a})
				continue
			}
			for _, t := range m.Targets {
				res := ActionResult{Kind: a.Kind, Target: t.label() + " on " + t.ServerName, ServerID: t.ServerID, SessionID: t.SessionID}
				switch why := enforcementBlock(r, def, a.Kind, g, t); {
				case why != "":
					res.Status, res.Reason = ResSkipped, why
				case dryRun:
					res.Status, res.Reason = ResWould, "dry run: the viewer is not affected"
				default:
					res.Status = ResQueued
				}
				out = append(out, planned{ActionResult: res, action: a})
			}
		}
	}
	return out
}

func results(p []planned) []ActionResult {
	out := make([]ActionResult, len(p))
	for i := range p {
		out[i] = p[i].ActionResult
	}
	return out
}

// describe renders action results for notifications.
func describe(list []ActionResult, skip ActionKind) []string {
	var out []string
	for _, r := range list {
		if r.Kind == skip {
			continue
		}
		name := map[ActionKind]string{ActMessage: "Message to viewer", ActStop: "Stop stream", ActNotify: "Notify"}[r.Kind]
		line := fmt.Sprintf("%s (%s): %s", name, r.Target, r.Status)
		if r.Target == "" {
			line = fmt.Sprintf("%s: %s", name, r.Status)
		}
		if r.Reason != "" {
			line += " - " + r.Reason
		}
		out = append(out, line)
	}
	return out
}

// fill replaces the message placeholders.
func fill(text string, r *Rule, m Match, t Session) string {
	return strings.NewReplacer("{user}", t.UserName, "{count}", fmtNum(m.Value), "{limit}", fmtNum(m.Threshold), "{rule}", r.Name).Replace(text)
}
