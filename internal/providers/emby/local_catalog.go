package emby

// Read-only catalog pages from Emby's private library.db. This reader only
// enables the live-verified movie and television schemas; other library kinds
// deliberately continue through the API rather than guessing private enums.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/providers/localdb"
)

const embyLibraryDB = "library.db"

const (
	// catalogPatience is how long a listing waits for a failing local catalog
	// before it is read from the API instead. Reading a large library from the
	// API takes thousands of requests, so short outages are waited out.
	catalogPatience = time.Hour
	// catalogVersionTTL is how long a verified server version is trusted, so
	// that local pages do not each cost an API request.
	catalogVersionTTL = 10 * time.Minute
)

// errCatalogUnsupported marks a local catalog that will not start working by
// waiting: the option is off, or the server runs an unverified version.
var errCatalogUnsupported = fmt.Errorf("%w: catalog not supported", localdb.ErrUnavailable)

// catalogHealth remembers the last version check and how long local catalog
// reads have been failing.
type catalogHealth struct {
	mu           sync.Mutex
	verifiedAt   time.Time
	failingSince time.Time
}

func (p *Provider) catalogRecovered() {
	p.catalogHealth.mu.Lock()
	defer p.catalogHealth.mu.Unlock()
	p.catalogHealth.failingSince = time.Time{}
}

// catalogGivesWay reports whether a listing should be read from the API after
// a failed local read. A new listing does so whenever the database cannot be
// used. A resumed one would have to start over, so it first keeps its position
// and retries, unless waiting cannot help. Failed requests to the server are
// retried in both cases, since the API needs the same server.
func (p *Provider) catalogGivesWay(err error, resumed bool) bool {
	h := &p.catalogHealth
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failingSince.IsZero() {
		h.failingSince = p.now()
	}
	if errors.Is(err, errCatalogUnsupported) || (!resumed && errors.Is(err, localdb.ErrUnavailable)) {
		return true
	}
	return p.now().Sub(h.failingSince) >= catalogPatience
}

type localCatalogCursor struct {
	id      int64
	types   string
	roots   []int64
	library string
}

func (c localCatalogCursor) encode() string {
	v := url.Values{"v": {"2"}, "s": {"local"}, "i": {strconv.FormatInt(c.id, 10)}, "t": {c.types}}
	v.Set("l", c.library)
	for _, id := range c.roots {
		v.Add("r", strconv.FormatInt(id, 10))
	}
	return v.Encode()
}
func isLocalCatalogCursor(s string) bool {
	v, e := url.ParseQuery(s)
	return e == nil && v.Get("v") == "2" && v.Get("s") == "local"
}
func decodeLocalCatalogCursor(s string) (localCatalogCursor, error) {
	v, e := url.ParseQuery(s)
	if e != nil || v.Get("v") != "2" || v.Get("s") != "local" {
		return localCatalogCursor{}, errors.New("unrecognized local catalog cursor")
	}
	id, e := strconv.ParseInt(v.Get("i"), 10, 64)
	if e != nil || id < 0 || v.Get("t") == "" {
		return localCatalogCursor{}, errors.New("unrecognized local catalog cursor")
	}
	if _, ok := localEmbyTypes[v.Get("t")]; !ok {
		return localCatalogCursor{}, errors.New("unrecognized local catalog types")
	}
	if v.Get("l") == "" || len(v["r"]) == 0 || len(v["r"]) > 128 {
		return localCatalogCursor{}, errors.New("unrecognized local catalog scope")
	}
	roots := make([]int64, 0, len(v["r"]))
	for _, raw := range v["r"] {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n <= 0 {
			return localCatalogCursor{}, errors.New("unrecognized local catalog root")
		}
		roots = append(roots, n)
	}
	return localCatalogCursor{id: id, types: v.Get("t"), library: v.Get("l"), roots: roots}, nil
}

var localEmbyTypes = map[string][]int{"Movie": {5}, "Series,Episode": {6, 8}}

func (p *Provider) catalogDB() (*sql.DB, error) {
	path := strings.TrimSpace(p.cfg.LocalDB)
	if path == "" {
		return nil, fmt.Errorf("%w: no path configured", errCatalogUnsupported)
	}
	if !strings.EqualFold(filepath.Base(path), embyLibraryDB) {
		path = filepath.Join(filepath.Dir(path), embyLibraryDB)
	}
	s := &p.catalog
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		return s.db, nil
	}
	if s.failErr != nil && p.now().Sub(s.lastFail) < localRetry {
		return nil, s.failErr
	}
	db, err := localdb.Open(path)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = validateLocalCatalog(ctx, db)
		if err != nil {
			_ = db.Close()
		}
	}
	if err != nil {
		s.lastFail, s.failErr = p.now(), err
		return nil, err
	}
	s.db, s.failErr = db, nil
	return db, nil
}

