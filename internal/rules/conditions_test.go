package rules

import (
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

var t0 = time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)

func sess(server int64, id, user, client, device, method, state string, startMin int) Session {
	return Session{ServerID: server, ServerName: "srv", SessionID: id, UserID: "id-" + user, UserName: user, Client: client,
		DeviceName: device, DeviceID: "dev-" + device, Title: "Title " + id, ItemType: "movie", Method: method, State: state,
		StartedAt: t0.Add(time.Duration(startMin) * time.Minute), BitrateBPS: 10_000_000}
}

func mustRule(t *testing.T, in RuleInput) *Rule {
	t.Helper()
	if in.Name == "" {
		in.Name = "r"
	}
	if in.Actions == nil {
		in.Actions = []Action{{Kind: ActNotify, ChannelIDs: []int64{1}}}
	}
	r, err := Normalize(in)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	r.ID = 1
	return r
}

func world(sessions ...Session) *World {
	return &World{Now: t0.Add(time.Hour), Sessions: sessions, Servers: map[int64]*ServerState{
		1: {ID: 1, Name: "Home", Provider: "jellyfin", Status: "online"},
		2: {ID: 2, Name: "Cabin", Provider: "emby", Status: "online"},
	}}
}

func subjects(ms []Match) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.SubjectKey)
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestConcurrentStreams(t *testing.T) {
	three := []Session{
		sess(1, "a", "alice", "Web", "Laptop", "direct_play", "playing", 0),
		sess(1, "b", "alice", "Android", "Phone", "transcode", "playing", 5),
		sess(1, "c", "alice", "Roku", "TV", "direct_play", "paused", 10),
		sess(1, "d", "bob", "Web", "Desk", "direct_play", "playing", 1),
	}
	cases := []struct {
		name    string
		params  Params
		filters Filters
		exc     Exceptions
		in      []Session
		persons map[string]Person
		want    []string
		targets []string
	}{
		{name: "over limit", params: Params{"max_streams": 2}, in: three, want: []string{"server:1:user:id-alice"}, targets: []string{"c"}},
		{name: "at limit is fine", params: Params{"max_streams": 3}, in: three, want: []string{}},
		{name: "paused not counted", params: Params{"max_streams": 2, "include_paused": false}, in: three, want: []string{}},
		{name: "newest beyond limit are targets", params: Params{"max_streams": 1}, in: three, want: []string{"server:1:user:id-alice"}, targets: []string{"b", "c"}},
		{name: "user filter", params: Params{"max_streams": 1}, filters: Filters{Users: []string{"BOB"}}, in: three, want: []string{}},
		{name: "user exception", params: Params{"max_streams": 1}, exc: Exceptions{Users: []string{"Alice"}}, in: three, want: []string{}},
		{name: "device exception drops one session", params: Params{"max_streams": 2}, exc: Exceptions{Devices: []string{"TV"}}, in: three, want: []string{}},
		{name: "device exception by id", params: Params{"max_streams": 2}, exc: Exceptions{Devices: []string{"dev-TV"}}, in: three, want: []string{}},
		{name: "client exception", params: Params{"max_streams": 2}, exc: Exceptions{Clients: []string{"roku"}}, in: three, want: []string{}},
		{name: "client filter", params: Params{"max_streams": 1}, filters: Filters{Clients: []string{"Web", "Android"}}, in: three, want: []string{"server:1:user:id-alice"}, targets: []string{"b"}},
		{name: "item type filter", params: Params{"max_streams": 1}, filters: Filters{ItemTypes: []string{"episode"}}, in: three, want: []string{}},
		{name: "server filter", params: Params{"max_streams": 1}, filters: Filters{ServerIDs: []int64{2}}, in: three, want: []string{}},
		{name: "per server without linking", params: Params{"max_streams": 1, "across_linked": true},
			in:   []Session{sess(1, "a", "alice", "Web", "L", "direct_play", "playing", 0), sess(2, "b", "alice2", "Web", "P", "direct_play", "playing", 1)},
			want: []string{}},
		{name: "linked accounts combine across servers", params: Params{"max_streams": 1, "across_linked": true},
			in:      []Session{sess(1, "a", "alice", "Web", "L", "direct_play", "playing", 0), sess(2, "b", "alice2", "Web", "P", "direct_play", "playing", 1)},
			persons: map[string]Person{"1:id-alice": {ID: 7, Name: "Alice"}, "2:id-alice2": {ID: 7, Name: "Alice"}},
			want:    []string{"person:7"}, targets: []string{"b"}},
		{name: "linking ignored unless enabled", params: Params{"max_streams": 1},
			in:      []Session{sess(1, "a", "alice", "Web", "L", "direct_play", "playing", 0), sess(2, "b", "alice2", "Web", "P", "direct_play", "playing", 1)},
			persons: map[string]Person{"1:id-alice": {ID: 7, Name: "Alice"}, "2:id-alice2": {ID: 7, Name: "Alice"}},
			want:    []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := mustRule(t, RuleInput{Condition: CondConcurrentStreams, Params: tc.params, Filters: tc.filters, Exceptions: tc.exc})
			w := world(tc.in...)
			w.Persons = tc.persons
			ms := evalConcurrentStreams(r, w)
			if got := subjects(ms); !eq(got, tc.want) {
				t.Fatalf("subjects = %v, want %v", got, tc.want)
			}
			if tc.targets != nil {
				var got []string
				for _, s := range ms[0].Targets {
					got = append(got, s.SessionID)
				}
				if !eq(got, tc.targets) {
					t.Fatalf("targets = %v, want %v", got, tc.targets)
				}
			}
		})
	}
}

