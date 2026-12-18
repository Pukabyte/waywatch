package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// libraryPageSize is deliberately small so that even a test library of a
// few clips is read over several pages and the cursor is exercised.
const libraryPageSize = 2

// libraryItemsCheck lists every library page by page through the adapter's
// LibraryItemLister, the way the library sync does, and checks what each
// item carries.
func libraryItemsCheck(ctx context.Context, rep *Report, ll providers.LibraryLister, il providers.LibraryItemLister) {
	rep.Run("library_items", func() (Status, string, any) {
		libs, err := ll.Libraries(ctx)
		if err != nil {
			return Fail, errText(err), nil
		}
		type listing struct {
			Library string                  `json:"library"`
			Pages   int                     `json:"pages"`
			Total   *int64                  `json:"total,omitempty"`
			Items   []providers.LibraryItem `json:"items"`
		}
		var out []listing
		var parts, problems []string
		for _, lib := range libs {
			l := listing{Library: lib.Name}
			seen := map[string]bool{}
			cursor := ""
			for {
				page, err := il.LibraryItems(ctx, providers.LibraryItemsRequest{LibraryID: lib.ID, Cursor: cursor, Limit: libraryPageSize})
				if err != nil {
					return Fail, lib.Name + ": " + errText(err), out
				}
				l.Pages++
				if page.Total != nil {
					l.Total = page.Total
				}
				for _, it := range page.Items {
					if seen[it.ID] {
						problems = append(problems, lib.Name+": item "+it.ID+" listed twice")
					}
					seen[it.ID] = true
					problems = append(problems, itemProblems(lib.Name, it)...)
					l.Items = append(l.Items, it)
				}
				if page.Next == "" || l.Pages > 1000 {
					break
				}
				cursor = page.Next
			}
			if l.Total != nil && int64(len(l.Items)) != *l.Total {
				// Series are listed with their episodes, so the totals match
				// the listing; virtual items are dropped after reading.
				problems = append(problems, fmt.Sprintf("%s: %d items listed, server total %d", lib.Name, len(l.Items), *l.Total))
			}
			types := map[providers.ItemType]int{}
			for _, it := range l.Items {
				types[it.Type]++
			}
			parts = append(parts, fmt.Sprintf("%s: %d items in %d pages %v", lib.Name, len(l.Items), l.Pages, types))
			out = append(out, l)
		}
		if len(problems) > 0 {
			return Fail, strings.Join(problems, "; "), out
		}
		return Pass, strings.Join(parts, "; "), out
	})
}

// itemProblems reports fields a playable item from a scanned local file
// should always have.
func itemProblems(lib string, it providers.LibraryItem) []string {
	var p []string
	name := lib + "/" + it.Title
	if it.ID == "" || it.Title == "" {
		p = append(p, name+": no id or title")
	}
	if it.AddedAt.IsZero() {
		p = append(p, name+": no added date")
	}
	switch it.Type {
	case providers.ItemSeries:
		return p // a series is metadata only: no file, size or streams
	case providers.ItemEpisode:
		if it.ParentID == "" || it.SeasonNumber == nil || it.EpisodeNumber == nil {
			p = append(p, name+": episode without series, season or number")
		}
	}
	if it.SizeBytes == nil || *it.SizeBytes <= 0 {
		p = append(p, name+": no file size")
	}
	if it.Container == "" || it.RuntimeMS <= 0 {
		p = append(p, name+": no container or run time")
	}
	if len(it.AudioCodecs) == 0 {
		p = append(p, name+": no audio codec")
	}
	if it.Type != providers.ItemTrack && (it.VideoCodec == "" || it.Width == 0 || it.Height == 0) {
		p = append(p, name+": no video codec or size")
	}
	return p
}
