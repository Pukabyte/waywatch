package plex

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// Plex's JSON is loosely typed: the published examples carry the same field
// as a number in one response and a string in another ("id": "1328",
// "allowSync": "1", "hasVoiceActivity": "0"). These types accept both.

// flexInt decodes a JSON number or numeric string; anything else is 0.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	v, ok := number(b)
	if ok && !math.IsNaN(v) && !math.IsInf(v, 0) && math.Abs(v) < 1e18 {
		*f = flexInt(int64(v))
	} else {
		*f = 0
	}
	return nil
}

// flexFloat decodes a JSON number or numeric string.
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	v, ok := number(b)
	if ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
		*f = flexFloat(v)
	} else {
		*f = 0
	}
	return nil
}

// flexBool decodes true/false, 1/0 and "1"/"0"/"true"/"false".
type flexBool bool

func (f *flexBool) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(bytes.TrimSpace(b)), `"`)
	switch strings.ToLower(s) {
	case "true", "1":
		*f = true
	default:
		*f = false
	}
	return nil
}

// flexString decodes a string or a number as text (ids, rating keys).
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexString(n.String())
		return nil
	}
	*f = ""
	return nil
}

func number(b []byte) (float64, bool) {
	s := strings.Trim(string(bytes.TrimSpace(b)), `"`)
	if s == "" || s == "null" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

func itoa(n int) string { return strconv.Itoa(n) }

// ---------------------------------------------------------------- identity

// identityDTO is GET /identity (unauthenticated).
type identityDTO struct {
	MediaContainer struct {
		Claimed           flexBool `json:"claimed"`
		MachineIdentifier string   `json:"machineIdentifier"`
		Version           string   `json:"version"`
	} `json:"MediaContainer"`
}

// rootDTO is GET / (server configuration).
type rootDTO struct {
	MediaContainer struct {
		FriendlyName                  string    `json:"friendlyName"`
		MachineIdentifier             string    `json:"machineIdentifier"`
		Version                       string    `json:"version"`
		Platform                      string    `json:"platform"`
		PlatformVersion               string    `json:"platformVersion"`
		MyPlexSubscription            *flexBool `json:"myPlexSubscription"`
		EventStream                   *flexBool `json:"eventStream"`
		TranscoderActiveVideoSessions flexInt   `json:"transcoderActiveVideoSessions"`
	} `json:"MediaContainer"`
}

// ---------------------------------------------------------------- metadata

type metadataDTO struct {
	RatingKey            flexString `json:"ratingKey"`
	Key                  string     `json:"key"`
	Type                 string     `json:"type"`
	Subtype              string     `json:"subtype"`
	Title                string     `json:"title"`
	ParentTitle          string     `json:"parentTitle"`
	GrandparentTitle     string     `json:"grandparentTitle"`
	ParentRatingKey      flexString `json:"parentRatingKey"`
	GrandparentRatingKey flexString `json:"grandparentRatingKey"`
	Index                *flexInt   `json:"index"`
	ParentIndex          *flexInt   `json:"parentIndex"`
	Year                 *flexInt   `json:"year"`
	Duration             flexInt    `json:"duration"`
	ViewOffset           flexInt    `json:"viewOffset"`
	AddedAt              flexInt    `json:"addedAt"`
	LibrarySectionID     flexString `json:"librarySectionID"`
	Thumb                string     `json:"thumb"`
	Art                  string     `json:"art"`
	ParentThumb          string     `json:"parentThumb"`
	GrandparentThumb     string     `json:"grandparentThumb"`
	GrandparentArt       string     `json:"grandparentArt"`
	Live                 flexBool   `json:"live"`
	SessionKey           flexString `json:"sessionKey"`

	Media            []mediaDTO    `json:"Media"`
	User             *userDTO      `json:"User"`
	Player           *playerDTO    `json:"Player"`
	Session          *sessionDTO   `json:"Session"`
	TranscodeSession *transcodeDTO `json:"TranscodeSession"`

	// History rows (GET /status/sessions/history/all).
	HistoryKey string     `json:"historyKey"`
	ViewedAt   flexInt    `json:"viewedAt"`
	AccountID  flexString `json:"accountID"`
	DeviceID   flexString `json:"deviceID"`

	// Tags on library listings (reference: Metadata.Genre, Role and Guid
	// are arrays of tag objects; Guid ids look like "imdb://tt0088763").
	Genre []tagDTO `json:"Genre"`
	Role  []tagDTO `json:"Role"`
	Guid  []tagDTO `json:"Guid"`
	// Live sessions carry a lowercase scalar "guid" ("plex://movie/…"). Go
	// matches JSON names case-insensitively, so without its own exact-name
	// field it would be decoded into Guid and fail with a type error.
	SessionGUID string `json:"guid"`
}

type tagDTO struct {
	ID  flexString `json:"id"`
	Tag string     `json:"tag"`
}

type mediaDTO struct {
	ID              flexString `json:"id"`
	Container       string     `json:"container"`
	VideoCodec      string     `json:"videoCodec"`
	AudioCodec      string     `json:"audioCodec"`
	AudioChannels   flexInt    `json:"audioChannels"`
	Bitrate         flexInt    `json:"bitrate"` // kbps
	Width           flexInt    `json:"width"`
	Height          flexInt    `json:"height"`
	VideoResolution string     `json:"videoResolution"`
	Selected        *flexBool  `json:"selected"`
	Part            []partDTO  `json:"Part"`
}

type partDTO struct {
	ID        flexString  `json:"id"`
	Container string      `json:"container"`
	Decision  string      `json:"decision"` // directplay, transcode, none
	File      string      `json:"file"`
	Size      flexInt     `json:"size"` // bytes
	Selected  *flexBool   `json:"selected"`
	Stream    []streamDTO `json:"Stream"`
}

type streamDTO struct {
	StreamType flexInt   `json:"streamType"` // 1 video, 2 audio, 3 subtitles, 4 lyrics
	Codec      string    `json:"codec"`
	Bitrate    flexInt   `json:"bitrate"` // kbps
	Width      flexInt   `json:"width"`
	Height     flexInt   `json:"height"`
	FrameRate  flexFloat `json:"frameRate"`
	Channels   flexInt   `json:"channels"`
	ColorTrc   string    `json:"colorTrc"`
	Decision   string    `json:"decision"` // copy, transcode, burn, unavailable, ignore, none
	Location   string    `json:"location"`
	Selected   *flexBool `json:"selected"`
	Default    flexBool  `json:"default"`
}

type userDTO struct {
	ID    flexString `json:"id"`
	Title string     `json:"title"`
}

type playerDTO struct {
	Address             string     `json:"address"`
	MachineIdentifier   string     `json:"machineIdentifier"`
	Model               string     `json:"model"`
	Platform            string     `json:"platform"`
	PlatformVersion     string     `json:"platformVersion"`
	Product             string     `json:"product"`
	RemotePublicAddress string     `json:"remotePublicAddress"`
	State               string     `json:"state"`
	Title               string     `json:"title"`
	Vendor              string     `json:"vendor"`
	Version             string     `json:"version"`
	Local               *flexBool  `json:"local"`
	Relayed             flexBool   `json:"relayed"`
	Secure              flexBool   `json:"secure"`
	UserID              flexString `json:"userID"`
}

type sessionDTO struct {
	ID        string  `json:"id"`
	Bandwidth flexInt `json:"bandwidth"` // kbps
	Location  string  `json:"location"`  // lan, wan
}

// transcodeDTO is a TranscodeSession. Fields up to TranscodeHwFullPipeline
// are documented on the download queue's TranscodeSession; the rest are
// community-documented (python-plexapi) and used only as fallbacks.
type transcodeDTO struct {
	Key                     string     `json:"key"`
	Throttled               flexBool   `json:"throttled"`
	Complete                flexBool   `json:"complete"`
	Progress                *flexFloat `json:"progress"`
	Speed                   *flexFloat `json:"speed"`
	Context                 string     `json:"context"`
	SourceVideoCodec        string     `json:"sourceVideoCodec"`
	SourceAudioCodec        string     `json:"sourceAudioCodec"`
	Protocol                string     `json:"protocol"`
	TranscodeHwRequested    flexBool   `json:"transcodeHwRequested"`
	TranscodeHwFullPipeline flexBool   `json:"transcodeHwFullPipeline"`

	VideoDecision       string  `json:"videoDecision"`
	AudioDecision       string  `json:"audioDecision"`
	SubtitleDecision    string  `json:"subtitleDecision"`
	TranscodeHwDecoding string  `json:"transcodeHwDecoding"`
	TranscodeHwEncoding string  `json:"transcodeHwEncoding"`
	Container           string  `json:"container"`
	VideoCodec          string  `json:"videoCodec"`
	AudioCodec          string  `json:"audioCodec"`
	Width               flexInt `json:"width"`
	Height              flexInt `json:"height"`
	AudioChannels       flexInt `json:"audioChannels"`
}

// metadataContainer is any MediaContainer holding Metadata.
type metadataContainer struct {
	MediaContainer struct {
		Size      flexInt       `json:"size"`
		TotalSize *flexInt      `json:"totalSize"`
		Offset    flexInt       `json:"offset"`
		Metadata  []metadataDTO `json:"Metadata"`
	} `json:"MediaContainer"`
}

// sectionsDTO is GET /library/sections/all.
type sectionsDTO struct {
	MediaContainer struct {
		Directory []struct {
			Key    flexString `json:"key"`
			Type   string     `json:"type"`
			Title  string     `json:"title"`
			Hidden flexBool   `json:"hidden"`
		} `json:"Directory"`
	} `json:"MediaContainer"`
}