func TestIPRangeExceptions(t *testing.T) {
	a := sess(1, "a", "alice", "Web", "L", "direct_play", "playing", 0)
	a.Address = "192.168.1.20"
	b := sess(1, "b", "alice", "Web", "P", "direct_play", "playing", 1)
	b.Address = "::ffff:10.0.0.5"
	c := sess(1, "c", "alice", "Web", "Q", "direct_play", "playing", 2)
	c.Address = "203.0.113.7"
	cases := []struct {
		ranges []string
		want   int
	}{
		{nil, 1},
		{[]string{"192.168.0.0/16"}, 1}, // a excepted; b and c remain (2 > 1)
		{[]string{"192.168.0.0/16", "10.0.0.5"}, 0}, // only c remains
		{[]string{"203.0.113.0/24", "10.0.0.0/8"}, 0},
	}
	for _, tc := range cases {
		r := mustRule(t, RuleInput{Condition: CondConcurrentStreams, Params: Params{"max_streams": 1}, Exceptions: Exceptions{IPRanges: tc.ranges}})
		if got := len(evalConcurrentStreams(r, world(a, b, c))); got != tc.want {
			t.Errorf("ranges %v: %d matches, want %d", tc.ranges, got, tc.want)
		}
	}
}

func TestServerTranscodesAndBandwidth(t *testing.T) {
	in := []Session{
		sess(1, "a", "alice", "Web", "L", "transcode", "playing", 0),
		sess(1, "b", "bob", "Web", "P", "transcode", "paused", 1),
		sess(1, "c", "carol", "Web", "Q", "direct_play", "playing", 2),
		sess(2, "d", "dave", "Web", "R", "transcode", "playing", 3),
	}
	cases := []struct {
		name   string
		cond   ConditionKind
		params Params
		exc    Exceptions
		want   []string
	}{
		{"transcodes over", CondServerTranscodes, Params{"max_transcodes": 1}, Exceptions{}, []string{"server:1"}},
		{"transcodes paused excluded", CondServerTranscodes, Params{"max_transcodes": 1, "include_paused": false}, Exceptions{}, []string{}},
		{"transcodes zero limit", CondServerTranscodes, Params{"max_transcodes": 0}, Exceptions{}, []string{"server:1", "server:2"}},
		{"transcodes exception", CondServerTranscodes, Params{"max_transcodes": 1}, Exceptions{Users: []string{"bob"}}, []string{}},
		{"bandwidth over", CondServerBandwidth, Params{"max_mbps": 15.0}, Exceptions{}, []string{"server:1"}},
		{"bandwidth paused never counts", CondServerBandwidth, Params{"max_mbps": 20.0}, Exceptions{}, []string{}},
		{"bandwidth exception", CondServerBandwidth, Params{"max_mbps": 15.0}, Exceptions{Clients: []string{"web"}}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := mustRule(t, RuleInput{Condition: tc.cond, Params: tc.params, Exceptions: tc.exc})
			def, _ := Lookup(tc.cond)
			ms := def.Evaluate(r, world(in...))
			if got := subjects(ms); !eq(got, tc.want) {
				t.Fatalf("subjects = %v, want %v", got, tc.want)
			}
		})
	}
	r := mustRule(t, RuleInput{Condition: CondServerTranscodes, Params: Params{"max_transcodes": 1}})
	ms := evalServerTranscodes(r, world(in...))
	if len(ms[0].Targets) != 1 || ms[0].Targets[0].SessionID != "b" {
		t.Fatalf("transcode targets = %+v, want the newest (b)", ms[0].Targets)
	}
	bw := mustRule(t, RuleInput{Condition: CondServerBandwidth, Params: Params{"max_mbps": 15.0}})
	if m := evalServerBandwidth(bw, world(in...)); m[0].Value != 20 || len(m[0].Targets) != 0 {
		t.Fatalf("bandwidth match = %+v", m[0])
	}
}

