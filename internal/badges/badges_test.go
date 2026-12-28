package badges

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

const png = "\x89PNG\r\n\x1a\n"

func names(p *Pack, idx []int) string {
	var out []string
	for _, i := range idx {
		out = append(out, p.Badges[i].Name)
	}
	return strings.Join(out, ",")
}

func TestPack(t *testing.T) {
	var imageHits atomic.Int32
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	mux.HandleFunc("/pack.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("\xef\xbb\xbf" + strings.ReplaceAll(`{
			"groups":[{"id":"res"},{"id":"audio"}],
			"filters":[
			{"groupId":"audio","name":"Atmos","pattern":"(?iu)^(?=.*\\batmos\\b)(?!.*\\bdv\\b)","imageURL":"HOST/atmos","tagStyle":"bordered","borderColor":"#80FF0000","tagColor":"#FF00FF00"},
			{"groupId":"res","name":"4K","pattern":"(?i)\\b2160p\\b","imageURL":"HOST/4k","tagStyle":"filled","tagColor":"#FF1E88E5","textColor":"#FFFFFF"},
			{"groupId":"res","name":"Off","pattern":"2160p","isEnabled":false},
			{"groupId":"res","name":"Broken","pattern":"(oops"},
			{"groupId":"res","name":"Page","pattern":"H264","imageURL":"HOST/page"},
			{"groupId":"res","name":"Vector","pattern":"never","imageURL":"HOST/svg"},
			{"groupId":"res","name":"Plain","pattern":"never","imageURL":"javascript:alert(1)"},
			{"groupId":"res","name":"Slow","pattern":"(a+)+$"}
		]}`, "HOST", srv.URL)))
	})
	mux.HandleFunc("/4k", func(w http.ResponseWriter, _ *http.Request) { imageHits.Add(1); _, _ = w.Write([]byte(png)) })
	mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><script>x</script></html>"))
	})
	mux.HandleFunc("/svg", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`<?xml version="1.0"?><svg/>`)) })

	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, srv.Client())
	if p, _, err := s.Match(ctx, "2160p"); p != nil || err != nil {
		t.Fatalf("no pack: %v %v", p, err)
	}
	p, err := s.Set(ctx, srv.URL+"/pack.json")
	if err != nil {
		t.Fatal(err)
	}
	if p.Skipped != 1 || len(p.Badges) != 6 || p.Badges[0].Name != "4K" || p.Badges[5].Name != "Atmos" {
		t.Fatalf("pack: %+v", p)
	}
	if b := p.Badges[0]; b.Fill != "#1e88e5ff" || b.Color != "#ffffff" || b.Border != "" {
		t.Errorf("filled: %+v", b)
	}
	if b := p.Badges[5]; b.Fill != "" || b.Border != "#ff000080" {
		t.Errorf("bordered: %+v", b)
	}
	if p.Badges[3].Image != "" {
		t.Errorf("image address kept: %s", p.Badges[3].Image)
	}

	for text, want := range map[string]string{
		(Facts{Resolution: "4K", HDR: "DOVI", Release: "Atmos"}).Text():            "4K",
		(Facts{Resolution: "4K", Audio: "eac3", Release: "WEB-DL.Atmos.x"}).Text(): "4K,Atmos",
		(Facts{Video: "h264"}).Text():                                              "Page",
		"":                                                                         "",
	} {
		if _, got, err := s.Match(ctx, text); err != nil || names(p, got) != want {
			t.Errorf("%q: %q %v, want %q", text, names(p, got), err, want)
		}
	}
	start := time.Now()
	if _, _, err := s.Match(ctx, strings.Repeat("a", 200)+"!"); err != nil || time.Since(start) > 5*time.Second {
		t.Errorf("slow pattern took %s (%v)", time.Since(start), err)
	}

	for range 2 {
		if img, err := s.Image(ctx, p.Rev(), 0); err != nil || img.Type != "image/png" {
			t.Fatalf("image: %v %v", img, err)
		}
	}
	if imageHits.Load() != 1 {
		t.Errorf("image downloaded %d times", imageHits.Load())
	}
	if img, err := s.Image(ctx, p.Rev(), 2); err != nil || img.Type != "image/svg+xml" {
		t.Errorf("svg: %v %v", img, err)
	}
	for _, c := range []struct {
		rev string
		n   int
	}{{p.Rev(), 1}, {p.Rev(), 3}, {p.Rev(), 99}, {p.Rev(), -1}, {"old", 0}} {
		if _, err := s.Image(ctx, c.rev, c.n); !errors.Is(err, ErrNoImage) {
			t.Errorf("image %v: %v", c, err)
		}
	}

	// A restart keeps the pack without asking its host again.
	again := New(db, &http.Client{Transport: http.NewFileTransport(http.Dir(t.TempDir()))})
	if q, got, err := again.Match(ctx, "2160p"); err != nil || q.Rev() != p.Rev() || names(q, got) != "4K" {
		t.Errorf("after restart: %v", err)
	}

	// A bad address keeps the current pack.
	for _, bad := range []string{"http://example.com/x.json", "ftp://x", "https://u:p@example.com/x", srv.URL + "/missing", srv.URL + "/page"} {
		var pe *Error
		if _, err := s.Set(ctx, bad); !errors.As(err, &pe) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if q, err := s.Current(ctx); err != nil || q == nil || q.Rev() != p.Rev() {
		t.Errorf("pack lost: %v", err)
	}
	if _, err := s.Set(ctx, " "); err != nil {
		t.Fatal(err)
	}
	if q, err := New(db, nil).Current(ctx); q != nil || err != nil {
		t.Errorf("not removed: %v %v", q, err)
	}
}

func TestOnlyPublicAddresses(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	_, err := New(nil, nil).Set(context.Background(), srv.URL+"/pack.json")
	if err == nil || !strings.Contains(err.Error(), "public internet") {
		t.Errorf("loopback: %v", err)
	}
}

func TestPackURL(t *testing.T) {
	got, err := packURL("https://github.com/you/badges/blob/main/packs/a.json#L1")
	if err != nil || got != "https://raw.githubusercontent.com/you/badges/main/packs/a.json" {
		t.Errorf("%s %v", got, err)
	}
}

func TestFactsText(t *testing.T) {
	f := Facts{Resolution: "4K", Video: "hevc", HDR: "DOVI", Audio: "truehd", Channels: "8", Release: "IMAX.NF.Atmos"}
	if got := f.Text(); got != "2160p DV HEVC truehd 7.1 IMAX.NF.Atmos Netflix" {
		t.Error(got)
	}
}
