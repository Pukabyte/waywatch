// Package providers defines the contract every media server adapter
// implements and the normalized data model they translate into.
//
// Adapters live in sub-packages (emby, jellyfin, plex, silo). The core never imports
// an adapter directly; it uses the registry package. An adapter implements
// Provider plus any of the optional interfaces below that its server supports.
// Optional features are only shown in the UI when both the interface is
// implemented and DetectCapabilities reports them as available, so unsupported
// functionality is never presented as working.
package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// Kind identifies a media server platform.
type Kind string

const (
	KindEmby     Kind = "emby"
	KindJellyfin Kind = "jellyfin"
	KindSilo     Kind = "silo"
	KindPlex     Kind = "plex"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool {
	return k == KindEmby || k == KindJellyfin || k == KindSilo || k == KindPlex
}

// Credential is the secret material for one server. It is stored encrypted
// and never serialized to API responses or logs.
type Credential struct {
	APIKey      string `json:"api_key"`
	AdminAPIKey string `json:"admin_api_key,omitempty"`
}

// String hides the secret when a Credential is accidentally logged.
func (Credential) String() string { return "Credential{redacted}" }

// LogValue keeps the secret out of slog output. It must return slog.Value
// to satisfy slog.LogValuer; otherwise slog's JSON handler marshals the
// struct, api_key included.
func (Credential) LogValue() slog.Value { return slog.StringValue("redacted") }

// Config is everything an adapter needs to talk to one server.
type Config struct {
	ServerID   int64
	BaseURL    string // validated, no trailing slash
	Credential Credential
	HTTP       *http.Client // policy-enforcing client from the security package
	// ExternalHTTP is credentialless, public-internet-only transport for approved artwork hosts.
	// Nil disables external artwork. Never substitute the server LAN client.
	ExternalHTTP *http.Client
	// ClientName/DeviceID identify Waywatch to servers that track devices.
	ClientName string
	DeviceID   string
	Version    string
	// LocalDB is an optional path to the server's own SQLite database. When
	// set, adapters that support it read library, user and history data from it
	// and fall back to the API on any failure. Empty means API only.
	LocalDB string
	// Observer receives bounded operation telemetry. It must never be used for
	// credentials, URLs, query values, item ids or other user-controlled data.
	// Nil disables observation.
	Observer Observer
}

// OperationSource identifies where a provider operation was served.
// API is an attempt made through providers/httpx; LocalDB is one adapter-level
// local reader operation, not an individual SQL statement.
type OperationSource string

const (
	OperationSourceAPI     OperationSource = "api"
	OperationSourceLocalDB OperationSource = "local_db"
)

// OperationObservation is a completed provider operation. Operation must be a
// bounded logical class chosen by adapter code, never a raw URL or query.
type OperationObservation struct {
	Operation string
	Source    OperationSource
	Success   bool
	Duration  time.Duration
}

// Observer receives completed provider operations. Implementations must be
// safe for concurrent calls and must not perform network or database I/O.
type Observer interface{ Observe(OperationObservation) }

// ObserverFactory creates a server-scoped observer and removes its state when
// the server is deleted. It keeps the providers package independent from the
// metrics package.
type ObserverFactory interface {
	ForServer(serverID int64, kind Kind) Observer
	RemoveServer(serverID int64)
}

// ObserveResult records a completed operation with a fixed success/error
// outcome. It is a no-op for a nil observer.
func ObserveResult(observer Observer, operation string, source OperationSource, started time.Time, err error) {
	if observer == nil {
		return
	}
	observer.Observe(OperationObservation{Operation: operation, Source: source, Success: err == nil, Duration: time.Since(started)})
}

// LogValue logs a Config without its credential.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(slog.Int64("server_id", c.ServerID), slog.String("base_url", c.BaseURL), slog.String("credential", "redacted"))
}

