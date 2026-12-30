package emby

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Wire types for the subset of the Emby API the adapter reads. Field names are
// PascalCase to match Emby's JSON exactly. Every field is optional: whether
// Emby omits nulls or sends them is unverified, so pointers are used wherever
// "absent" must be told apart from zero.

// embyTime decodes Emby's ISO 8601 timestamps (7 fractional digits, Z suffix)
// and tolerates null, empty strings, zone-less values (taken as UTC) and
// unparseable values (zero time) so one odd date never fails a whole response.
type embyTime struct{ time.Time }

func (t *embyTime) UnmarshalJSON(b []byte) error {
	t.Time = time.Time{}
	if bytes.Equal(b, []byte("null")) {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil || s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.9999999", "2006-01-02T15:04:05"} {
		if v, err := time.Parse(layout, s); err == nil {
			if v.Year() <= 1 { // .NET DateTime.MinValue means "never"
				return nil
			}
			t.Time = v.UTC()
			return nil
		}
	}
	return nil
}

type publicSystemInfo struct {
	ServerName string `json:"ServerName"`
	Version    string `json:"Version"`
	ID         string `json:"Id"`
}

type systemInfo struct {
	ServerName                 string  `json:"ServerName"`
	Version                    string  `json:"Version"`
	ID                         string  `json:"Id"`
	OperatingSystem            string  `json:"OperatingSystem"`
	OperatingSystemDisplayName string  `json:"OperatingSystemDisplayName"`
	HardwareAccelerationReqPrm *bool   `json:"HardwareAccelerationRequiresPremiere"`
	ProductName                *string `json:"ProductName"` // never sent by Emby; Jellyfin sends it
}

type sessionInfo struct {
	ID                 string           `json:"Id"`
	UserID             string           `json:"UserId"`
	UserName           string           `json:"UserName"`
	Client             string           `json:"Client"`
	ApplicationVersion string           `json:"ApplicationVersion"`
	DeviceName         string           `json:"DeviceName"`
	DeviceID           string           `json:"DeviceId"`
	RemoteEndPoint     string           `json:"RemoteEndPoint"`
	LastActivityDate   embyTime         `json:"LastActivityDate"`
	NowPlayingItem     *baseItem        `json:"NowPlayingItem"`
	PlayState          playState        `json:"PlayState"`
	TranscodingInfo    *transcodingInfo `json:"TranscodingInfo"`
}

type playState struct {
	PositionTicks       int64        `json:"PositionTicks"`
	IsPaused            bool         `json:"IsPaused"`
	AudioStreamIndex    *int         `json:"AudioStreamIndex"`
	SubtitleStreamIndex *int         `json:"SubtitleStreamIndex"`
	MediaSourceID       string       `json:"MediaSourceId"`
	MediaSource         *mediaSource `json:"MediaSource"` // 4.9.1.90+
	PlayMethod          string       `json:"PlayMethod"`
}

type mediaSource struct {
	ID           string        `json:"Id"`
	Container    string        `json:"Container"`
	Path         string        `json:"Path"`
	Bitrate      int64         `json:"Bitrate"`
	RunTimeTicks int64         `json:"RunTimeTicks"`
	MediaStreams []mediaStream `json:"MediaStreams"`
}

type baseItem struct {
	ID                    string            `json:"Id"`
	Name                  string            `json:"Name"`
	Type                  string            `json:"Type"`
	SeriesName            string            `json:"SeriesName"`
	SeriesID              string            `json:"SeriesId"`
	SeriesPrimaryImageTag string            `json:"SeriesPrimaryImageTag"`
	AlbumID               string            `json:"AlbumId"`
	AlbumPrimaryImageTag  string            `json:"AlbumPrimaryImageTag"`
	PrimaryImageItemID    string            `json:"PrimaryImageItemId"`
	IndexNumber           *int              `json:"IndexNumber"`
	ParentIndexNumber     *int              `json:"ParentIndexNumber"`
	ProductionYear        *int              `json:"ProductionYear"`
	RunTimeTicks          int64             `json:"RunTimeTicks"`
	Container             string            `json:"Container"`
	Path                  string            `json:"Path"`
	Bitrate               int64             `json:"Bitrate"`
	Width                 int               `json:"Width"`
	Height                int               `json:"Height"`
	ImageTags             map[string]string `json:"ImageTags"`
	DateCreated           embyTime          `json:"DateCreated"`
	MediaStreams          []mediaStream     `json:"MediaStreams"`
	MediaSources          []mediaSource     `json:"MediaSources"`
}

type mediaStream struct {
	Type              string  `json:"Type"`
	Index             int     `json:"Index"`
	Codec             string  `json:"Codec"`
	IsDefault         bool    `json:"IsDefault"`
	Width             int     `json:"Width"`
	Height            int     `json:"Height"`
	BitRate           int64   `json:"BitRate"`
	AverageFrameRate  float64 `json:"AverageFrameRate"`
	RealFrameRate     float64 `json:"RealFrameRate"`
	Channels          int     `json:"Channels"`
	VideoRange        string  `json:"VideoRange"`
	ColorTransfer     string  `json:"ColorTransfer"`
	ExtendedVideoType string  `json:"ExtendedVideoType"` // 4.8.0.80+
}

