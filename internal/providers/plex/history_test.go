package plex

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

func TestImportHistory(t *testing.T) {
	_, srv := newFakePlex(t)
	var got []providers.HistoricalPlay
	var rowErrs []string
	err := newTestProvider(t, srv, testToken).ImportHistory(context.Background(),
		providers.HistoryImportOptions{RowError: func(row string, err error) { rowErrs = append(rowErrs, row+": "+err.Error()) }},
		func(h providers.HistoricalPlay) error { got = append(got, h); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(rowErrs) != 1 {
		t.Fatalf("plays=%d errors=%v", len(got), rowErrs)
	}
	h := got[0]
	if h.Key != "plex:/status/sessions/history/903" || h.Source != historySource || h.UserID != "1" || h.DeviceID != "12" {
		t.Errorf("play = %+v", h)
	}
	if !h.StartedAt.Equal(time.Unix(1765800000, 0)) || !h.StartApprox || !h.StoppedAt.IsZero() || h.WatchedMS != 0 {
		t.Errorf("times = %+v", h)
	}
	if h.Completed == nil || !*h.Completed || h.Method != providers.MethodUnknown || h.SourceMedia != nil {
		t.Errorf("verdict = %+v", h)
	}
	if h.Item.Type != providers.ItemEpisode || h.Item.SeriesTitle != "Harbour Lights" || *h.Item.SeasonNumber != 2 || *h.Item.EpisodeNumber != 3 || h.Item.LibraryID != "2" {
		t.Errorf("item = %+v", h.Item)
	}
	if got[1].UserID != "8008135" || got[1].Item.Type != providers.ItemMovie || !got[1].StartedAt.Equal(time.Unix(1765700000, 0)) {
		t.Errorf("second = %+v", got[1])
	}
}

func TestImportHistorySinceAndPaging(t *testing.T) {
	f, srv := newFakePlex(t)
	// 2.5 pages of rows, newest first.
	total := pageSize*2 + pageSize/2
	base := int64(1765000000)
	var pages []int
	f.routes["/status/sessions/history/all"] = func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("sort") != "viewedAt:desc" {
			t.Errorf("sort = %q", q.Get("sort"))
		}
		start, _ := strconv.Atoi(q.Get("X-Plex-Container-Start"))
		size, _ := strconv.Atoi(q.Get("X-Plex-Container-Size"))
		pages = append(pages, start)
		w.Write([]byte(`{"MediaContainer":{"totalSize":` + strconv.Itoa(total) + `,"Metadata":[`))
		for i := start; i < start+size && i < total; i++ {
			if i > start {
				w.Write([]byte(","))
			}
			w.Write([]byte(`{"historyKey":"/h/` + strconv.Itoa(i) + `","ratingKey":"1","type":"movie","title":"M","accountID":1,"viewedAt":` + strconv.FormatInt(base-int64(i)*60, 10) + `}`))
		}
		w.Write([]byte(`]}}`))
	}
	p := newTestProvider(t, srv, testToken)
	n := 0
	if err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { n++; return nil }); err != nil {
		t.Fatal(err)
	}
	if n != total || len(pages) != 3 {
		t.Fatalf("read %d rows in %v", n, pages)
	}
	// Since stops at the first older row, without reading further pages.
	pages, n = nil, 0
	since := time.Unix(base-int64(pageSize/2)*60, 0)
	if err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{Since: since}, func(providers.HistoricalPlay) error { n++; return nil }); err != nil {
		t.Fatal(err)
	}
	if n != pageSize/2+1 || len(pages) != 1 {
		t.Fatalf("since: read %d rows in %v", n, pages)
	}
	// Emit errors stop the read.
	stop := errors.New("stop")
	if err := p.ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("err = %v", err)
	}
}

// A full backfill must not silently stop at the catalog's 400-page limit.
func TestImportHistoryBeyondCatalogPageLimit(t *testing.T) {
	f, srv := newFakePlex(t)
	total := maxPages*pageSize + 1
	pages, count := 0, 0
	f.routes["/status/sessions/history/all"] = func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.URL.Query().Get("X-Plex-Container-Start"))
		pages++
		w.Write([]byte(`{"MediaContainer":{"totalSize":` + strconv.Itoa(total) + `,"Metadata":[`))
		for i := start; i < start+pageSize && i < total; i++ {
			if i > start {
				w.Write([]byte(","))
			}
			w.Write([]byte(`{"historyKey":"/h/` + strconv.Itoa(i) + `","ratingKey":"1","type":"movie","accountID":1,"viewedAt":1765000000}`))
		}
		w.Write([]byte(`]}}`))
	}
	err := newTestProvider(t, srv, testToken).ImportHistory(context.Background(), providers.HistoryImportOptions{}, func(providers.HistoricalPlay) error { count++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if count != total || pages != maxPages+1 {
		t.Fatalf("rows=%d pages=%d, want %d/%d", count, pages, total, maxPages+1)
	}
}