// ServerInfo is the identity of a connected server.
type ServerInfo struct {
	ID              string `json:"id"`      // server's own identifier
	Name            string `json:"name"`    // server's friendly name
	Version         string `json:"version"` // product version string
	Product         string `json:"product"` // product name as reported
	OperatingSystem string `json:"operating_system,omitempty"`
}

// Provider is the minimum every adapter implements.
type Provider interface {
	Kind() Kind
	// Info returns authenticated server identity. It doubles as the
	// connection and credential test.
	Info(ctx context.Context) (ServerInfo, error)
	// DetectCapabilities probes what this server instance supports.
	DetectCapabilities(ctx context.Context) (Capabilities, error)
	// Sessions returns sessions that currently have media loaded (playing or
	// paused). Idle sessions are omitted.
	Sessions(ctx context.Context) ([]Session, error)
}

// SessionController can act on live sessions.
type SessionController interface {
	StopPlayback(ctx context.Context, sessionID string) error
	SendMessage(ctx context.Context, sessionID, header, text string, timeout time.Duration) error
}

// UserLister lists the server's user accounts.
type UserLister interface {
	Users(ctx context.Context) ([]User, error)
}

// UserEmailer reports the email addresses of the server's accounts by account
// id. Accounts without one are left out. It is only called after an
// administrator turned it on (docs/users.md), and may ask the vendor's account
// service instead of the server.
type UserEmailer interface {
	UserEmails(ctx context.Context) (map[string]string, error)
}

// UserManager can enable or disable a server user account.
type UserManager interface {
	SetUserDisabled(ctx context.Context, userID string, disabled bool) error
}

// DeviceLister lists devices known to the server.
type DeviceLister interface {
	Devices(ctx context.Context) ([]Device, error)
}

// LibraryLister lists libraries and their sizes.
type LibraryLister interface {
	Libraries(ctx context.Context) ([]Library, error)
}

// RecentlyAddedLister returns the newest items.
type RecentlyAddedLister interface {
	RecentlyAdded(ctx context.Context, limit int) ([]MediaItem, error)
}

// LibraryItemLister pages through the items of one library. It feeds
// per-item library tracking (internal/library), which reads every page of
// every library on a schedule and records additions and removals.
//
// Contract for implementers (Jellyfin, Emby and Silo implement it; see
// docs/library.md for how a new adapter is added):
//
//   - LibraryItems returns one page. The caller passes Next from the previous
//     page as Cursor until Next is empty. Cursors are opaque to the caller and
//     may encode anything the adapter needs (an offset, the server's own
//     cursor, the item types to list). A cursor is only ever used with the
//     same LibraryID and adapter version that produced it; the caller stores
//     it to resume an interrupted sync, so it must stay short (a few hundred
//     bytes) and must not contain secrets.
//   - LibraryID is a Library.ID from LibraryLister. An empty LibraryID asks
//     for the items of every library at once; adapters that cannot do that
//     return an ErrUnsupported error.
//   - Limit is a page size hint (the caller uses 50-200). Adapters may return
//     fewer items, including an empty page with a non-empty Next.
//   - List playable items (movies, episodes, tracks, audiobooks, videos) and
//     the series that episodes belong to (Type ItemSeries) so that series
//     genres and cast can be attributed to episode plays. Do not list
//     seasons, albums, folders, collections or virtual (missing) items.
//   - Every field of LibraryItem other than ID and Type is optional. Leave a
//     field empty or nil when the server does not report it; never guess.
//   - The order must be stable while the library does not change. Offset
//     paging over a changing library may skip or repeat items; the caller
//     de-duplicates by ID and only treats an item as removed after it has
//     been missing from two complete syncs, so a skipped item is harmless.
type LibraryItemLister interface {
	LibraryItems(ctx context.Context, req LibraryItemsRequest) (LibraryItemsPage, error)
}

