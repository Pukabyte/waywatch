package analytics

import (
	"context"
	"testing"
	"time"
)

func TestAvailability(t *testing.T) {
	s, db := setup(t)
	db.W.Exec(`INSERT INTO servers(id,name,provider,url,credential_enc,created_at,updated_at) VALUES(2,'B','emby','http://b',x'00',0,0)`)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	add := func(server int, at time.Time, ok bool, lat any) {
		if _, err := db.W.Exec(`INSERT INTO server_checks(server_id,ts,ok,latency_ms) VALUES(?,?,?,?)`, server, at.UnixMilli(), ok, lat); err != nil {
			t.Fatal(err)
		}
	}
	add(1, base.Add(time.Hour), true, 20)
	add(1, base.Add(2*time.Hour), true, 40)
	add(1, base.Add(3*time.Hour), false, nil)
	add(1, base.Add(-time.Hour), false, nil) // before the range
	f := Filter{From: base, To: base.Add(24 * time.Hour), Loc: time.UTC}
	list, err := s.Availability(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	a := list[0]
	if a.ServerName != "A" || a.Checks != 3 || a.Failed != 1 || a.UptimePct == nil || int(*a.UptimePct) != 66 || *a.AvgLatencyMS != 30 || *a.MaxLatencyMS != 40 {
		t.Fatalf("A = %+v", a)
	}
	if b := list[1]; b.Checks != 0 || b.UptimePct != nil || b.AvgLatencyMS != nil {
		t.Fatalf("B = %+v", b)
	}
	f.ServerScope = []int64{2}
	if list, _ := s.Availability(context.Background(), f); len(list) != 1 || list[0].ServerID != 2 {
		t.Fatalf("scoped = %+v", list)
	}
	f.ServerScope = []int64{}
	if list, _ := s.Availability(context.Background(), f); len(list) != 0 {
		t.Fatalf("empty scope = %+v", list)
	}
}
