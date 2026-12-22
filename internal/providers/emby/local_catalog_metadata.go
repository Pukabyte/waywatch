package emby

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

// hydrateLocalCatalog reads metadata only for the bounded page selected by the
// catalog cursor. No media paths or account data leave the database reader.
func hydrateLocalCatalog(ctx context.Context, db *sql.DB, items []*libItem) error {
	if len(items) == 0 {
		return nil
	}
	byID := make(map[string]*libItem, len(items))
	args := make([]any, 0, len(items))
	for _, it := range items {
		byID[it.ID] = it
		args = append(args, it.ID)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := db.QueryContext(ctx, `SELECT ItemId,StreamIndex,StreamType,Codec,IsDefault,Height,Width,ExtendedVideoType,ColorTransfer FROM MediaStreams2 WHERE ItemId IN (`+marks+`) ORDER BY ItemId,StreamIndex`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var index, typ, def, w, h, extended sql.NullInt64
		var codec, transfer sql.NullString
		if err = rows.Scan(&id, &index, &typ, &codec, &def, &w, &h, &extended, &transfer); err != nil {
			rows.Close()
			return err
		}
		it := byID[id]
		if it == nil {
			continue
		}
		s := mediaStream{Index: int(index.Int64), Codec: codec.String, IsDefault: def.Int64 != 0, Width: int(w.Int64), Height: int(h.Int64), ColorTransfer: transfer.String}
		switch typ.Int64 {
		case 1:
			s.Type = "Audio"
		case 2:
			s.Type = "Video"
		default:
			continue
		}
		if s.Type == "Video" && extended.Valid {
			switch extended.Int64 {
			case 0:
				s.ExtendedVideoType = "None"
			case 100:
				s.ExtendedVideoType = "Hdr10"
			case 130:
				s.ExtendedVideoType = "DolbyVision"
			default:
				it.localNeedsAPI = true
			}
		}
		it.MediaStreams = append(it.MediaStreams, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `SELECT l.ItemId,m.Name FROM ItemLinks2 l JOIN MediaItems m ON m.Id=l.LinkedId WHERE l.Type=2 AND l.ItemId IN (`+marks+`) ORDER BY l.ItemId,l.LinkOrder,l.LinkedId`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var name sql.NullString
		if err = rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		if it := byID[id]; it != nil && len(it.Genres) < 50 {
			it.Genres = append(it.Genres, name.String)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `SELECT p.ItemId,m.Name FROM ItemPeople2 p JOIN MediaItems m ON m.Id=p.PersonId WHERE p.PersonType=0 AND p.ItemId IN (`+marks+`) ORDER BY p.ItemId,p.ListOrder,p.PersonId`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var name sql.NullString
		if err = rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		if it := byID[id]; it != nil && len(it.People) < embyMaxActors {
			it.People = append(it.People, libPerson{Name: name.String, Type: "Actor"})
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `SELECT m.Id,m.IndexNumber,m.ParentIndexNumber,s.Name FROM MediaItems m LEFT JOIN MediaItems s ON s.Id=m.SeriesId WHERE m.Type=8 AND m.Id IN (`+marks+`)`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var episode, season sql.NullInt64
		var series sql.NullString
		if err = rows.Scan(&id, &episode, &season, &series); err != nil {
			rows.Close()
			return err
		}
		if it := byID[id]; it != nil {
			it.SeriesName = series.String
			if episode.Valid {
				v := int(episode.Int64)
				it.IndexNumber = &v
			}
			if season.Valid {
				v := int(season.Int64)
				it.ParentIndexNumber = &v
			}
		}
	}
	err = rows.Err()
	rows.Close()
	return err
}

// Alternate versions can contribute several MediaSources to an API item. For
// ambiguous presentation keys or unknown native video enums, use the API DTO
// instead of guessing how a private database layout groups their sizes.
func (p *Provider) hydrateAmbiguousCatalogSources(ctx context.Context, db *sql.DB, items []*libItem) error {
	if len(items) == 0 {
		return nil
	}
	args := make([]any, len(items))
	byID := make(map[string]*libItem, len(items))
	for i, it := range items {
		args[i] = it.ID
		byID[it.ID] = it
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT m.Id FROM MediaItems m WHERE m.Id IN (`+marks+`) AND m.PresentationUniqueKey IS NOT NULL AND m.PresentationUniqueKey<>'' AND EXISTS (SELECT 1 FROM MediaItems other WHERE other.Type=m.Type AND other.PresentationUniqueKey=m.PresentationUniqueKey AND other.Id<>m.Id AND other.Path IS NOT NULL AND other.ExtraType IS NULL)`, args...)
	if err != nil {
		return fmt.Errorf("%w: catalog versions: %v", localdb.ErrUnavailable, err)
	}
	ids := []string{}
	selected := map[string]bool{}
	for _, it := range items {
		if it.localNeedsAPI {
			ids = append(ids, it.ID)
			selected[it.ID] = true
		}
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("%w: catalog versions: %v", localdb.ErrUnavailable, err)
		}
		if !selected[id] {
			ids = append(ids, id)
			selected[id] = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("%w: catalog versions: %v", localdb.ErrUnavailable, err)
	}
	if len(ids) == 0 {
		return nil
	}
	var res libItemQuery
	q := url.Values{"Ids": {strings.Join(ids, ",")}, "Fields": {embyItemFields}, "EnableImages": {"false"}, "EnableUserData": {"false"}}
	if err := p.catalogClient.Do(ctx, http.MethodGet, "/Items", q, nil, &res); err != nil {
		return err
	}
	found := map[string]bool{}
	for _, it := range res.Items {
		if target := byID[it.ID]; target != nil {
			*target = it
			found[it.ID] = true
		}
	}
	for _, id := range ids {
		if !found[id] {
			// Unknown to the server (a leftover or just deleted row), so an API
			// listing would not have it either.
			byID[id].localOmit = true
		}
	}
	return nil
}
