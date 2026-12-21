package jellyfin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// Local reads of library items and library counts from jellyfin.db (10.11+).
//
// Items are rebuilt as the same libItemDTO the API returns and run through
// mapLibraryItem, so the result shape is the API path's by construction. The
// ids are the API's: 32 lowercase hex, no dashes.

// itemScope limits BaseItems rows (alias b) to a library: items whose
// TopParentId is the library's collection folder, or that have it as an
// ancestor. Arguments: the library id twice, in the stored guid form.
const itemScope = `(b.TopParentId = ? OR EXISTS (SELECT 1 FROM AncestorIds a WHERE a.ItemId = b.Id AND a.ParentItemId = ?))`

// itemsSchema lists exactly what the item listing reads.
var itemsSchema = []struct {
	table string
	cols  []string
}{
	{"BaseItems", []string{"Id", "Type", "Name", "SortName", "ProductionYear", "RunTimeTicks", "DateCreated", "Container", "Path",
		"Width", "Height", "IndexNumber", "ParentIndexNumber", "SeriesName", "SeriesId", "Size", "TotalBitrate",
		"IsVirtualItem", "TopParentId", "PrimaryVersionId", "ExtraType", "OwnerId"}},
	{"AncestorIds", []string{"ItemId", "ParentItemId"}},
	{"MediaStreamInfos", []string{"ItemId", "StreamIndex", "StreamType", "Codec", "Width", "Height", "IsDefault",
		"VideoRange", "VideoRangeType", "ColorTransfer", "DvProfile"}},
	{"ItemValues", []string{"ItemValueId", "Type", "Value"}},
	{"ItemValuesMap", []string{"ItemId", "ItemValueId"}},
	{"BaseItemProviders", []string{"ItemId", "ProviderId", "ProviderValue"}},
	{"Peoples", []string{"Id", "Name", "PersonType"}},
	{"PeopleBaseItemMap", []string{"ItemId", "PeopleId", "SortOrder", "ListOrder"}},
}

// countSchema lists what the library counts read.
var countSchema = itemsSchema[:2]

func (l *localState) validator(schema []struct {
	table string
	cols  []string
}, s *dbSlot) func(context.Context, *sql.DB) error {
	return func(ctx context.Context, db *sql.DB) error {
		for _, t := range schema {
			if err := localdb.RequireTables(ctx, db, t.table); err != nil {
				return err
			}
			if err := localdb.RequireColumns(ctx, db, t.table, t.cols...); err != nil {
				return err
			}
		}
		c, err := probeGuidCodec(ctx, db)
		if err != nil {
			return fmt.Errorf("%w: %v", localdb.ErrUnavailable, err)
		}
		s.codec = c // s.mu is held by dbSlot.get while validating
		return nil
	}
}

func (s *dbSlot) guidCodec() guidCodec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.codec
}

// typeClause matches BaseItems.Type, which holds the CLR type name
// ("MediaBrowser.Controller.Entities.Movies.Movie"), by its last segment, the
// way includeItemTypes names it.
func typeClause(types []string) (string, []any) {
	parts := make([]string, 0, len(types))
	args := make([]any, 0, 2*len(types))
	for _, t := range types {
		parts = append(parts, "(b.Type = ? OR b.Type LIKE ?)")
		args = append(args, t, "%."+t)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// localContainer is containerName, except that a demuxer list is only
// resolved when one of its entries is the file's extension.
func localContainer(raw, path string) (string, bool) {
	if !strings.Contains(raw, ",") {
		return raw, true
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.ReplaceAll(path, "\\", "/")), "."))
	for _, part := range strings.Split(raw, ",") {
		if ext != "" && strings.EqualFold(strings.TrimSpace(part), ext) {
			return containerName(raw, path), true
		}
	}
	return "", false
}

// shortType reduces a stored CLR type name to its BaseItemKind name.
func shortType(t string) string {
	if i := strings.LastIndex(t, "."); i >= 0 {
		return t[i+1:]
	}
	return t
}

// localListable reports whether the local path can list these item types.
// Tracks are left to the API: an Audio item's AlbumId is resolved by the
// server and is not a column.
func localListable(types string) bool {
	for _, t := range strings.Split(types, ",") {
		if t == "Audio" {
			return false
		}
	}
	return true
}