// LibraryItemsRequest asks for one page of a library.
type LibraryItemsRequest struct {
	LibraryID string
	Cursor    string // "" for the first page
	Limit     int
	// ChangedSince, when not zero, limits the listing to items the server
	// added or changed at or after that time. Only adapters that implement
	// IncrementalItemLister honour it; the caller never sets it for others.
	// The listing is still paged with Cursor and ends when Next is empty.
	ChangedSince time.Time
}

// IncrementalItemLister is implemented by adapters whose LibraryItems can
// honour LibraryItemsRequest.ChangedSince. It lets the library sync fetch only
// what changed between full passes. Removals are never visible this way, so a
// full pass is still needed to notice them.
type IncrementalItemLister interface {
	// SupportsChangedSince reports whether this server instance can filter by
	// change time right now (for example it is false when the adapter reads a
	// source that has no usable timestamp).
	SupportsChangedSince() bool
}

// ItemPresenceChecker is implemented by adapters that can look up many item
// ids at once in the server's own database. It lets the library sync notice
// deletions between complete passes.
type ItemPresenceChecker interface {
	// SupportsPresence reports whether this server instance can do so.
	SupportsPresence() bool
	// PresentItems returns those of ids that LibraryItems would still list. An
	// error means nothing is known; it must never be reported as absence, and
	// there is no fallback to another source.
	PresentItems(ctx context.Context, ids []string) (map[string]bool, error)
}

// LibraryItemsPage is one page of library items.
type LibraryItemsPage struct {
	Items []LibraryItem
	// Next is the cursor of the following page; "" when this was the last.
	Next string
	// Total is the number of items in the whole listing when the server
	// reports it (nil otherwise). It is used for progress only.
	Total *int64
}

// ProviderIDs are external metadata ids, used to find duplicate candidates.
// Values are kept as the server reports them (IMDb "tt..." ids, numeric
// TMDb and TVDB ids as strings).
type ProviderIDs struct {
	IMDb string `json:"imdb,omitempty"`
	TMDb string `json:"tmdb,omitempty"`
	TVDb string `json:"tvdb,omitempty"`
}

// LibraryItem is one item of a library with the metadata library analytics
// use. Zero values and nil pointers mean "not reported".
type LibraryItem struct {
	ID   string   `json:"id"`
	Type ItemType `json:"type"`
	// LibraryID is the library the item was listed in. Adapters set it when
	// the request had no LibraryID; otherwise the caller uses the request's.
	LibraryID string `json:"library_id,omitempty"`
	Title     string `json:"title"`
	// ParentID and ParentTitle are the series of an episode or the album of
	// a track.
	ParentID      string    `json:"parent_id,omitempty"`
	ParentTitle   string    `json:"parent_title,omitempty"`
	SeasonNumber  *int      `json:"season_number,omitempty"`
	EpisodeNumber *int      `json:"episode_number,omitempty"`
	Year          *int      `json:"year,omitempty"`
	AddedAt       time.Time `json:"added_at,omitzero"` // when the server added the item
	RuntimeMS     int64     `json:"runtime_ms,omitempty"`
	Container     string    `json:"container,omitempty"`
	VideoCodec    string    `json:"video_codec,omitempty"`
	Width         int       `json:"width,omitempty"`
	Height        int       `json:"height,omitempty"`
	HDR           string    `json:"hdr,omitempty"` // SDR, HDR10, HDR10+, HLG, DOVI or the server's raw value
	// AudioCodecs lists the distinct codecs of the item's audio streams.
	AudioCodecs []string `json:"audio_codecs,omitempty"`
	Bitrate     int64    `json:"bitrate,omitempty"` // bits per second, the whole file
	SizeBytes   *int64   `json:"size_bytes,omitempty"`
	Genres      []string `json:"genres,omitempty"`
	// Actors are cast names in credit order, at most a few dozen.
	Actors      []string    `json:"actors,omitempty"`
	ProviderIDs ProviderIDs `json:"provider_ids"`
}