func validateLocalCatalog(ctx context.Context, db *sql.DB) error {
	if err := localdb.RequireTables(ctx, db, "MediaItems", "AncestorIds2", "MediaStreams2", "ItemLinks2", "ItemPeople2"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "MediaItems", "Id", "Type", "Name", "DateCreated", "ProductionYear", "RunTimeTicks", "Container", "Size", "TotalBitrate", "Width", "Height", "SeriesId", "AlbumId", "ParentId", "Path", "ProviderIds", "IndexNumber", "ParentIndexNumber", "ExtraType", "PresentationUniqueKey"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "AncestorIds2", "ItemId", "AncestorId"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "MediaStreams2", "ItemId", "StreamIndex", "StreamType", "Codec", "IsDefault", "Height", "Width", "BitRate", "ColorTransfer", "ExtendedVideoType"); err != nil {
		return err
	}
	if err := localdb.RequireColumns(ctx, db, "ItemLinks2", "ItemId", "Type", "LinkedId", "LinkOrder"); err != nil {
		return err
	}
	return localdb.RequireColumns(ctx, db, "ItemPeople2", "ItemId", "PersonId", "PersonType", "ListOrder")
}

func (p *Provider) localCatalogItems(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	started := time.Now()
	var resultErr error
	defer func() {
		providers.ObserveResult(p.cfg.Observer, "library_items", providers.OperationSourceLocalDB, started, resultErr)
	}()
	page, resultErr := p.localCatalogItemsObserved(ctx, req)
	return page, resultErr
}

func (p *Provider) localCatalogItemsObserved(ctx context.Context, req providers.LibraryItemsRequest) (providers.LibraryItemsPage, error) {
	if req.LibraryID == "" {
		return providers.LibraryItemsPage{}, providers.Unsupported("local library.db catalog (all libraries)")
	}
	db, err := p.catalogDB()
	if err != nil {
		return providers.LibraryItemsPage{}, err
	}
	if err := p.verifyLocalCatalogVersion(ctx); err != nil {
		return providers.LibraryItemsPage{}, err
	}
	var cur localCatalogCursor
	var roots []int64
	if req.Cursor == "" {
		folder, err := p.virtualFolder(ctx, req.LibraryID)
		if err != nil {
			return providers.LibraryItemsPage{}, err
		}
		cur.types = embyListTypes[lower(folder.CollectionType)]
		if _, ok := localEmbyTypes[cur.types]; !ok {
			return providers.LibraryItemsPage{}, fmt.Errorf("%w: local reader has no verified mapping for %q", localdb.ErrUnavailable, folder.CollectionType)
		}
		roots, err = localCatalogRoots(ctx, db, folder.Locations)
		if err != nil {
			return providers.LibraryItemsPage{}, err
		}
		cur.roots = roots
		cur.library = req.LibraryID
	} else {
		cur, err = decodeLocalCatalogCursor(req.Cursor)
		if err != nil {
			return providers.LibraryItemsPage{}, err
		}
		if cur.library != req.LibraryID {
			return providers.LibraryItemsPage{}, errors.New("local catalog cursor belongs to another library")
		}
		roots = cur.roots

	}
	types := localEmbyTypes[cur.types]
	if len(types) == 0 {
		return providers.LibraryItemsPage{}, fmt.Errorf("invalid local catalog cursor types %q", cur.types)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > embyMaxPage {
		limit = embyMaxPage
	}
	rootMarks := strings.TrimSuffix(strings.Repeat("?,", len(roots)), ",")
	typeMarks := strings.TrimSuffix(strings.Repeat("?,", len(types)), ",")
	q := `SELECT m.Id,m.Type,m.Name,m.DateCreated,m.ProductionYear,m.RunTimeTicks,m.Container,m.Size,m.TotalBitrate,m.Width,m.Height,m.SeriesId,m.AlbumId,m.ProviderIds,m.IndexNumber,m.PresentationUniqueKey FROM MediaItems m WHERE m.Id>? AND m.Path IS NOT NULL AND m.ExtraType IS NULL AND m.Type IN (` + typeMarks + `) AND EXISTS (SELECT 1 FROM AncestorIds2 a WHERE a.ItemId=m.Id AND a.AncestorId IN (` + rootMarks + `)) ORDER BY m.Id LIMIT ?`
	// Arguments follow placeholders: id, types then roots.
	args := append([]any{cur.id}, intArgs(types)...)
	for _, r := range roots {
		args = append(args, r)
	}
	args = append(args, limit)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return providers.LibraryItemsPage{}, fmt.Errorf("%w: catalog page: %v", localdb.ErrUnavailable, err)
	}
	defer rows.Close()
	local := make([]*libItem, 0, limit)
	var last int64
	for rows.Next() {
		var id, typ int64
		var name, container, series, album, provider, presentation sql.NullString
		var created any
		var year, runtime, size, bitrate, width, height, index sql.NullInt64
		if err := rows.Scan(&id, &typ, &name, &created, &year, &runtime, &container, &size, &bitrate, &width, &height, &series, &album, &provider, &index, &presentation); err != nil {
			return providers.LibraryItemsPage{}, fmt.Errorf("%w: catalog row: %v", localdb.ErrUnavailable, err)
		}

		last = id
		d := libItem{ID: strconv.FormatInt(id, 10), Name: name.String, Type: localTypeName(int(typ)), Container: container.String, RunTimeTicks: runtime.Int64, Bitrate: bitrate.Int64, Width: int(width.Int64), Height: int(height.Int64), SeriesID: series.String, AlbumID: album.String, ProviderIDs: parseLocalProviderIDs(provider.String)}
		if year.Valid && year.Int64 > 0 {
			y := int(year.Int64)
			d.ProductionYear = &y
		}
		if size.Valid && size.Int64 > 0 {
			n := size.Int64
			d.Size = &n
		}
		d.DateCreated.Time = parseLocalTime(created)
		if index.Valid {
			n := int(index.Int64)
			d.IndexNumber = &n
		}
		local = append(local, &d)
		if len(local) == limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return providers.LibraryItemsPage{}, fmt.Errorf("%w: catalog rows: %v", localdb.ErrUnavailable, err)
	}
	if err := rows.Close(); err != nil {
		return providers.LibraryItemsPage{}, fmt.Errorf("%w: close catalog page: %v", localdb.ErrUnavailable, err)
	}
	if err := hydrateLocalCatalog(ctx, db, local); err != nil {
		return providers.LibraryItemsPage{}, fmt.Errorf("%w: catalog metadata: %v", localdb.ErrUnavailable, err)
	}
	if err := p.hydrateAmbiguousCatalogSources(ctx, db, local); err != nil {
		return providers.LibraryItemsPage{}, err
	}
	items := make([]providers.LibraryItem, 0, len(local))
	for _, item := range local {
		if item.localOmit {
			continue
		}
		if it, ok := mapLibItem(item); ok {
			items = append(items, it)
		}
	}
	page := providers.LibraryItemsPage{Items: items}
	if len(local) == limit {
		page.Next = (localCatalogCursor{id: last, types: cur.types, library: cur.library, roots: cur.roots}).encode()
	}
	return page, nil
}