// localRefusal means the local path will not answer for this library. The
// database itself is fine, so the handle is kept open.
type localRefusal struct{ why string }

func (e *localRefusal) Error() string { return localdb.ErrUnavailable.Error() + ": " + e.why }
func (e *localRefusal) Unwrap() error { return localdb.ErrUnavailable }

func errUnsupportedLocal(why string) error { return &localRefusal{why} }

// precheckItems refuses libraries whose API listing depends on rules this
// reader does not reproduce: alternate versions (merged items and summed
// sizes), extras and other owned items.
func precheckItems(ctx context.Context, db *sql.DB, tc string, targs []any, scopeArgs []any) error {
	q := `SELECT 1 FROM BaseItems b WHERE (b.PrimaryVersionId IS NOT NULL AND b.PrimaryVersionId <> '' OR b.ExtraType IS NOT NULL OR b.OwnerId IS NOT NULL) AND ` +
		tc + ` AND ` + itemScope + ` LIMIT 1`
	var one int
	err := db.QueryRowContext(ctx, q, append(append([]any{}, targs...), scopeArgs...)...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return errUnsupportedLocal("library has alternate versions, extras or owned items")
}

func queryRows(ctx context.Context, db *sql.DB, q string, args []any, each func(v []any) error) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		v := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range v {
			ptrs[i] = &v[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		if err := each(v); err != nil {
			return err
		}
	}
	return rows.Err()
}

// localLibraryItems returns one page of a library from jellyfin.db, in the
// order the API listing uses (DateCreated, SortName ascending).
func (p *Provider) localLibraryItems(ctx context.Context, libraryID string, cur listCursor, limit int, since time.Time) (providers.LibraryItemsPage, error) {
	var page providers.LibraryItemsPage
	s := p.local.main
	err := s.use(ctx, "items", p.local.validator(itemsSchema, s), func(db *sql.DB) error {
		codec := s.guidCodec()
		lib, err := codec.toDB(libraryID)
		if err != nil {
			return err
		}
		scopeArgs := []any{lib, lib}
		types := strings.Split(cur.types, ",")
		tc, targs := typeClause(types)
		if err := precheckItems(ctx, db, tc, targs, scopeArgs); err != nil {
			return err
		}
		where := tc + ` AND COALESCE(b.IsVirtualItem, 0) = 0 AND ` + itemScope
		wargs := append(append([]any{}, targs...), scopeArgs...)
		if !since.IsZero() {
			// DateLastSaved is what minDateLastSaved compares in the server.
			// A database without the column cannot answer: use the API.
			if err := localdb.RequireColumns(ctx, db, "BaseItems", "DateLastSaved"); err != nil {
				return errUnsupportedLocal("BaseItems has no DateLastSaved column")
			}
			where += ` AND ` + savedSinceClause
			wargs = append(wargs, savedSinceArg(since))
		}

		if cur.offset == 0 {
			var n int64
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM BaseItems b WHERE `+where, wargs...).Scan(&n); err != nil {
				return err
			}
			page.Total = &n
		}

		dtos := []*libItemDTO{}
		byID := map[string]*libItemDTO{}
		var ids []any
		q := `SELECT b.Id, b.Type, b.Name, b.ProductionYear, b.RunTimeTicks, b.DateCreated, b.Container, b.Path,
			b.Width, b.Height, b.IndexNumber, b.ParentIndexNumber, b.SeriesName, b.SeriesId, b.Size, b.TotalBitrate
			FROM BaseItems b WHERE ` + where + ` ORDER BY b.DateCreated, b.SortName, b.Id LIMIT ? OFFSET ?`
		err = queryRows(ctx, db, q, append(append([]any{}, wargs...), limit, cur.offset), func(v []any) error {
			id, err := fromDB(v[0])
			if err != nil || id == "" {
				return errors.New("item without a readable id")
			}
			d := &libItemDTO{
				ID:                id,
				Type:              shortType(asString(v[1])),
				Name:              asString(v[2]),
				ProductionYear:    optInt(v[3]),
				RunTimeTicks:      optInt64(v[4]),
				Width:             optInt(v[8]),
				Height:            optInt(v[9]),
				IndexNumber:       optInt(v[10]),
				ParentIndexNumber: optInt(v[11]),
				SeriesName:        asString(v[12]),
			}
			d.DateCreated.Time = parseDBTime(v[5])
			if sid, err := fromDB(v[13]); err == nil {
				d.SeriesID = sid
			} else {
				return errors.New("unreadable series id")
			}
			raw := asString(v[6])
			c, ok := localContainer(raw, asString(v[7]))
			if !ok {
				// A demuxer list with no entry for the file's extension: which
				// name the API reports for it is not known, so use the API.
				return errUnsupportedLocal("container " + raw + " does not match the file extension")
			}
			d.Container = c
			// One media source: alternate versions were refused above.
			src := mediaSourceDTO{Container: d.Container, Size: optInt64(v[14]), Bitrate: optInt64(v[15]), RunTimeTicks: d.RunTimeTicks}
			d.MediaSources = []mediaSourceDTO{src}
			dtos = append(dtos, d)
			byID[id] = d
			arg, err := codec.toDB(id)
			if err != nil {
				return err
			}
			ids = append(ids, arg)
			return nil
		})
		if err != nil {
			return err
		}
		if len(dtos) > 0 {
			if err := fillItemDetails(ctx, db, byID, ids); err != nil {
				return err
			}
		}
		page.Items = make([]providers.LibraryItem, 0, len(dtos))
		for _, d := range dtos {
			if it, ok := mapLibraryItem(d); ok {
				page.Items = append(page.Items, it)
			}
		}
		if len(dtos) >= limit {
			page.Next = listCursor{offset: cur.offset + len(dtos), types: cur.types}.encode()
		}
		return nil
	})
	if err != nil {
		return providers.LibraryItemsPage{}, err
	}
	return page, nil
}

// savedSinceClause keeps items saved at or after the bound time. The stored
// text (EF Core writes "2006-01-02 15:04:05.FFFFFFF", the fraction trimmed) is
// normalised to milliseconds so that values of different lengths compare
// correctly. An item with no usable DateLastSaved is kept: its change time is
// unknown, so it must not be skipped.
const savedSinceClause = `(b.DateLastSaved IS NULL OR strftime('%Y-%m-%d %H:%M:%f', b.DateLastSaved) IS NULL OR
	strftime('%Y-%m-%d %H:%M:%f', b.DateLastSaved) >= ?)`

// savedSinceArg formats t (floored to the millisecond) the way savedSinceClause
// normalises the column.
func savedSinceArg(t time.Time) string {
	return t.UTC().Truncate(time.Millisecond).Format("2006-01-02 15:04:05.000")
}

// fillItemDetails adds streams, genres, provider ids and cast to the items.
// ids are the items' keys in the stored form, in any order.
func fillItemDetails(ctx context.Context, db *sql.DB, byID map[string]*libItemDTO, ids []any) error {
	in := inList(len(ids))
	itemOf := func(v any) *libItemDTO {
		id, err := fromDB(v)
		if err != nil {
			return nil
		}
		return byID[id]
	}

	err := queryRows(ctx, db, `SELECT ItemId, StreamType, Codec, Width, Height, IsDefault, VideoRange, VideoRangeType, ColorTransfer, DvProfile
		FROM MediaStreamInfos WHERE ItemId IN (`+in+`) ORDER BY ItemId, StreamIndex`, ids, func(v []any) error {
		d := itemOf(v[0])
		if d == nil {
			return nil
		}
		if _, numeric := asInt64(v[7]); numeric {
			return errors.New("VideoRangeType is not text")
		}
		st := streamDTO{
			Type:           streamKind(v[1]),
			Codec:          asString(v[2]),
			Width:          optInt(v[3]),
			Height:         optInt(v[4]),
			VideoRange:     asString(v[6]),
			VideoRangeType: asString(v[7]),
			ColorTransfer:  asString(v[8]),
			DvProfile:      optInt(v[9]),
		}
		st.IsDefault, _ = v[5].(bool)
		if n, ok := asInt64(v[5]); ok {
			st.IsDefault = n != 0
		}
		d.MediaSources[0].MediaStreams = append(d.MediaSources[0].MediaStreams, st)
		return nil
	})
	if err != nil {
		return err
	}

	// Genre is ItemValues.Type 2 (Artist 0, AlbumArtist 1, Genre 2, Studio 3, Tags 4).
	err = queryRows(ctx, db, `SELECT m.ItemId, v.Value FROM ItemValuesMap m JOIN ItemValues v ON v.ItemValueId = m.ItemValueId
		WHERE v.Type = 2 AND m.ItemId IN (`+in+`) ORDER BY m.ItemId, v.Value`, ids, func(v []any) error {
		if d := itemOf(v[0]); d != nil {
			d.Genres = append(d.Genres, asString(v[1]))
		}
		return nil
	})
	if err != nil {
		return err
	}

	err = queryRows(ctx, db, `SELECT ItemId, ProviderId, ProviderValue FROM BaseItemProviders WHERE ItemId IN (`+in+`) ORDER BY ItemId, ProviderId`, ids, func(v []any) error {
		d := itemOf(v[0])
		if d == nil {
			return nil
		}
		if d.ProviderIDs == nil {
			d.ProviderIDs = map[string]any{}
		}
		if k := asString(v[1]); k != "" {
			d.ProviderIDs[k] = asString(v[2])
		}
		return nil
	})
	if err != nil {
		return err
	}

	return queryRows(ctx, db, `SELECT m.ItemId, p.Name, p.PersonType FROM PeopleBaseItemMap m JOIN Peoples p ON p.Id = m.PeopleId
		WHERE m.ItemId IN (`+in+`) ORDER BY m.ItemId, m.ListOrder, m.SortOrder`, ids, func(v []any) error {
		if d := itemOf(v[0]); d != nil {
			d.People = append(d.People, personDTO{Name: asString(v[1]), Type: asString(v[2])})
		}
		return nil
	})
}

// streamKind names a MediaStreamInfos.StreamType. EF Core stores the enum as
// an integer (Audio 0, Video 1, Subtitle 2, EmbeddedImage 3, Data 4, Lyric 5);
// text names are accepted too.
func streamKind(v any) string {
	if n, ok := asInt64(v); ok {
		switch n {
		case 0:
			return "Audio"
		case 1:
			return "Video"
		case 2:
			return "Subtitle"
		}
		return "Other"
	}
	s := asString(v)
	for _, k := range []string{"Audio", "Video", "Subtitle"} {
		if strings.EqualFold(s, k) {
			return k
		}
	}
	return "Other"
}

// localLibraryCounts counts playable items per library, keyed by library id,
// for the libraries whose count the local path can reproduce. Libraries
// missing from the result (box sets, libraries with alternate versions or
// extras) are counted through the API.
func (p *Provider) localLibraryCounts(ctx context.Context, folders []virtualFolderDTO) (map[string]*int64, error) {
	out := map[string]*int64{}
	s := p.local.main
	err := s.use(ctx, "counts", p.local.validator(countSchema, s), func(db *sql.DB) error {
		codec := s.guidCodec()
		for _, f := range folders {
			types, ok := countTypes[f.CollectionType]
			if !ok || f.ItemID == "" || strings.Contains(types, "BoxSet") {
				continue
			}
			lib, err := codec.toDB(f.ItemID)
			if err != nil {
				return err
			}
			scopeArgs := []any{lib, lib}
			tc, targs := typeClause(strings.Split(types, ","))
			if err := precheckItems(ctx, db, tc, targs, scopeArgs); err != nil {
				var ref *localRefusal
				if errors.As(err, &ref) {
					continue // this library only: the API counts it
				}
				return err
			}
			var n int64
			err = db.QueryRowContext(ctx, `SELECT count(*) FROM BaseItems b WHERE `+tc+` AND `+itemScope,
				append(append([]any{}, targs...), scopeArgs...)...).Scan(&n)
			if err != nil {
				return err
			}
			out[f.ItemID] = &n
		}
		return nil
	})
	return out, err
}
