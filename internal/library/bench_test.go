package library

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/benchdata"
	"github.com/TaakoOfficial/waywatch/internal/config"
	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// benchItems is how many library items the benchmarks track, set by
// WAYWATCH_BENCH_ITEMS (default 100 000).
func benchItems() int {
	if n, err := strconv.Atoi(os.Getenv("WAYWATCH_BENCH_ITEMS")); err == nil && n > 0 {
		return n
	}
	return 100_000
}

func newBenchLibrary(b *testing.B) (*Service, Filter, []int64) {
	b.Helper()
	ctx := context.Background()
	service := func(db *database.DB, res *benchdata.Result) (*Service, Filter, []int64) {
		s := New(db, servers.NewStore(db, nil), nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
		s.now = res.NowTime
		if _, err := s.IndexSearch(ctx); err != nil {
			b.Fatal(err)
		}
		return s, Filter{From: res.NowTime().Add(-90 * 24 * time.Hour), To: res.NowTime()}, res.ServerIDs
	}
	// WAYWATCH_BENCH_LIBRARY_DB keeps the seeded database, so later runs
	// start at once. Delete the file after changing a migration.
	keep := os.Getenv("WAYWATCH_BENCH_LIBRARY_DB")
	if _, err := os.Stat(keep); keep != "" && err == nil {
		cfg, err := config.Load(nil) // WAYWATCH_DB_CACHE_MB, or the default
		if err != nil {
			b.Fatal(err)
		}
		db, err := database.Open(ctx, keep, database.WithCache(cfg.DatabaseCacheMB))
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { db.Close() })
		res, err := benchdata.Load(ctx, db)
		if err != nil {
			b.Fatal(err)
		}
		return service(db, res)
	}
	db, res := benchdata.Open(b, benchdata.DefaultSpec(benchdata.PlaysFromEnv(100_000)), true)
	exec := func(q string, args ...any) {
		b.Helper()
		if _, err := db.W.ExecContext(ctx, q, args...); err != nil {
			b.Fatal(err)
		}
	}
	exec(`PRAGMA synchronous=OFF`)
	exec(`PRAGMA cache_size=-262144`)
	exec(`DELETE FROM library_items`)
	now := res.NowTime().UnixMilli()
	const cols = `server_id,remote_id,library_remote_id,item_type,title,parent_remote_id,parent_title,season_number,episode_number,year,
		added_at,runtime_ms,container,video_codec,width,height,resolution,hdr,audio_codecs,bitrate,size_bytes,imdb_id,first_seen_at,last_seen_at`
	// The items the synthetic plays refer to, then filler up to the size asked for.
	exec(`INSERT INTO library_items(`+cols+`) SELECT server_id,item_remote_id,MAX(library_remote_id),MAX(item_type),MAX(title),'',MAX(series_title),
		MAX(season_number),MAX(episode_number),MAX(year),?-86400000*300,MAX(media_duration_ms),'mkv','hevc',1920,1080,'1080p','SDR','aac',8000000,
		4000000000+abs(random())%9000000000,'',?,? FROM plays WHERE item_remote_id<>'' AND item_type IN ('movie','episode','track','audiobook','video')
		GROUP BY server_id,item_remote_id`, now, now, now)
	per := benchItems() / len(res.ServerIDs)
	for _, id := range res.ServerIDs {
		exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
			INSERT INTO library_items(`+cols+`) SELECT ?,'fill-'||i,'lib-'||(i%8),
			CASE WHEN i%10=0 THEN 'movie' ELSE 'episode' END,'Title '||(i*7919%1000003),
			CASE WHEN i%10=0 THEN '' ELSE 'series-'||(i/40) END, CASE WHEN i%10=0 THEN '' ELSE 'Series '||(i/40) END,
			CASE WHEN i%10=0 THEN NULL ELSE i/10%6+1 END, CASE WHEN i%10=0 THEN NULL ELSE i%10 END, 1960+i%66,
			?-abs(random())%157680000000, 1200000+i%7200000,
			CASE i%4 WHEN 0 THEN 'mp4' ELSE 'mkv' END, CASE i%3 WHEN 0 THEN 'h264' WHEN 1 THEN 'hevc' ELSE 'av1' END, 3840, 2160,
			CASE i%4 WHEN 0 THEN '4K' WHEN 1 THEN '1080p' ELSE '720p' END, CASE i%5 WHEN 0 THEN 'HDR10' ELSE 'SDR' END,
			CASE i%3 WHEN 0 THEN 'aac' ELSE 'eac3,truehd' END, 12000000, CASE i%17 WHEN 0 THEN NULL ELSE 500000000+abs(random())%60000000000 END,
			CASE WHEN i%10=0 THEN 'tt'||i ELSE '' END, ?, ? FROM n`, per, id, now, now, now)
	}
	// The series of the episodes.
	exec(`INSERT INTO library_items(server_id,remote_id,library_remote_id,item_type,title,added_at,first_seen_at,last_seen_at)
		SELECT server_id,parent_remote_id,MIN(library_remote_id),'series',parent_title,MIN(added_at),MIN(first_seen_at),MIN(last_seen_at)
		FROM library_items WHERE item_type='episode' AND parent_remote_id<>'' GROUP BY server_id,parent_remote_id`)
	// Three genres and twelve actors each: eight shared by about 40 items (a
	// series), four of the item's own, from 160 000 people.
	const people = 160_000
	exec(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i<?)
		INSERT INTO library_names(id,kind,name) SELECT i+1, i<25, CASE WHEN i<25 THEN 'Genre '||i ELSE 'Regular Actor '||(i-25) END FROM n`, people+24)
	exec(`WITH RECURSIVE k(k) AS (SELECT 0 UNION ALL SELECT k+1 FROM k WHERE k<11)
		INSERT OR IGNORE INTO library_item_names(item_id,kind,name_id) SELECT i.id, 0, 26+CASE WHEN k<8 THEN (i.id/40*8+k)*7919%60000
			ELSE 60000+(i.id*4+k)*7919%100000 END FROM library_items i CROSS JOIN k ORDER BY i.id`)
	exec(`INSERT INTO library_item_names(item_id,kind,name_id) SELECT i.id, 1, 1+(i.id/40+k.value*7)%25
		FROM library_items i CROSS JOIN json_each('[0,1,2]') k ORDER BY i.id`)
	exec(`PRAGMA cache_size=-2000`)
	if keep != "" {
		exec(`VACUUM INTO ?`, keep)
	}
	return service(db, res)
}