// ImageFetcher streams artwork so the browser never needs server credentials.
type ImageFetcher interface {
	// Image returns the image body and content type. kind is "primary",
	// "backdrop", "thumb" or "logo" (the title as a transparent image).
	// maxWidth bounds the size.
	Image(ctx context.Context, itemID, kind string, maxWidth int) (io.ReadCloser, string, error)
}

// ScheduledTaskLister lists server maintenance tasks. It is only called when
// someone opens them.
type ScheduledTaskLister interface {
	ScheduledTasks(ctx context.Context) ([]ScheduledTask, error)
}

// ActivityLogReader reads the server's own activity log, newest entry first.
// It is only called when someone opens the log.
type ActivityLogReader interface {
	// ActivityLog returns one page. cursor is "" for the first page and the
	// previous page's Next after that.
	ActivityLog(ctx context.Context, cursor string, limit int) (ActivityLogPage, error)
}

// EventStreamer delivers push events. Stream blocks until ctx is cancelled or
// the connection fails; callers reconnect with backoff. A nil error return
// with a live ctx means the server closed the stream normally.
type EventStreamer interface {
	Stream(ctx context.Context, emit func(Event)) error
}

// SessionCache is implemented by event streamers whose events describe single
// sessions. The provider applies them to the list its last Sessions call
// returned, so following playback does not need a request per event.
type SessionCache interface {
	// CachedSessions returns the current list. ok is false before the first
	// successful Sessions call. Sessions without news keep their PositionAt.
	CachedSessions() (list []Session, ok bool)
	// PushesPositions reports whether events carry playback positions. When
	// they do not, the list still has to be fetched to see progress.
	PushesPositions() bool
}

// HistoryImporter reads historical plays stored by the server itself or a
// server plugin (for example Playback Reporting). Rows that cannot be
// interpreted are reported through opts.RowError and skipped; emit errors
// and transport failures stop the read.
type HistoryImporter interface {
	ImportHistory(ctx context.Context, opts HistoryImportOptions, emit func(HistoricalPlay) error) error
}

// HistoryImportOptions controls a server-side history read.
type HistoryImportOptions struct {
	// Since limits the read to plays that started at or after it. Zero reads
	// everything the server has.
	Since time.Time
	// Location is the media server host's time zone. Some sources (Playback
	// Reporting) store local times without an offset. Nil means UTC.
	Location *time.Location
	// RowError receives rows that were skipped, with the reason. May be nil.
	RowError func(row string, err error)
}

// ---------------------------------------------------------------- model

// PlayState is the playback state reported by the server.
type PlayState string

const (
	StatePlaying PlayState = "playing"
	StatePaused  PlayState = "paused"
	StateUnknown PlayState = "unknown"
)

// PlayMethod is how media reaches the client.
type PlayMethod string

const (
	MethodDirectPlay   PlayMethod = "direct_play"   // file sent as-is
	MethodDirectStream PlayMethod = "direct_stream" // remuxed/copied streams, no re-encode of video
	MethodTranscode    PlayMethod = "transcode"     // at least one stream re-encoded
	MethodUnknown      PlayMethod = "unknown"
)

// ItemType is a normalized media type.
type ItemType string

const (
	ItemMovie     ItemType = "movie"
	ItemEpisode   ItemType = "episode"
	ItemTrack     ItemType = "track"
	ItemAudiobook ItemType = "audiobook"
	ItemVideo     ItemType = "video"
	ItemLiveTV    ItemType = "livetv"
	ItemOther     ItemType = "other"
	// ItemSeries is only used by LibraryItemLister: the series episodes
	// belong to. It is never played and never appears in sessions.
	ItemSeries ItemType = "series"
)

