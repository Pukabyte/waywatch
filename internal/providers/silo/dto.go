package silo

import "time"

// Wire types for the parts of Silo's /api/v2 JSON that Waywatch reads. Only
// fields the adapter uses are declared; decoding ignores the rest so that
// additive pre-1.0 contract changes do not break the adapter.

type pageInfo struct {
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type systemInfo struct {
	ServerVersion  string `json:"server_version"`
	APIMajor       int    `json:"api_major"`
	ContractDigest string `json:"contract_digest"`
	Links          struct {
		OpenAPI string `json:"openapi"`
	} `json:"links"`
}

type serverIdentity struct {
	ServerID string `json:"server_id"`
}

type healthStatus struct {
	ServerName string `json:"server_name,omitempty"`
}

type sessionSubtitle struct {
	Codec    *string `json:"codec"`
	Format   *string `json:"format"`
	Delivery string  `json:"delivery"`
}

type playbackSession struct {
	SessionID           string           `json:"session_id"`
	UserID              string           `json:"user_id"`
	Username            string           `json:"username"`
	ProfileName         string           `json:"profile_name,omitempty"`
	MediaFileID         string           `json:"media_file_id"`
	MediaItemID         string           `json:"media_item_id,omitempty"`
	MediaTitle          string           `json:"media_title"`
	MediaType           string           `json:"media_type"`
	SeriesTitle         string           `json:"series_title,omitempty"`
	SeasonNumber        *int             `json:"season_number,omitempty"`
	EpisodeNumber       *int             `json:"episode_number,omitempty"`
	PlayMethod          string           `json:"play_method"`
	EffectivePlayMethod string           `json:"effective_play_method,omitempty"`
	VideoDecision       string           `json:"video_decision,omitempty"`
	AudioDecision       string           `json:"audio_decision,omitempty"`
	FileDuration        *float64         `json:"file_duration"` // seconds
	UpdatedAt           time.Time        `json:"updated_at"`
	PositionSeconds     float64          `json:"position_seconds"`
	PositionUpdatedAt   *time.Time       `json:"position_updated_at,omitempty"`
	IsPaused            bool             `json:"is_paused"`
	ClientIP            string           `json:"client_ip,omitempty"`
	StreamLocation      string           `json:"stream_location"`
	ClientName          string           `json:"client_name,omitempty"`
	ClientVersion       string           `json:"client_version,omitempty"`
	ClientLabel         string           `json:"client_label,omitempty"`
	DeviceID            string           `json:"device_id,omitempty"`
	DevicePlatform      string           `json:"device_platform,omitempty"`
	IsJellyfinClient    bool             `json:"is_jellyfin_client,omitempty"`
	TranscodeAudio      bool             `json:"transcode_audio"`
	StreamBitrateKbps   *int64           `json:"stream_bitrate_kbps"`
	TargetBitrateKbps   *int64           `json:"target_bitrate_kbps"`
	SourceBitrateKbps   *int64           `json:"source_bitrate_kbps"`
	TargetResolution    string           `json:"target_resolution,omitempty"`
	TargetVideoCodec    string           `json:"target_video_codec,omitempty"`
	TargetAudioCodec    string           `json:"target_audio_codec,omitempty"`
	TargetAudioChannels *int             `json:"target_audio_channels,omitempty"`
	TranscodeHWAccel    string           `json:"transcode_hw_accel,omitempty"`
	ToneMapMode         string           `json:"tone_map_mode,omitempty"`
	OutputContainer     string           `json:"output_container,omitempty"`
	SourceContainer     string           `json:"source_container,omitempty"`
	SourceVideoCodec    string           `json:"source_video_codec,omitempty"`
	SourceResolution    string           `json:"source_video_resolution,omitempty"`
	SourceVideoHeight   *int             `json:"source_video_height,omitempty"`
	SourceAudioCodec    string           `json:"source_audio_codec,omitempty"`
	SourceAudioChannels *int             `json:"source_audio_channels"`
	AdaptationReasons   []string         `json:"adaptation_reasons,omitempty"`
	Subtitle            *sessionSubtitle `json:"subtitle"`
	LifecycleSeq        int64            `json:"lifecycle_seq"`
}

// lifecycleEvent is the data of a session.* event. Session is the full row on
// start, pause and resume; a stop carries none.
type lifecycleEvent struct {
	SessionID string           `json:"session_id"`
	Seq       int64            `json:"seq"`
	State     string           `json:"state"`
	Session   *playbackSession `json:"session"`
}

type sessionCollection struct {
	Items []playbackSession `json:"items"`
	Page  *pageInfo         `json:"page,omitempty"`
}

type sessionCapabilities struct {
	Allowed          bool `json:"allowed"`
	Available        bool `json:"available"`
	LifecycleEvents  bool `json:"lifecycle_events"`
	TranscodeHWAccel bool `json:"transcode_hw_accel"`
}

type commandCapabilities struct {
	Allowed   bool     `json:"allowed"`
	Available bool     `json:"available"`
	Actions   []string `json:"actions"`
}

type eventsCapabilities struct {
	Allowed  bool     `json:"allowed"`
	Channels []string `json:"channels"`
}

// commandBody is the request body of the sequenced session commands
// (stop, pause, resume, message).
type commandBody struct {
	CommandID string `json:"command_id"`
	Sequence  int64  `json:"sequence"`
	Message   string `json:"message,omitempty"`
	Title     string `json:"title,omitempty"`
}

type adminUser struct {
	ID           string     `json:"id"`
	Username     string     `json:"username"`
	Role         string     `json:"role"`
	Enabled      bool       `json:"enabled"`
	LastActiveAt *time.Time `json:"last_active_at"`
}

type userCollection struct {
	Items []adminUser `json:"items"`
	Page  *pageInfo   `json:"page,omitempty"`
}

type adminDevice struct {
	DeviceID       string     `json:"device_id"`
	DeviceName     string     `json:"device_name"`
	DevicePlatform string     `json:"device_platform"`
	UserID         string     `json:"user_id"`
	Username       string     `json:"username"`
	LastUpdated    *time.Time `json:"last_updated"`
}

type deviceCollection struct {
	Items []adminDevice `json:"items"`
	Page  *pageInfo     `json:"page,omitempty"`
}

type library struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type libraryCollection struct {
	Items []library `json:"items"`
	Page  *pageInfo `json:"page,omitempty"`
}

type catalogItem struct {
	ContentID     string    `json:"content_id"`
	Type          string    `json:"type"`
	Title         string    `json:"title"`
	Year          *int      `json:"year,omitempty"`
	AddedAt       time.Time `json:"added_at"`
	LibraryIDs    []string  `json:"library_ids"`
	SeriesTitle   string    `json:"series_title,omitempty"`
	SeasonNumber  *int      `json:"season_number,omitempty"`
	EpisodeNumber *int      `json:"episode_number,omitempty"`
	PosterURL     string    `json:"poster_url,omitempty"`
}

type catalogCollection struct {
	Items []catalogItem `json:"items"`
	Page  *pageInfo     `json:"page,omitempty"`
}

// itemArtwork is the part of a catalog item's detail that names its artwork.
type itemArtwork struct {
	BackdropURL       string `json:"backdrop_url"`
	SeriesBackdropURL string `json:"series_backdrop_url"` // episodes
	LogoURL           string `json:"logo_url"`
}

type profileCollection struct {
	Items []struct {
		ID        string `json:"id"`
		IsPrimary bool   `json:"is_primary"`
	} `json:"items"`
}

type taskExecution struct {
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
	Status      string    `json:"status"`
	Error       string    `json:"error_message,omitempty"`
}

type taskTrigger struct {
	Type       string `json:"type"` // interval, daily, weekly, startup
	IntervalMS int64  `json:"interval_ms,omitempty"`
	TimeOfDay  string `json:"time_of_day,omitempty"`
	DayOfWeek  int    `json:"day_of_week,omitempty"` // 0 is Sunday
}

type adminTask struct {
	Key           string         `json:"key"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Category      string         `json:"category"`
	State         string         `json:"state"`
	Progress      float64        `json:"progress"` // percent
	StartedAt     *time.Time     `json:"started_at,omitempty"`
	NextRunAt     *time.Time     `json:"next_run_at,omitempty"`
	Triggers      []taskTrigger  `json:"triggers"`
	LastExecution *taskExecution `json:"last_execution,omitempty"`
}

type taskCollection struct {
	Items []adminTask `json:"items"`
	Page  *pageInfo   `json:"page,omitempty"`
}

type auditEntry struct {
	ID          string    `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	Action      string    `json:"action"`
	Method      string    `json:"method"`
	Path        string    `json:"path"`
	PathPattern string    `json:"path_pattern"`
	StatusCode  int       `json:"status_code"`
	TargetType  string    `json:"target_type"`
	TargetID    string    `json:"target_id"`
	UserID      string    `json:"user_id"`
	ClientIP    string    `json:"client_ip"`
	Changes     []struct {
		Field string `json:"field"` // the values are not read: they can be private
	} `json:"changes"`
}

type auditCollection struct {
	Items []auditEntry `json:"items"`
	Page  *pageInfo    `json:"page,omitempty"`
}

type wsTicket struct {
	Ticket               string `json:"ticket"`
	ExpiresIn            int    `json:"expires_in"`
	MaxConnectionSeconds int    `json:"max_connection_seconds"`
	Protocol             string `json:"protocol"`
}