// library.db is private implementation detail. This layout was live-verified
// on Emby 4.11. Keep a hard gate until other versions have parity evidence.
func (p *Provider) verifyLocalCatalogVersion(ctx context.Context) error {
	// A media-server upgrade can happen without recreating this provider, so
	// the version is checked again from time to time, also while resuming.
	h := &p.catalogHealth
	h.mu.Lock()
	fresh := !h.verifiedAt.IsZero() && p.now().Sub(h.verifiedAt) < catalogVersionTTL
	h.mu.Unlock()
	if fresh {
		return nil
	}
	info, err := p.systemInfo(ctx)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(info.Version, "4.11.") {
		return fmt.Errorf("%w: library.db catalog requires the verified Emby 4.11 layout", errCatalogUnsupported)
	}
	h.mu.Lock()
	h.verifiedAt = p.now()
	h.mu.Unlock()
	return nil
}

func (p *Provider) virtualFolder(ctx context.Context, id string) (virtualFolder, error) {
	var r virtualFolderQuery
	if err := p.client.Do(ctx, "GET", "/Library/VirtualFolders/Query", nil, nil, &r); err != nil {
		return virtualFolder{}, err
	}
	for _, f := range r.Items {
		if f.ItemID == id || f.ID == id {
			return f, nil
		}
	}
	return virtualFolder{}, &providers.Error{Kind: providers.ErrNotFound, Op: "GET /Library/VirtualFolders/Query", Err: errors.New("library not found")}
}
func localCatalogRoots(ctx context.Context, db *sql.DB, locations []string) ([]int64, error) {
	if len(locations) == 0 || len(locations) > 128 {
		return nil, fmt.Errorf("%w: no library locations", localdb.ErrUnavailable)
	}
	roots := make([]int64, 0, len(locations))
	for _, path := range locations {
		var id int64
		if err := db.QueryRowContext(ctx, `SELECT Id FROM MediaItems WHERE Path = ? COLLATE NOCASE AND Type = 3`, path).Scan(&id); err != nil {
			return nil, fmt.Errorf("%w: library location not found", localdb.ErrUnavailable)
		}
		roots = append(roots, id)
	}
	return roots, nil
}
func intArgs(ns []int) []any {
	a := make([]any, len(ns))
	for i, n := range ns {
		a[i] = n
	}
	return a
}
func localTypeName(t int) string {
	switch t {
	case 5:
		return "Movie"
	case 6:
		return "Series"
	case 8:
		return "Episode"
	}
	return ""
}
func parseLocalProviderIDs(s string) map[string]string {
	out := map[string]string{}
	for _, v := range strings.Split(s, "|") {
		k, val, ok := strings.Cut(v, "=")
		if ok {
			out[k] = val
		}
	}
	return out
}
func parseLocalTime(v any) time.Time {
	switch x := v.(type) {
	case int64:
		if x > 0 {
			return time.Unix(x, 0).UTC()
		}
	case float64:
		if x > 0 {
			return time.Unix(int64(x), 0).UTC()
		}
	case []byte:
		return parseLocalTime(string(x))
	case string:
		if n, e := strconv.ParseInt(x, 10, 64); e == nil {
			return parseLocalTime(n)
		}
		if t, e := time.Parse(time.RFC3339, x); e == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