// MediaItem is a normalized library item.
type MediaItem struct {
	ID            string   `json:"id"`
	Type          ItemType `json:"type"`
	Title         string   `json:"title"`
	SeriesTitle   string   `json:"series_title,omitempty"`
	SeasonNumber  *int     `json:"season_number,omitempty"`
	EpisodeNumber *int     `json:"episode_number,omitempty"`
	Year          *int     `json:"year,omitempty"`
	DurationMS    int64    `json:"duration_ms,omitempty"` // 0 = unknown
	LibraryID     string   `json:"library_id,omitempty"`
	// ImageItemID is the item whose artwork best represents this item
	// (for an episode, often the series). Empty when no artwork.
	ImageItemID string    `json:"image_item_id,omitempty"`
	AddedAt     time.Time `json:"added_at,omitzero"`
}

// StreamInfo describes the media as stored (source) or as delivered (output).
// Zero values mean unknown.
type StreamInfo struct {
	Container     string  `json:"container,omitempty"`
	VideoCodec    string  `json:"video_codec,omitempty"`
	AudioCodec    string  `json:"audio_codec,omitempty"`
	Width         int     `json:"width,omitempty"`
	Height        int     `json:"height,omitempty"`
	Bitrate       int64   `json:"bitrate,omitempty"` // bits per second
	Framerate     float64 `json:"framerate,omitempty"`
	HDR           string  `json:"hdr,omitempty"` // "", SDR, HDR10, HDR10+, HLG, DOVI, ...
	AudioChannels int     `json:"audio_channels,omitempty"`
	SubtitleCodec string  `json:"subtitle_codec,omitempty"`
}

// TranscodeInfo is present only when the server reports transcoding details.
type TranscodeInfo struct {
	VideoDecision string   `json:"video_decision,omitempty"` // direct, copy, transcode
	AudioDecision string   `json:"audio_decision,omitempty"`
	Reasons       []string `json:"reasons,omitempty"`  // provider reason codes, unmodified
	HWAccel       string   `json:"hw_accel,omitempty"` // e.g. vaapi, qsv, nvenc; "" = none/unknown
	// Framerate is the transcoder's output rate in frames per second.
	Framerate *float64 `json:"framerate,omitempty"`
	// Speed is Framerate divided by the source framerate (1.0 = realtime).
	// Nil when it cannot be computed honestly.
	Speed    *float64 `json:"speed,omitempty"`
	Progress *float64 `json:"progress,omitempty"` // percent of the item transcoded
	CPUUsage *float64 `json:"cpu_usage,omitempty"`
}

