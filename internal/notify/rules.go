package notify

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// TrigRuleMatched fires when an automated rule (package rules) matches and
// runs its notify action. The rules engine owns the condition, cooldown and
// dry-run logic; this package only delivers.
const TrigRuleMatched Trigger = "rule_matched"

// RuleNoticeSession is one live session involved in a rule match. It never
// carries IP addresses.
type RuleNoticeSession struct {
	User   string
	Title  string
	Client string
	Device string
	Method string
	Server string
}

// RuleNotice is what the rules engine hands to the notification engine when
// a rule's notify action runs.
type RuleNotice struct {
	RuleID        int64
	RuleName      string
	Condition     string // condition kind, for example concurrent_streams
	ConditionName string
	// ServerID is 0 when the subject spans servers (linked accounts).
	ServerID   int64
	ServerName string
	Subject    string
	SubjectKey string
	Summary    string
	Value      float64
	Threshold  float64
	Unit       string
	Sessions   []RuleNoticeSession
	// Actions describes the rule's other actions and their results.
	Actions []string
	// ChannelIDs receive the notice directly. Notification rules with the
	// rule_matched trigger receive it as well.
	ChannelIDs       []int64
	BypassQuietHours bool
	At               time.Time
	// EventID is the rules activity log row; it makes each notice unique.
	EventID int64
}

func init() {
	triggerInfos = append(triggerInfos, TriggerInfo{
		ID: TrigRuleMatched, Name: "Automated rule matched", Severity: SevWarning, Available: true,
		Description: "An automated rule (Rules page) matched and has a notify action. Rules choose their own channels; a notification rule with this trigger additionally receives each of these notifications. Rules in dry-run mode never notify.",
		Fields: []Field{
			{"RuleID", "int", "Automated rule id"},
			{"RuleName", "string", "Automated rule name"},
			{"Condition", "string", "Condition id, for example concurrent_streams"},
			{"ConditionName", "string", "Human-readable condition"},
			{"Subject", "string", "What matched: a user, a server or a linked person"},
			{"Summary", "string", "One-sentence description of the match"},
			{"Value", "float", "Measured value, for example the number of streams"},
			{"Threshold", "float", "The rule's threshold"},
			{"Unit", "string", "Unit of Value and Threshold, for example streams or Mbps"},
			{"ActionsText", "string", "The rule's other actions and their results, one per line"},
			sessionListField,
		},
		Conditions: []string{},
		DedupKey:   "rule + subject",
	})
	defaults[TrigRuleMatched] = defaultTemplate{
		"Rule “{{.RuleName}}” matched: {{.Subject}}",
		"{{.Summary}}{{range .Sessions}}\n- {{.User}}: {{.Title}} ({{.Client}}, {{.Method}}){{end}}{{if .ActionsText}}\n\n{{.ActionsText}}{{end}}",
	}
}

func ruleNoticeFields(n RuleNotice) map[string]any {
	list := make([]any, 0, len(n.Sessions))
	for _, s := range n.Sessions {
		list = append(list, map[string]any{"User": s.User, "Title": s.Title, "Client": s.Client, "Device": s.Device,
			"Method": s.Method, "State": "", "Mbps": 0.0, "Server": s.Server})
	}
	return map[string]any{
		"RuleID": n.RuleID, "RuleName": n.RuleName, "Condition": n.Condition, "ConditionName": n.ConditionName,
		"Subject": n.Subject, "Summary": n.Summary, "Value": round1(n.Value), "Threshold": round1(n.Threshold), "Unit": n.Unit,
		"ActionsText": strings.Join(n.Actions, "\n"), "Sessions": list,
	}
}

func sampleRuleNotice() map[string]any {
	return ruleNoticeFields(RuleNotice{RuleID: 0, RuleName: "Sample rule", Condition: "concurrent_streams",
		ConditionName: "Too many concurrent streams", Subject: "sample-user", Summary: "sample-user is playing 3 streams at once (limit 2).",
		Value: 3, Threshold: 2, Unit: "streams",
		Sessions: []RuleNoticeSession{
			{User: "sample-user", Title: "Sample Movie", Client: "Sample Client", Device: "Sample Device", Method: "transcode", Server: "Sample Server"},
			{User: "sample-user", Title: "Sample Series - Sample Episode", Client: "Sample Client", Device: "Sample TV", Method: "direct_play", Server: "Sample Server"},
		},
		Actions: []string{"Message to viewer: dry run"}})
}

// NotifyRule hands a rule match to the notification engine without
// blocking. It returns false when the intake queue is full (the notice is
// dropped and the caller should record that).
func (s *Service) NotifyRule(n RuleNotice) bool {
	select {
	case s.ruleIn <- n:
		return true
	default:
		return false
	}
}

// ruleNotice delivers a rule match: directly to the channels the rule chose,
// then through any notification rules with the rule_matched trigger. Runs on
// the event loop goroutine.
func (s *Service) ruleNotice(ctx context.Context, n RuleNotice) {
	defer s.flushState(ctx)
	at := n.At
	if at.IsZero() {
		at = s.now()
	}
	ev := &Event{Trigger: TrigRuleMatched, ServerID: n.ServerID, ServerName: n.ServerName, At: at.UTC(),
		Key:        fmt.Sprintf("rule:%d:%s", n.RuleID, n.SubjectKey),
		Occurrence: fmt.Sprintf("rule_matched:%d:%d:%d", n.RuleID, n.EventID, at.UnixMilli()),
		Fields:     ruleNoticeFields(n)}
	if n.ServerID > 0 {
		ev = s.withServer(ctx, ev)
	}
	if len(n.ChannelIDs) > 0 {
		// The rules engine already applied its cooldown; quiet hours and
		// channel state still apply per channel. ID 0 keeps the delivery
		// log free of a notification-rule reference.
		direct := &Rule{Name: n.RuleName, ChannelIDs: n.ChannelIDs, BypassQuietHours: n.BypassQuietHours}
		s.dispatch(ctx, direct, ev, n.ChannelIDs, false)
	}
	s.match(ctx, ev)
}
