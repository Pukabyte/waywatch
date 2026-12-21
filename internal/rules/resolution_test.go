package rules

import (
	"strings"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

func res4k(r *Rule, list ...Session) []Match {
	return evalStreamResolution(r, &World{Now: t0, Servers: map[int64]*ServerState{1: {ID: 1, Name: "Home"}}, Sessions: list})
}

func resSess(user, method string, srcH, outH int) Session {
	return Session{ServerID: 1, SessionID: user + method, UserName: user, Client: "Web", Title: "Film", Method: method, State: "playing",
		SourceHeight: srcH, StreamHeight: outH}
}

func TestStreamResolutionCondition(t *testing.T) {
	mk := func(p Params, ex Exceptions) *Rule {
		r, err := Normalize(RuleInput{Name: "x", Condition: CondStreamResolution, Params: p, Exceptions: ex, Actions: notifyAction})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	list := []Session{
		resSess("alice", "transcode", 2160, 1080),
		resSess("bob", "direct_play", 2160, 0),
		resSess("carol", "transcode", 1080, 720),
		resSess("admin", "transcode", 2160, 1080),
	}
	if got := res4k(mk(Params{}, Exceptions{}), list...); len(got) != 3 {
		t.Fatalf("source, any method: %d matches", len(got))
	}
	tc := mk(Params{"method": "transcode"}, Exceptions{})
	if got := res4k(tc, list...); len(got) != 2 || got[0].Value != 2160 {
		t.Fatalf("transcodes only: %+v", got)
	}
	if got := res4k(mk(Params{"method": "transcode"}, Exceptions{Users: []string{"ADMIN"}}), list...); len(got) != 1 || !strings.HasPrefix(got[0].Subject, "alice") {
		t.Fatalf("admin excluded: %+v", got)
	}
	if got := res4k(mk(Params{"method": "direct"}, Exceptions{}), list...); len(got) != 1 || !strings.HasPrefix(got[0].Subject, "bob") {
		t.Fatalf("direct only: %+v", got)
	}
	// Delivered: the downscaled transcodes do not count, direct play does.
	if got := res4k(mk(Params{"measure": "delivered"}, Exceptions{}), list...); len(got) != 1 || !strings.HasPrefix(got[0].Subject, "bob") {
		t.Fatalf("delivered: %+v", got)
	}
	// A transcode with no reported output size is unknown, not 4K.
	if got := res4k(mk(Params{"measure": "delivered"}, Exceptions{}), resSess("dan", "transcode", 2160, 0)); len(got) != 0 {
		t.Fatalf("unknown output matched: %+v", got)
	}
	// Paused sessions can be left out.
	p := resSess("eve", "transcode", 2160, 0)
	p.State = "paused"
	if got := res4k(mk(Params{"include_paused": false}, Exceptions{}), p); len(got) != 0 {
		t.Fatalf("paused counted: %+v", got)
	}
}

func TestFromLiveCarriesResolution(t *testing.T) {
	ls := live("a", "alice", 0)
	ls.Source.Width, ls.Source.Height = 3840, 2160
	ls.Output = &providers.StreamInfo{Width: 1920, Height: 1080}
	s := FromLive(ls)
	if s.SourceHeight != 2160 || s.StreamHeight != 1080 || s.SourceWidth != 3840 || s.StreamWidth != 1920 {
		t.Fatalf("%+v", s)
	}
}

func (h *harness) playRes(user, method string, srcH, startMin, endMin int) {
	h.t.Helper()
	start, end := t0.Add(time.Duration(startMin)*time.Minute).UnixMilli(), t0.Add(time.Duration(endMin)*time.Minute).UnixMilli()
	if _, err := h.db.W.ExecContext(h.ctx, `INSERT INTO plays(server_id,remote_session_id,user_name,client,title,item_type,play_method,source_height,started_at,stopped_at,last_seen_at,state)
		VALUES(1,'',?,'Web','Film','movie',?,?,?,?,?,'ended')`, user, method, srcH, start, end, end); err != nil {
		h.t.Fatal(err)
	}
}

func TestStreamResolutionReplayAndNow(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(3 * time.Hour)
	h.playRes("alice", "transcode", 2160, 0, 30)
	h.playRes("alice", "direct_play", 2160, 60, 90)
	h.playRes("bob", "transcode", 1080, 0, 30)
	h.playRes("admin", "transcode", 2160, 0, 30)
	r, err := Normalize(RuleInput{Name: "x", Condition: CondStreamResolution, Params: Params{"method": "transcode"},
		Exceptions: Exceptions{Users: []string{"admin"}}, CooldownSeconds: ptr(0), Actions: notifyAction})
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.e.Replay(h.ctx, r, 1, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 1 || !res.Matches[0].At.Equal(t0) {
		t.Fatalf("fired = %d matches = %+v", res.Fired, res.Matches)
	}
	l := live("a", "alice", 170)
	l.Source.Height = 2160
	l.Method = providers.MethodTranscode
	h.live.snaps = []*sessions.ServerSnapshot{{ServerID: 1, ServerName: "Home", Status: "online", Sessions: []sessions.LiveSession{l}}}
	now, err := h.e.TestNow(h.ctx, r, h.admin)
	if err != nil || now.Fired != 1 {
		t.Fatalf("now: %v %+v", err, now)
	}
}

func (h *harness) device(server int64, remote, name string, firstSeen time.Time) {
	h.t.Helper()
	if _, err := h.db.W.ExecContext(h.ctx, `INSERT INTO devices(server_id,remote_id,name,client,first_seen_at,last_seen_at) VALUES(?,?,?,'Web',?,?)`,
		server, remote, name, firstSeen.UnixMilli(), firstSeen.UnixMilli()); err != nil {
		h.t.Fatal(err)
	}
}

func TestNewDeviceCondition(t *testing.T) {
	h := newHarness(t)
	h.now = t0.Add(3 * time.Hour)
	h.device(1, "d-new", "Phone", h.now.Add(-10*time.Minute))
	h.device(1, "d-old", "TV", h.now.Add(-5*time.Hour))
	r, err := Normalize(RuleInput{Name: "x", Condition: CondNewDevice, Params: Params{"window_minutes": 60}, CooldownSeconds: ptr(0), Actions: notifyAction})
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := live("a", "alice", 170), live("b", "alice", 171), live("c", "bob", 172)
	a.DeviceID, b.DeviceID, c.DeviceID = "d-new", "d-old", ""
	h.live.snaps = []*sessions.ServerSnapshot{{ServerID: 1, ServerName: "Home", Status: "online", Sessions: []sessions.LiveSession{a, b, c}}}
	res, err := h.e.TestNow(h.ctx, r, h.admin)
	if err != nil {
		t.Fatal(err)
	}
	if res.Fired != 1 || !strings.Contains(res.Matches[0].Summary, "Dev a") {
		t.Fatalf("now: %+v", res.Matches)
	}
	// Replay reads the device's first-seen time from the inventory.
	var devID int64
	_ = h.db.R.QueryRowContext(h.ctx, `SELECT id FROM devices WHERE remote_id='d-new'`).Scan(&devID)
	start := h.now.Add(-10 * time.Minute)
	if _, err := h.db.W.ExecContext(h.ctx, `INSERT INTO plays(server_id,remote_session_id,user_name,device_id,device_name,client,title,item_type,play_method,started_at,stopped_at,last_seen_at,state)
		VALUES(1,'','alice',?,'Phone','Web','Film','movie','direct_play',?,?,?,'ended')`, devID, start.UnixMilli(), start.Add(20*time.Minute).UnixMilli(), start.Add(20*time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(time.Hour)
	rep, err := h.e.Replay(h.ctx, r, 1, h.admin)
	if err != nil || rep.Fired != 1 {
		t.Fatalf("replay: %v %+v", err, rep)
	}
}