func TestRepeatedTranscoding(t *testing.T) {
	now := t0.Add(2 * time.Hour)
	tc := func(id, user, client string, minsAgo int, reasons ...string) Session {
		s := sess(1, id, user, client, "D", "transcode", "playing", 0)
		s.StartedAt = now.Add(-time.Duration(minsAgo) * time.Minute)
		s.Reasons = reasons
		return s
	}
	history := []Session{
		tc("1", "alice", "Web", 50, "ContainerNotSupported"),
		tc("2", "alice", "Web", 30, "AudioCodecNotSupported"),
		tc("3", "alice", "Roku", 10, "ContainerNotSupported"),
		tc("4", "alice", "Web", 90, "ContainerNotSupported"), // outside a 60 min window
		tc("5", "bob", "Web", 5),
	}
	live := sess(1, "live", "alice", "Roku", "D", "transcode", "playing", 0)
	cases := []struct {
		name    string
		params  Params
		exc     Exceptions
		want    []string
		targets int
	}{
		{"three in window", Params{"min_plays": 3, "window_minutes": 60}, Exceptions{}, []string{"server:1:user:id-alice"}, 1},
		{"window excludes old play", Params{"min_plays": 4, "window_minutes": 60}, Exceptions{}, []string{}, 0},
		{"longer window includes it", Params{"min_plays": 4, "window_minutes": 120}, Exceptions{}, []string{"server:1:user:id-alice"}, 1},
		{"per client splits", Params{"min_plays": 3, "window_minutes": 60, "per": "user_client"}, Exceptions{}, []string{}, 0},
		{"per client with lower threshold", Params{"min_plays": 2, "window_minutes": 60, "per": "user_client"}, Exceptions{},
			[]string{"server:1:user:id-alice:client:web"}, 0},
		{"reason filter (live session has no matching reason)", Params{"min_plays": 2, "window_minutes": 60, "reasons": []any{"container"}}, Exceptions{}, []string{"server:1:user:id-alice"}, 0},
		{"reason filter too narrow", Params{"min_plays": 3, "window_minutes": 60, "reasons": []any{"container"}}, Exceptions{}, []string{}, 0},
		{"client exception", Params{"min_plays": 3, "window_minutes": 60}, Exceptions{Clients: []string{"roku"}}, []string{}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mustRule(t, RuleInput{Condition: CondRepeatedTranscoding, Params: c.params, Exceptions: c.exc})
			w := world(live)
			w.Now = now
			w.Transcoded = history
			ms := evalRepeatedTranscoding(r, w)
			if got := subjects(ms); !eq(got, c.want) {
				t.Fatalf("subjects = %v, want %v", got, c.want)
			}
			if len(ms) > 0 && len(ms[0].Targets) != c.targets {
				t.Fatalf("targets = %d, want %d", len(ms[0].Targets), c.targets)
			}
		})
	}
}

