package api

import (
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/notify"
)

func TestStreamTopicPermissions(t *testing.T) {
	activity := &auth.Principal{Permissions: []auth.Permission{auth.PermActivityView}}
	notifier := &auth.Principal{Permissions: []auth.Permission{auth.PermNotificationsView}}
	both := &auth.Principal{Permissions: []auth.Permission{auth.PermActivityView, auth.PermNotificationsView}}
	scoped := &auth.Principal{Permissions: []auth.Permission{auth.PermAll}, ServerScope: []int64{1}}
	neither := &auth.Principal{Permissions: []auth.Permission{auth.PermStatsView}}
	pending := &auth.Principal{Permissions: []auth.Permission{auth.PermAll}, MFAPending: true}

	play := events.Event{Topic: events.TopicPlayStarted, ServerID: 1}
	note := events.Event{Topic: events.TopicNotification, ServerID: 1}
	otherServer := events.Event{Topic: events.TopicPlayStarted, ServerID: 2}
	global := events.Event{Topic: events.TopicNotification, Data: &notify.InApp{Test: true}}
	unlinked := events.Event{Topic: events.TopicNotification, Data: &notify.InApp{Trigger: "high_cpu"}}
	admin := &auth.Principal{Permissions: []auth.Permission{auth.PermAll}}
	probe := events.Event{Topic: events.TopicProbeStatus}
	metrics := events.Event{Topic: events.TopicAgentMetrics}

	cases := []struct {
		name string
		p    *auth.Principal
		e    events.Event
		want bool
	}{
		{"activity sees play events", activity, play, true},
		{"activity alone gets no notifications", activity, note, false},
		{"notifications alone gets no play events", notifier, play, false},
		{"notifications alone gets notifications", notifier, note, true},
		{"both get both", both, play, true},
		{"both get notifications", both, note, true},
		{"server scope hides other servers", scoped, otherServer, false},
		{"server scope keeps own server", scoped, play, true},
		{"server-less test messages pass scope", scoped, global, true},
		{"unlinked infrastructure alerts skip scoped accounts", scoped, unlinked, false},
		{"unlinked infrastructure alerts reach unscoped accounts", notifier, unlinked, true},
		{"infrastructure topics need infrastructure.manage", both, probe, false},
		{"infrastructure topics reach unscoped admins", admin, probe, true},
		{"infrastructure topics skip scoped accounts", scoped, probe, false},
		{"agent metrics are never streamed", admin, metrics, false},
		{"unrelated permission gets nothing", neither, note, false},
		{"pending two-factor gets nothing", pending, play, false},
	}
	for _, c := range cases {
		if got := streamTopicAllowed(c.p, c.e); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	for p, want := range map[*auth.Principal]bool{activity: true, notifier: true, both: true, neither: false, pending: false} {
		if got := canStream(p); got != want {
			t.Errorf("canStream(%v) = %v, want %v", p.Permissions, got, want)
		}
	}
}
