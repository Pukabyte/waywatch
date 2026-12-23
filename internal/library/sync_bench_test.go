package library

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// benchPage is a page of episodes of a few series with three genres and
// twelve actors each, eight of them shared by the series.
func benchPage(n int) []providers.LibraryItem {
	items := make([]providers.LibraryItem, n)
	for i := range items {
		it := episode(fmt.Sprintf("sync-%d", i), fmt.Sprintf("sync-series-%d", i/20), fmt.Sprintf("Episode %d", i), 1, i%20+1)
		for g := range 3 {
			it.Genres = append(it.Genres, fmt.Sprintf("Genre %d", (i/20*7+g*3)%25))
		}
		for a := range 12 {
			if a < 8 {
				it.Actors = append(it.Actors, fmt.Sprintf("Series Actor %d", i/20*8+a))
			} else {
				it.Actors = append(it.Actors, fmt.Sprintf("Guest Actor %d", i*4+a))
			}
		}
		items[i] = it
	}
	return items
}

// BenchmarkSyncPage stores one page of 100 items the way a sync does: listed
// again unchanged (nearly every page), all changed, and all new.
func BenchmarkSyncPage(b *testing.B) {
	s, _, ids := newBenchLibrary(b)
	ctx := context.Background()
	items := benchPage(100)
	save := func(b *testing.B, now int64) {
		b.Helper()
		if err := s.db.Tx(ctx, func(tx *sql.Tx) error {
			_, err := upsertItems(ctx, tx, ids[0], 1, passLibrary{ID: "sync-lib"}, items, now, true)
			return err
		}); err != nil {
			b.Fatal(err)
		}
	}
	remove := func(b *testing.B) {
		b.Helper()
		if _, err := s.db.W.ExecContext(ctx, `DELETE FROM library_items WHERE server_id=? AND remote_id>='sync-' AND remote_id<'sync.'`, ids[0]); err != nil {
			b.Fatal(err)
		}
	}
	b.Cleanup(func() { remove(b) })
	var n int64
	b.Run("unchanged", func(b *testing.B) {
		save(b, n)
		for b.Loop() {
			n++
			save(b, n)
		}
	})
	b.Run("changed", func(b *testing.B) {
		for b.Loop() {
			n++
			for i := range items {
				items[i].Bitrate = n
			}
			save(b, n)
		}
	})
	b.Run("new", func(b *testing.B) {
		for b.Loop() {
			b.StopTimer()
			remove(b)
			b.StartTimer()
			n++
			save(b, n)
		}
	})
	b.Run("delete", func(b *testing.B) {
		for b.Loop() {
			b.StopTimer()
			save(b, n)
			b.StartTimer()
			remove(b)
		}
	})
}