func TestServerOffline(t *testing.T) {
	now := t0
	cases := []struct {
		name    string
		status  string
		since   time.Duration
		minutes int
		servers []int64
		want    []string
	}{
		{"offline long enough", "offline", 20 * time.Minute, 10, nil, []string{"server:1"}},
		{"offline too short", "offline", 5 * time.Minute, 10, nil, []string{}},
		{"degraded is not offline", "degraded", time.Hour, 10, nil, []string{}},
		{"online", "online", time.Hour, 10, nil, []string{}},
		{"filtered out", "offline", time.Hour, 10, []int64{2}, []string{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mustRule(t, RuleInput{Condition: CondServerOffline, Params: Params{"offline_minutes": c.minutes}, Filters: Filters{ServerIDs: c.servers}})
			w := &World{Now: now, Servers: map[int64]*ServerState{
				1: {ID: 1, Name: "Home", Status: c.status, OfflineSince: now.Add(-c.since)},
				2: {ID: 2, Name: "Cabin", Status: "online"},
			}}
			if got := subjects(evalServerOffline(r, w)); !eq(got, c.want) {
				t.Fatalf("subjects = %v, want %v", got, c.want)
			}
		})
	}
}

func TestConcurrentAddressesIsObservationOnly(t *testing.T) {
	a := sess(1, "a", "alice", "Web", "L", "direct_play", "playing", 0)
	a.Address = "198.51.100.1"
	b := sess(1, "b", "alice", "Web", "P", "direct_play", "playing", 1)
	b.Address = "198.51.100.2"
	c := sess(1, "c", "alice", "Web", "Q", "direct_play", "playing", 2) // no address reported
	r := mustRule(t, RuleInput{Condition: CondConcurrentAddresses, Params: Params{"max_addresses": 1}})
	ms := evalConcurrentAddresses(r, world(a, b, c))
	if len(ms) != 1 || ms[0].Value != 2 || len(ms[0].Targets) != 0 {
		t.Fatalf("matches = %+v", ms)
	}
	r2 := mustRule(t, RuleInput{Condition: CondConcurrentAddresses, Params: Params{"max_addresses": 2}})
	if ms := evalConcurrentAddresses(r2, world(a, b, c)); len(ms) != 0 {
		t.Fatalf("2 addresses with limit 2 matched: %+v", ms)
	}
	for _, k := range []ActionKind{ActMessage, ActStop} {
		_, err := Normalize(RuleInput{Name: "x", Condition: CondConcurrentAddresses, Actions: []Action{{Kind: k, Text: "hi"}}})
		if err == nil || !contains(err.Error(), "observation") {
			t.Fatalf("%s on an observation condition: err = %v", k, err)
		}
	}
}

func TestFromLive(t *testing.T) {
	ls := sessions.LiveSession{Session: providers.Session{ID: "s1", UserID: "u1", UserName: "alice", Client: "Web", RemoteAddress: "198.51.100.4",
		Item:   providers.MediaItem{Type: providers.ItemEpisode, Title: "Pilot", SeriesTitle: "Show", LibraryID: "lib1"},
		Method: providers.MethodTranscode, State: providers.StatePlaying,
		Source: providers.StreamInfo{Bitrate: 40_000_000}, Output: &providers.StreamInfo{Bitrate: 4_000_000},
		Transcode: &providers.TranscodeInfo{Reasons: []string{"VideoCodecNotSupported"}}}, ServerID: 3, ServerName: "Home", PlayID: 9}
	s := FromLive(ls)
	if s.Title != "Show - Pilot" || s.BitrateBPS != 4_000_000 || s.Reasons[0] != "VideoCodecNotSupported" || s.Address != "198.51.100.4" ||
		s.LibraryID != "lib1" || s.key() != "3:p9" {
		t.Fatalf("FromLive = %+v", s)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