// BenchmarkLibrary covers what every tab of the Libraries page asks for.
func BenchmarkLibrary(b *testing.B) {
	s, f, ids := newBenchLibrary(b)
	ctx := context.Background()
	one := f
	one.ServerID = ids[0]
	items := func(f Filter, q ItemQuery) func() error {
		return func() error { _, _, err := s.Items(ctx, f, q); return err }
	}
	for _, c := range []struct {
		name string
		run  func() error
	}{
		{"status", func() error { _, err := s.Status(ctx, f); return err }},
		{"overview", func() error { _, err := s.Overview(ctx, f, 24); return err }},
		{"items/added", items(f, ItemQuery{Sort: "added"})},
		{"items/title", items(f, ItemQuery{Sort: "title"})},
		{"items/size", items(f, ItemQuery{Sort: "size"})},
		{"items/size-one-server", items(one, ItemQuery{Sort: "size"})},
		{"items/movies-size", items(f, ItemQuery{Sort: "size", Type: "movie"})},
		{"items/search", items(f, ItemQuery{Q: "Series 12"})},
		{"items/search-rare", items(f, ItemQuery{Q: "Title 77777"})},
		{"items/search-broad", items(f, ItemQuery{Q: "Title"})},
		{"items/page-1000", items(f, ItemQuery{Sort: "added", Offset: 50_000})},
		{"watch/most", func() error { _, err := s.Watch(ctx, f, WatchQuery{Kind: "most"}); return err }},
		{"watch/never-series", func() error { _, err := s.Watch(ctx, one, WatchQuery{Kind: "never", Type: "series"}); return err }},
		{"watch/never", func() error { _, err := s.Watch(ctx, f, WatchQuery{Kind: "never", MinAgeDays: 30}); return err }},
		{"cold", func() error { _, err := s.Cold(ctx, f, ColdQuery{Days: 90, Limit: 50}); return err }},
		{"library-stats", func() error { _, err := s.LibraryStats(ctx, f, 90); return err }},
		{"popular-genres", func() error { _, err := s.Popular(ctx, f, "genre", 12); return err }},
		{"popular-actors", func() error { _, err := s.Popular(ctx, f, "actor", 12); return err }},
		{"transcoding", func() error { _, err := s.Transcoding(ctx, f, 25); return err }},
		{"recommendations", func() error { _, err := s.Recommendations(ctx, f, 3, 25); return err }},
		{"duplicates", func() error { _, err := s.Duplicates(ctx, f, 100); return err }},
	} {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				if err := c.run(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
