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
		{"unrelated permission gets nothing", neither, note, false},
		{"pending two-factor gets nothing", pending, play, false},
	}
	for _, c := range cases {
		if got := streamTopicAllowed(c.p, c.e); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	// Topics outside the allowlist (incidents, agents, probes, integration
	// status, availability) never reach the stream, even for an
	// administrator: they carry data guarded by other permissions.
	for _, topic := range []string{events.TopicIncident, events.TopicAgentStatus, events.TopicAgentMetrics, events.TopicProbeResult, events.TopicProbeStatus,
		events.TopicAvailability, "integration.status", "some.future.topic"} {
		for _, sid := range []int64{0, 1} {
			if streamTopicAllowed(admin, events.Event{Topic: topic, ServerID: sid}) {
				t.Errorf("topic %q (server %d) must not be forwarded", topic, sid)
			}
		}
	}
	for topic := range activityTopics {
		if !streamTopicAllowed(activity, events.Event{Topic: topic, ServerID: 1}) {
			t.Errorf("activity.view should receive %q", topic)
		}
		if streamTopicAllowed(notifier, events.Event{Topic: topic, ServerID: 1}) {
			t.Errorf("notifications.view alone should not receive %q", topic)
		}
	}
	for p, want := range map[*auth.Principal]bool{activity: true, notifier: true, both: true, neither: false, pending: false} {
		if got := canStream(p); got != want {
			t.Errorf("canStream(%v) = %v, want %v", p.Permissions, got, want)
		}
	}
}