type transcodingInfo struct {
	AudioCodec                    string     `json:"AudioCodec"`
	VideoCodec                    string     `json:"VideoCodec"`
	Container                     string     `json:"Container"`
	IsVideoDirect                 bool       `json:"IsVideoDirect"`
	IsAudioDirect                 bool       `json:"IsAudioDirect"`
	Bitrate                       int64      `json:"Bitrate"`
	Framerate                     *float64   `json:"Framerate"`
	CompletionPercentage          *float64   `json:"CompletionPercentage"`
	TranscodingPositionTicks      *float64   `json:"TranscodingPositionTicks"` // double, not int64
	TranscodingStartPositionTicks *float64   `json:"TranscodingStartPositionTicks"`
	Width                         int        `json:"Width"`
	Height                        int        `json:"Height"`
	AudioChannels                 int        `json:"AudioChannels"`
	TranscodeReasons              []string   `json:"TranscodeReasons"`
	CurrentCPUUsage               *float64   `json:"CurrentCpuUsage"` // deprecated
	ProcessStatistics             *procStats `json:"ProcessStatistics"`
	VideoDecoderIsHardware        bool       `json:"VideoDecoderIsHardware"`
	VideoEncoderIsHardware        bool       `json:"VideoEncoderIsHardware"`
	VideoDecoderHwAccel           string     `json:"VideoDecoderHwAccel"`
	VideoEncoderHwAccel           string     `json:"VideoEncoderHwAccel"`
	VideoPipelineInfo             []vpStep   `json:"VideoPipelineInfo"`
	SubtitlePipelineInfos         [][]vpStep `json:"SubtitlePipelineInfos"`
}

type procStats struct {
	CurrentCPU *float64 `json:"CurrentCpu"`
}

type vpStep struct {
	StepType string `json:"StepType"`
}

type userQuery struct {
	Items            []userDto `json:"Items"`
	TotalRecordCount int       `json:"TotalRecordCount"`
}

type userDto struct {
	ID               string   `json:"Id"`
	Name             string   `json:"Name"`
	LastLoginDate    embyTime `json:"LastLoginDate"`
	LastActivityDate embyTime `json:"LastActivityDate"`
	Policy           *struct {
		IsAdministrator bool `json:"IsAdministrator"`
		IsDisabled      bool `json:"IsDisabled"`
	} `json:"Policy"`
}

type deviceQuery struct {
	Items []deviceInfo `json:"Items"`
}

// deviceInfo deliberately maps only identification fields. Emby's DeviceInfo
// carries no token today; if a future version adds one it is not decoded.
type deviceInfo struct {
	ID               string   `json:"Id"`
	ReportedDeviceID string   `json:"ReportedDeviceId"`
	Name             string   `json:"Name"`
	AppName          string   `json:"AppName"`
	AppVersion       string   `json:"AppVersion"`
	LastUserID       string   `json:"LastUserId"`
	LastUserName     string   `json:"LastUserName"`
	DateLastActivity embyTime `json:"DateLastActivity"`
}

type virtualFolderQuery struct {
	Items []virtualFolder `json:"Items"`
}

type virtualFolder struct {
	Name           string   `json:"Name"`
	CollectionType string   `json:"CollectionType"`
	ItemID         string   `json:"ItemId"`
	ID             string   `json:"Id"`
	Locations      []string `json:"Locations"`
}

type itemQuery struct {
	Items            []baseItem `json:"Items"`
	TotalRecordCount *int64     `json:"TotalRecordCount"`
}

type taskInfo struct {
	ID                        string   `json:"Id"`
	Name                      string   `json:"Name"`
	Description               string   `json:"Description"`
	Category                  string   `json:"Category"`
	State                     string   `json:"State"`
	CurrentProgressPercentage *float64 `json:"CurrentProgressPercentage"`
	LastExecutionResult       *struct {
		StartTimeUtc embyTime `json:"StartTimeUtc"`
		EndTimeUtc   embyTime `json:"EndTimeUtc"`
		Status       string   `json:"Status"`
		ErrorMessage string   `json:"ErrorMessage"`
	} `json:"LastExecutionResult"`
	Triggers []providers.MediaBrowserTrigger `json:"Triggers"`
}

type activityLogQuery struct {
	Items []struct {
		ID            int64    `json:"Id"`
		Name          string   `json:"Name"`
		Overview      string   `json:"Overview"`
		ShortOverview string   `json:"ShortOverview"`
		Type          string   `json:"Type"`
		Date          embyTime `json:"Date"`
		UserID        string   `json:"UserId"`
		Severity      string   `json:"Severity"`
	} `json:"Items"`
	TotalRecordCount int `json:"TotalRecordCount"`
}

// wsMessage is the WebSocket envelope used in both directions.
type wsMessage struct {
	MessageType string          `json:"MessageType"`
	Data        json.RawMessage `json:"Data,omitempty"`
}

// lower is strings.ToLower, named for readability at call sites that
// normalize Emby enum strings.
func lower(s string) string { return strings.ToLower(s) }