// Session is one active playback session.
type Session struct {
	ID       string `json:"id"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	// ProfileName is the profile inside the account, on servers that have
	// them (Silo).
	ProfileName   string    `json:"profile_name,omitempty"`
	DeviceID      string    `json:"device_id"`
	DeviceName    string    `json:"device_name"`
	Client        string    `json:"client"`
	ClientVersion string    `json:"client_version,omitempty"`
	RemoteAddress string    `json:"remote_address,omitempty"`
	IsRemote      *bool     `json:"is_remote,omitempty"`
	LastActivity  time.Time `json:"last_activity,omitzero"`
	Item          MediaItem `json:"item"`
	State         PlayState `json:"state"`
	PositionMS    int64     `json:"position_ms"`
	// PositionAt is when the server last received a position report from the
	// client, if the server says so. Adapters must report the position as the
	// server has it and never extrapolate; the history engine uses this
	// timestamp to avoid counting repeated reports as stalls.
	PositionAt time.Time  `json:"position_at,omitzero"`
	Method     PlayMethod `json:"method"`
	Source     StreamInfo `json:"source"`
	// Output is set when the server reports what is being delivered.
	Output *StreamInfo `json:"output,omitempty"`
	// OutputLastReported marks output retained from the same paused Emby play
	// after Emby omitted TranscodingInfo. It is not fresh pipeline telemetry.
	OutputLastReported bool           `json:"output_last_reported,omitempty"`
	Transcode          *TranscodeInfo `json:"transcode,omitempty"`
	SubtitleBurnIn     *bool          `json:"subtitle_burn_in,omitempty"`
	// Release is ReleaseTags of the file being played, when the server
	// reports its name.
	Release string `json:"release,omitempty"`
}

// User is a media server account.
type User struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	IsAdmin      bool      `json:"is_admin"`
	IsDisabled   bool      `json:"is_disabled"`
	LastActivity time.Time `json:"last_activity,omitzero"`
	LastLogin    time.Time `json:"last_login,omitzero"`
}

// Device is a client device known to the server.
type Device struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Client       string    `json:"client"`
	AppVersion   string    `json:"app_version,omitempty"`
	LastUserID   string    `json:"last_user_id,omitempty"`
	LastUserName string    `json:"last_user_name,omitempty"`
	LastActivity time.Time `json:"last_activity,omitzero"`
}

// Library is a top-level media library.
type Library struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is movies, tvshows, music, books, mixed or other.
	Kind      string `json:"kind"`
	ItemCount *int64 `json:"item_count,omitempty"` // nil = unknown
}

// ScheduledTask is a server maintenance task.
type ScheduledTask struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Category    string    `json:"category,omitempty"`
	State       string    `json:"state"` // idle, running, cancelling, or "" when the server does not say
	Progress    *float64  `json:"progress,omitempty"`
	Schedule    string    `json:"schedule,omitempty"`    // in words, in the server's time zone
	LastStatus  string    `json:"last_status,omitempty"` // completed, failed, cancelled, aborted
	LastError   string    `json:"last_error,omitempty"`
	LastStarted time.Time `json:"last_started,omitzero"`
	LastEnded   time.Time `json:"last_ended,omitzero"`
	NextRun     time.Time `json:"next_run,omitzero"`
}

// ActivityEntry is one line of a server's activity log.
type ActivityEntry struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Severity string    `json:"severity"` // info, warning, error
	Type     string    `json:"type,omitempty"`
	Title    string    `json:"title"`
	Detail   string    `json:"detail,omitempty"`
	UserID   string    `json:"user_id,omitempty"` // the server's id of the user it is about
	Address  string    `json:"address,omitempty"` // client IP, when the server reports it on its own
}

// ActivityLogPage is one page of an activity log. Next is "" on the last page.
type ActivityLogPage struct {
	Entries []ActivityEntry
	Next    string
}

// EventKind classifies push events.
type EventKind string

const (
	EventSessionsChanged    EventKind = "sessions_changed"
	EventPlaybackStarted    EventKind = "playback_started"
	EventPlaybackStopped    EventKind = "playback_stopped"
	EventLibraryChanged     EventKind = "library_changed"
	EventServerRestarting   EventKind = "server_restarting"
	EventServerShuttingDown EventKind = "server_shutting_down"
	EventConnected          EventKind = "connected"
)

// Event is a push notification from the server. When Complete is true,
// Sessions is the server's full current session list (possibly empty) and the
// consumer can use it without polling; otherwise the consumer should poll.
type Event struct {
	Kind     EventKind
	Sessions []Session
	Complete bool
	// Cached means the event was applied to the provider's own copy of the
	// session list: read it with SessionCache instead of asking the server.
	Cached bool
	At     time.Time
}

// HistoricalPlay is one play read from an external store for import. Every
// optional field stays empty or nil when the source did not record it;
// importers must never fill gaps with guesses.
type HistoricalPlay struct {
	// Key is a stable dedupe key, unique within the source kind (for example
	// "pr:<DateCreated>|<UserId>|<ItemId>" for Playback Reporting).
	Key string `json:"key"`
	// SourceID is the row's own identifier in the source, kept as provenance.
	SourceID string `json:"source_id,omitempty"`
	// Source names where the row came from, e.g. "jellyfin-playback-reporting".
	Source string `json:"source"`
	// ServerKey and ServerName identify the source's media server when a
	// source can span several servers (exports, backups).
	ServerKey  string `json:"server_key,omitempty"`
	ServerName string `json:"server_name,omitempty"`

	UserID        string    `json:"user_id,omitempty"` // the media server's user id
	UserName      string    `json:"user_name,omitempty"`
	Item          MediaItem `json:"item"`
	Client        string    `json:"client,omitempty"`
	ClientVersion string    `json:"client_version,omitempty"`
	DeviceID      string    `json:"device_id,omitempty"`
	DeviceName    string    `json:"device_name,omitempty"`
	RemoteAddress string    `json:"remote_address,omitempty"`

	Method      PlayMethod     `json:"method"` // MethodUnknown when not recorded
	Transcode   *TranscodeInfo `json:"transcode,omitempty"`
	SourceMedia *StreamInfo    `json:"source_media,omitempty"`
	Output      *StreamInfo    `json:"output,omitempty"`

	StartedAt time.Time `json:"started_at"`
	// StartApprox is set when StartedAt is not the recorded start: derived
	// from other fields, or recorded some seconds after playback began.
	StartApprox bool `json:"start_approx,omitempty"`
	// StoppedAt is zero when the source did not record (and Waywatch cannot
	// derive) when playback ended.
	StoppedAt   time.Time `json:"stopped_at,omitzero"`
	StopDerived bool      `json:"stop_derived,omitempty"`
	// WatchedMS is the played time, excluding pauses, as recorded.
	WatchedMS int64 `json:"watched_ms"`
	// WatchedApprox is set when WatchedMS was derived rather than measured.
	WatchedApprox bool   `json:"watched_approx,omitempty"`
	PausedMS      *int64 `json:"paused_ms,omitempty"`
	// EndPositionMS is the playback position when the play ended.
	EndPositionMS *int64 `json:"end_position_ms,omitempty"`
	// Completed is the source's own "watched to the end" verdict.
	Completed *bool `json:"completed,omitempty"`
	// CompletionPct and Outcome are only set by sources that recorded them
	// (Waywatch's own export).
	CompletionPct *float64 `json:"completion_pct,omitempty"`
	Outcome       string   `json:"outcome,omitempty"`
	// Extra holds source fields that have no column, kept as provenance.
	Extra map[string]string `json:"extra,omitempty"`
}

// ---------------------------------------------------------------- errors

// ErrorKind classifies adapter failures for troubleshooting output.
type ErrorKind string

const (
	ErrUnreachable  ErrorKind = "unreachable"   // DNS, TCP, TLS, timeout
	ErrTLS          ErrorKind = "tls"           // certificate problems
	ErrUnauthorized ErrorKind = "unauthorized"  // 401/403
	ErrNotFound     ErrorKind = "not_found"     // wrong URL/base path
	ErrWrongServer  ErrorKind = "wrong_product" // reachable, but not this provider
	ErrRateLimited  ErrorKind = "rate_limited"  // 429
	ErrServer       ErrorKind = "server_error"  // 5xx
	ErrProtocol     ErrorKind = "protocol"      // unexpected response shape
	ErrUnsupported  ErrorKind = "unsupported"   // feature not available on this server
	ErrBlocked      ErrorKind = "blocked"       // refused by Waywatch's network policy
)

// Error is a classified adapter error with an actionable hint.
type Error struct {
	Kind       ErrorKind
	Op         string // e.g. "GET /Sessions"
	StatusCode int
	Hint       string
	Err        error
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	s := string(e.Kind)
	if e.Op != "" {
		s = e.Op + ": " + s
	}
	if e.StatusCode != 0 {
		s += fmt.Sprintf(" (HTTP %d)", e.StatusCode)
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the ErrorKind of err, or "" if it is not an *Error.
func KindOf(err error) ErrorKind {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Kind
	}
	return ""
}

// Unsupported builds an ErrUnsupported error.
func Unsupported(op string) error {
	return &Error{Kind: ErrUnsupported, Op: op, Hint: "This server does not support this operation."}
}
