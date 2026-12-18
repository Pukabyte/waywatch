package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

type scenarioOpts struct {
	user, passwordEnv string
	hold              time.Duration
	transcodeBitrate  int
}

func (s *scenarioOpts) register(fs *flag.FlagSet) {
	fs.StringVar(&s.user, "user", "viewer", "ordinary user to play as")
	fs.StringVar(&s.passwordEnv, "password-env", "WAYWATCH_LIVECHECK_PASSWORD", "environment variable holding that user's password")
	fs.DurationVar(&s.hold, "hold", 0, "keep each playback running this much longer (for watching it in a running Waywatch)")
	fs.IntVar(&s.transcodeBitrate, "transcode-bitrate", 1_500_000, "maximum streaming bitrate (bits/s) requested for the forced transcode")
}

// player is the scripted client: one signed-in device with its own socket.
type player struct {
	c         *mbClient
	sessionID string // the server's session id for this device

	mu   sync.Mutex
	msgs []wsMsg
}

type wsMsg struct {
	Type string
	Data json.RawMessage
	At   time.Time
}

// item is the part of BaseItemDto the scenario needs.
type item struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Type         string `json:"Type"`
	RunTimeTicks int64  `json:"RunTimeTicks"`
	MediaSources []struct {
		ID           string `json:"Id"`
		Container    string `json:"Container"`
		MediaStreams []struct {
			Type  string `json:"Type"`
			Index int    `json:"Index"`
			Codec string `json:"Codec"`
		} `json:"MediaStreams"`
	} `json:"MediaSources"`
}

func (it item) sourceID() string {
	if len(it.MediaSources) > 0 && it.MediaSources[0].ID != "" {
		return it.MediaSources[0].ID
	}
	return it.ID
}

func (it item) codecs() []string {
	var out []string
	for _, ms := range it.MediaSources {
		for _, st := range ms.MediaStreams {
			out = append(out, st.Type+":"+st.Codec)
		}
	}
	return out
}

func (it item) hasCodec(typ, codec string) bool {
	for _, ms := range it.MediaSources {
		for _, st := range ms.MediaStreams {
			if st.Type == typ && strings.EqualFold(st.Codec, codec) {
				return true
			}
		}
	}
	return false
}

func (it item) streamIndex(typ, codec string) int {
	for _, ms := range it.MediaSources {
		for _, st := range ms.MediaStreams {
			if st.Type == typ && strings.EqualFold(st.Codec, codec) {
				return st.Index
			}
		}
	}
	return -1
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// runScenario plays three items as an ordinary user and checks what the
// adapter reports at each step.
func runScenario(ctx context.Context, rep *Report, o *checkOpts, p providers.Provider, password string) {
	var caps providers.Capabilities
	if c, err := p.DetectCapabilities(ctx); err == nil {
		caps = c
	}
	var events *eventCollector
	if es, ok := p.(providers.EventStreamer); ok && o.events > 0 {
		events = startEvents(ctx, es)
	}

	deviceID := randomID("livecheck-player-")
	c, err := newMBClient(o.provider, o.url, "Livecheck Player", "Livecheck Device", deviceID)
	if err != nil {
		rep.Add(Result{Name: "player_sign_in", Status: Fail, Detail: err.Error()})
		return
	}
	pl := &player{c: c}
	if rep.Run("player_sign_in", func() (Status, string, any) {
		if err := pl.start(ctx, o.scenario.user, password); err != nil {
			return Fail, err.Error(), nil
		}
		return Pass, fmt.Sprintf("%s signed in as device %s, session %s, client WebSocket open", o.scenario.user, deviceID, pl.sessionID), nil
	}) != Pass {
		return
	}
	defer pl.close()

	items, err := pl.items(ctx)
	if err != nil {
		rep.Add(Result{Name: "player_items", Status: Fail, Detail: err.Error()})
		return
	}
	var h264, hevc, audio *item
	for i := range items {
		it := &items[i]
		switch {
		case it.Type == "Audio" && audio == nil:
			audio = it
		case it.hasCodec("Video", "h264") && h264 == nil:
			h264 = it
		case it.hasCodec("Video", "hevc") && hevc == nil:
			hevc = it
		}
	}
	rep.Run("player_items", func() (Status, string, any) {
		var parts []string
		for _, it := range items {
			parts = append(parts, fmt.Sprintf("%s %v", it.Name, it.codecs()))
		}
		if h264 == nil || hevc == nil || audio == nil {
			return Fail, "need an H.264 video, an HEVC video and an audio track; found " + strings.Join(parts, "; "), nil
		}
		return Pass, strings.Join(parts, "; "), nil
	})
	if h264 == nil || hevc == nil || audio == nil {
		return
	}

	// 1. Direct play of the H.264 file.
	sc := &scenarioRun{ctx: ctx, rep: rep, p: p, pl: pl, o: o, caps: caps}
	sc.directPlay(h264)
	// 2. Forced transcode of the 4K HEVC 10-bit HDR file with its second
	// (AC-3 5.1) audio track.
	sc.transcode(hevc)
	// 3. Direct play of an audio track.
	sc.audioPlay(audio)

	if events != nil {
		rep.Run("events_during_playback", func() (Status, string, any) {
			saw := events.sawDevice(deviceID)
			st, detail, data := events.stopAndJudge(caps)
			if st == Pass && !saw {
				return Fail, "no pushed session list contained the player's session; events: " + detail, data
			}
			if st == Pass {
				detail = "pushed session lists included the player; " + detail
			}
			return st, detail, data
		})
	}

	if dl, ok := p.(providers.DeviceLister); ok {
		rep.Run("devices_after_playback", func() (Status, string, any) {
			devs, err := dl.Devices(ctx)
			if err != nil {
				return Fail, errText(err), nil
			}
			for _, d := range devs {
				if d.ID == deviceID {
					if d.LastUserName != o.scenario.user {
						return Fail, fmt.Sprintf("player device lists last user %q", d.LastUserName), d
					}
					return Pass, fmt.Sprintf("player device %q (%s %s), last user %s", d.Name, d.Client, d.AppVersion, d.LastUserName), d
				}
			}
			return Fail, "the player's device is not listed", devs
		})
	}

	if hi, ok := p.(providers.HistoryImporter); ok && o.history {
		plays := historyCheck(ctx, rep, caps, hi)
		if caps.Has(providers.CapHistoryImport) {
			rep.Run("history_has_player", func() (Status, string, any) {
				n := 0
				for _, h := range plays {
					if h.UserName == o.scenario.user {
						n++
					}
				}
				if n == 0 {
					return Fail, "no imported play belongs to " + o.scenario.user + " (the plugin may need more playback time to record a play)", nil
				}
				return Pass, fmt.Sprintf("%d imported plays by %s", n, o.scenario.user), nil
			})
		}
	}
}

// ---------------------------------------------------------------- player

func (pl *player) start(ctx context.Context, user, password string) error {
	var res authResult
	if err := pl.c.do(ctx, http.MethodPost, "/Users/AuthenticateByName", nil,
		map[string]string{"Username": user, "Pw": password}, &res); err != nil {
		return err
	}
	if res.AccessToken == "" {
		return errors.New("no access token")
	}
	pl.c.token, pl.c.userID, pl.sessionID = res.AccessToken, res.User.ID, res.SessionInfo.ID
	caps := map[string]any{
		"PlayableMediaTypes":   []string{"Video", "Audio"},
		"SupportedCommands":    []string{"DisplayMessage", "Play", "Playstate"},
		"SupportsMediaControl": true,
	}
	q := url.Values{}
	if pl.c.kind == "emby" {
		q.Set("Id", pl.sessionID) // required by Emby's ClientCapabilities endpoint
	}
	if err := pl.c.do(ctx, http.MethodPost, "/Sessions/Capabilities/Full", q, caps, nil); err != nil {
		return err
	}
	conn, err := pl.c.socket(ctx)
	if err != nil {
		return err
	}
	go pl.read(ctx, conn)
	return nil
}

// read collects every message the server sends to the player's socket and
// answers keep-alive requests.
func (pl *player) read(ctx context.Context, conn *websocket.Conn) {
	pl.mu.Lock()
	pl.msgs = append(pl.msgs, wsMsg{Type: "_open", At: time.Now()})
	pl.mu.Unlock()
	defer conn.CloseNow()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var m struct {
			MessageType string          `json:"MessageType"`
			Data        json.RawMessage `json:"Data"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.MessageType == "ForceKeepAlive" {
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"MessageType":"KeepAlive"}`))
		}
		pl.mu.Lock()
		pl.msgs = append(pl.msgs, wsMsg{Type: m.MessageType, Data: m.Data, At: time.Now()})
		pl.mu.Unlock()
	}
}

// waitMessage waits for a socket message of the given type whose data
// contains want (case-insensitive) and that arrived after since.
func (pl *player) waitMessage(ctx context.Context, typ, want string, since time.Time, d time.Duration) (wsMsg, bool) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		pl.mu.Lock()
		for _, m := range pl.msgs {
			if m.Type == typ && !m.At.Before(since) && strings.Contains(strings.ToLower(string(m.Data)), strings.ToLower(want)) {
				pl.mu.Unlock()
				return m, true
			}
		}
		pl.mu.Unlock()
		time.Sleep(200 * time.Millisecond)
	}
	return wsMsg{}, false
}

func (pl *player) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = pl.c.do(ctx, http.MethodPost, "/Sessions/Logout", nil, nil, nil)
}

func (pl *player) items(ctx context.Context) ([]item, error) {
	var res struct {
		Items []item `json:"Items"`
	}
	var err error
	if pl.c.kind == "emby" {
		err = pl.c.do(ctx, http.MethodGet, "/Users/"+pl.c.userID+"/Items",
			url.Values{"Recursive": {"true"}, "IncludeItemTypes": {"Movie,Audio"}, "Fields": {"MediaSources"}}, nil, &res)
	} else {
		err = pl.c.do(ctx, http.MethodGet, "/Items",
			url.Values{"userId": {pl.c.userID}, "recursive": {"true"}, "includeItemTypes": {"Movie,Audio"}, "fields": {"MediaSources"}}, nil, &res)
	}
	return res.Items, err
}

// report sends a playback report (POST /Sessions/Playing, .../Progress or
// .../Stopped).
func (pl *player) report(ctx context.Context, path string, it *item, playSession, method string, posTicks int64, paused bool, audioIdx int) error {
	body := map[string]any{
		"ItemId":        it.ID,
		"MediaSourceId": it.sourceID(),
		"PlaySessionId": playSession,
		"PositionTicks": posTicks,
		"IsPaused":      paused,
		"CanSeek":       true,
		"PlayMethod":    method,
	}
	if audioIdx >= 0 {
		body["AudioStreamIndex"] = audioIdx
	}
	if strings.HasSuffix(path, "Progress") {
		if paused {
			body["EventName"] = "Pause"
		} else {
			body["EventName"] = "TimeUpdate"
		}
	}
	return pl.c.do(ctx, http.MethodPost, path, nil, body, nil)
}

// ---------------------------------------------------------------- steps

type scenarioRun struct {
	ctx  context.Context
	rep  *Report
	p    providers.Provider
	pl   *player
	o    *checkOpts
	caps providers.Capabilities
}

// waitSession polls the adapter until the player's session satisfies ok.
func (s *scenarioRun) waitSession(ok func(providers.Session) bool, d time.Duration) (providers.Session, bool, error) {
	deadline := time.Now().Add(d)
	var last providers.Session
	var lastErr error
	for time.Now().Before(deadline) && s.ctx.Err() == nil {
		ss, err := s.p.Sessions(s.ctx)
		lastErr = err
		if err == nil {
			for _, x := range ss {
				if x.DeviceID == s.pl.c.deviceID {
					last = x
					if ok(x) {
						return x, true, nil
					}
				}
			}
		}
		time.Sleep(time.Second)
	}
	return last, false, lastErr
}

// waitGone polls until the player has no session with media loaded.
func (s *scenarioRun) waitGone(d time.Duration) (bool, string) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) && s.ctx.Err() == nil {
		ss, err := s.p.Sessions(s.ctx)
		if err == nil {
			found := false
			for _, x := range ss {
				if x.DeviceID == s.pl.c.deviceID {
					found = true
				}
			}
			if !found {
				return true, ""
			}
		}
		time.Sleep(time.Second)
	}
	return false, "the session still has media loaded"
}

// keepReporting sends progress every two seconds until stop is closed.
// While *silent is true the position still advances but no report is sent,
// like a client that stopped checking in.
func (s *scenarioRun) keepReporting(it *item, playSession, method string, audioIdx int, pos *int64, paused, silent *bool, mu *sync.Mutex) (stop func()) {
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				mu.Lock()
				if !*paused {
					*pos += 2 * 10_000_000
				}
				p, pa, quiet := *pos, *paused, *silent
				mu.Unlock()
				if quiet {
					continue
				}
				_ = s.pl.report(ctx, "/Sessions/Playing/Progress", it, playSession, method, p, pa, audioIdx)
			}
		}
	}()
	return func() { cancel(); <-done }
}

type checks struct{ fails []string }

func (c *checks) expect(ok bool, format string, args ...any) {
	if !ok {
		c.fails = append(c.fails, fmt.Sprintf(format, args...))
	}
}

func (c *checks) result(okDetail string, data any) (Status, string, any) {
	if len(c.fails) > 0 {
		return Fail, strings.Join(c.fails, "; "), data
	}
	return Pass, okDetail, data
}

func (s *scenarioRun) directPlay(it *item) {
	playSession := randomID("")
	var mu sync.Mutex
	pos, paused, silent := int64(10_000_000), false, false
	var stop func()
	audioIdx := it.streamIndex("Audio", "aac")

	s.rep.Run("direct_play_start", func() (Status, string, any) {
		status, body, err := s.pl.c.fetch(s.ctx, fmt.Sprintf("/Videos/%s/stream?static=true&mediaSourceId=%s&playSessionId=%s&deviceId=%s",
			it.ID, it.sourceID(), playSession, s.pl.c.deviceID), 512<<10)
		if err != nil || status != 200 || len(body) == 0 {
			return Fail, fmt.Sprintf("static stream: status %d, %d bytes, %v", status, len(body), err), nil
		}
		if err := s.pl.report(s.ctx, "/Sessions/Playing", it, playSession, "DirectPlay", pos, false, audioIdx); err != nil {
			return Fail, err.Error(), nil
		}
		stop = s.keepReporting(it, playSession, "DirectPlay", audioIdx, &pos, &paused, &silent, &mu)
		sess, ok, err := s.waitSession(func(x providers.Session) bool { return x.State == providers.StatePlaying && x.PositionMS > 0 }, 20*time.Second)
		if !ok {
			return Fail, fmt.Sprintf("adapter did not report the session as playing (last: %s, err: %v)", describeSession(sess), err), sess
		}
		var c checks
		c.expect(sess.UserName == s.o.scenario.user, "user %q", sess.UserName)
		c.expect(sess.UserID != "", "empty user id")
		c.expect(sess.Client == "Livecheck Player", "client %q", sess.Client)
		c.expect(sess.DeviceName == "Livecheck Device", "device name %q", sess.DeviceName)
		c.expect(sess.ClientVersion == "1.0.0", "client version %q", sess.ClientVersion)
		c.expect(sess.Method == providers.MethodDirectPlay, "method %s", sess.Method)
		c.expect(sess.Item.ID == it.ID, "item id %q", sess.Item.ID)
		c.expect(sess.Item.Type == providers.ItemMovie, "item type %s", sess.Item.Type)
		c.expect(sess.Item.DurationMS >= 39_000 && sess.Item.DurationMS <= 41_000, "duration %dms", sess.Item.DurationMS)
		c.expect(sess.Source.VideoCodec == "h264", "source video codec %q", sess.Source.VideoCodec)
		c.expect(sess.Source.AudioCodec == "aac", "source audio codec %q", sess.Source.AudioCodec)
		c.expect(sess.Source.Width == 1920 && sess.Source.Height == 1080, "source size %dx%d", sess.Source.Width, sess.Source.Height)
		c.expect(sess.Source.Container != "", "no source container")
		c.expect(sess.Source.HDR == "SDR", "source dynamic range %q", sess.Source.HDR)
		c.expect(sess.Source.Framerate > 23 && sess.Source.Framerate < 25, "source framerate %v", sess.Source.Framerate)
		c.expect(sess.Source.AudioChannels == 2, "source audio channels %d", sess.Source.AudioChannels)
		c.expect(sess.Transcode == nil, "transcode info on a direct play: %+v", sess.Transcode)
		c.expect(sess.RemoteAddress != "", "no remote address")
		c.expect(sess.IsRemote != nil && !*sess.IsRemote, "loopback client not reported as local (%v)", sess.IsRemote)
		return c.result(describeSession(sess), sess)
	})
	if stop == nil {
		return
	}
	s.hold()

	s.rep.Run("direct_play_pause", func() (Status, string, any) {
		mu.Lock()
		paused = true
		p := pos
		mu.Unlock()
		if err := s.pl.report(s.ctx, "/Sessions/Playing/Progress", it, playSession, "DirectPlay", p, true, audioIdx); err != nil {
			return Fail, err.Error(), nil
		}
		sess, ok, err := s.waitSession(func(x providers.Session) bool { return x.State == providers.StatePaused }, 15*time.Second)
		if !ok {
			return Fail, fmt.Sprintf("adapter did not report paused (last: %s, err: %v)", describeSession(sess), err), sess
		}
		first := sess.PositionMS
		time.Sleep(4 * time.Second)
		sess2, _, _ := s.waitSession(func(providers.Session) bool { return true }, 5*time.Second)
		var c checks
		c.expect(sess2.State == providers.StatePaused, "state after 4s paused: %s", sess2.State)
		c.expect(sess2.PositionMS == first, "position moved while paused: %d -> %d ms", first, sess2.PositionMS)
		mu.Lock()
		paused = false
		mu.Unlock()
		_ = s.pl.report(s.ctx, "/Sessions/Playing/Progress", it, playSession, "DirectPlay", p, false, audioIdx)
		_, resumed, _ := s.waitSession(func(x providers.Session) bool { return x.State == providers.StatePlaying }, 15*time.Second)
		c.expect(resumed, "adapter did not report playing after resume")
		return c.result(fmt.Sprintf("paused at %dms, position held, resumed", first), nil)
	})

	// What the server does with the position while a playing client sends
	// no reports: hold the last reported value, or advance it itself.
	s.rep.Run("position_without_reports", func() (Status, string, any) {
		mu.Lock()
		silent = true
		mu.Unlock()
		defer func() {
			mu.Lock()
			silent = false
			mu.Unlock()
		}()
		time.Sleep(2500 * time.Millisecond) // let a report in flight land
		a, _, _ := s.waitSession(func(providers.Session) bool { return true }, 5*time.Second)
		time.Sleep(6 * time.Second)
		b, _, _ := s.waitSession(func(providers.Session) bool { return true }, 5*time.Second)
		at := "no report timestamp"
		if !b.PositionAt.IsZero() {
			at = "position_at " + b.PositionAt.Format(time.RFC3339)
		}
		switch d := b.PositionMS - a.PositionMS; {
		case d == 0:
			return Info, fmt.Sprintf("server holds the last reported position (%dms) while no reports arrive; %s", b.PositionMS, at), nil
		default:
			return Info, fmt.Sprintf("server advanced the position by %dms in about 6s without reports (%d -> %dms); %s", d, a.PositionMS, b.PositionMS, at), nil
		}
	})

	s.commands(it, playSession, &mu, &pos, stop, "DirectPlay", audioIdx)
}

// commands sends the message and stop commands through the adapter, checks
// that the player's socket receives them, then stops like a real client.
func (s *scenarioRun) commands(it *item, playSession string, mu *sync.Mutex, pos *int64, stop func(), method string, audioIdx int) {
	sc, ok := s.p.(providers.SessionController)
	sess, _, _ := s.waitSession(func(providers.Session) bool { return true }, 5*time.Second)
	if ok && sess.ID != "" {
		s.rep.Run("send_message", func() (Status, string, any) {
			since := time.Now()
			if err := sc.SendMessage(s.ctx, sess.ID, "Livecheck", "Message from the livecheck harness", 5*time.Second); err != nil {
				return Fail, errText(err), nil
			}
			m, got := s.pl.waitMessage(s.ctx, "GeneralCommand", "DisplayMessage", since, 10*time.Second)
			if !got {
				return Fail, "the player's WebSocket received no DisplayMessage command", s.pl.recent()
			}
			var c checks
			c.expect(strings.Contains(string(m.Data), "Message from the livecheck harness"), "message text missing: %s", m.Data)
			c.expect(strings.Contains(string(m.Data), "Livecheck"), "header missing: %s", m.Data)
			c.expect(strings.Contains(string(m.Data), "5000"), "timeout missing: %s", m.Data)
			return c.result("delivered to the player: "+truncate(string(m.Data), 200), nil)
		})
		s.rep.Run("stop_playback", func() (Status, string, any) {
			since := time.Now()
			if err := sc.StopPlayback(s.ctx, sess.ID); err != nil {
				return Fail, errText(err), nil
			}
			m, got := s.pl.waitMessage(s.ctx, "Playstate", "stop", since, 10*time.Second)
			if !got {
				return Fail, "the player's WebSocket received no Playstate Stop command", s.pl.recent()
			}
			return Pass, "delivered to the player: " + truncate(string(m.Data), 200), nil
		})
	} else {
		s.rep.Add(Result{Name: "session_commands", Status: Skip, Detail: "adapter has no session controller or no session id"})
	}

	stop()
	s.rep.Run(strings.ToLower(method)+"_stopped", func() (Status, string, any) {
		mu.Lock()
		p := *pos
		mu.Unlock()
		if err := s.pl.report(s.ctx, "/Sessions/Playing/Stopped", it, playSession, method, p, false, audioIdx); err != nil {
			return Fail, err.Error(), nil
		}
		if gone, why := s.waitGone(15 * time.Second); !gone {
			return Fail, why, nil
		}
		return Pass, "session no longer has media loaded", nil
	})
}

func (s *scenarioRun) hold() {
	if s.o.scenario.hold > 0 {
		select {
		case <-s.ctx.Done():
		case <-time.After(s.o.scenario.hold):
		}
	}
}

// playbackInfo asks the server how a profile-limited client would play the
// item (POST /Items/{id}/PlaybackInfo) and returns the transcoding URL.
func (s *scenarioRun) playbackInfo(it *item, audioIdx int) (playSession, transcodeURL string, err error) {
	bitrate := s.o.scenario.transcodeBitrate
	profile := map[string]any{
		"Name":                "Livecheck H.264 only",
		"MaxStreamingBitrate": bitrate,
		"MaxStaticBitrate":    bitrate,
		"DirectPlayProfiles":  []any{},
		"TranscodingProfiles": []map[string]any{{
			"Container": "ts", "Type": "Video", "VideoCodec": "h264", "AudioCodec": "aac",
			"Protocol": "hls", "Context": "Streaming", "MaxAudioChannels": "2", "BreakOnNonKeyFrames": true,
		}},
		"CodecProfiles":    []any{},
		"SubtitleProfiles": []map[string]any{{"Format": "srt", "Method": "External"}},
	}
	body := map[string]any{
		"UserId": s.pl.c.userID, "DeviceProfile": profile, "MaxStreamingBitrate": bitrate,
		"AudioStreamIndex": audioIdx, "SubtitleStreamIndex": -1, "MediaSourceId": it.sourceID(),
		"EnableDirectPlay": false, "EnableDirectStream": false, "EnableTranscoding": true,
		"AllowVideoStreamCopy": false, "AllowAudioStreamCopy": false, "AutoOpenLiveStream": false,
	}
	q := url.Values{"UserId": {s.pl.c.userID}, "MaxStreamingBitrate": {fmt.Sprint(bitrate)}, "AudioStreamIndex": {fmt.Sprint(audioIdx)},
		"SubtitleStreamIndex": {"-1"}, "MediaSourceId": {it.sourceID()}, "EnableDirectPlay": {"false"}, "EnableDirectStream": {"false"}}
	var res struct {
		PlaySessionID string `json:"PlaySessionId"`
		MediaSources  []struct {
			TranscodingURL string `json:"TranscodingUrl"`
		} `json:"MediaSources"`
	}
	if err := s.pl.c.do(s.ctx, http.MethodPost, "/Items/"+it.ID+"/PlaybackInfo", q, body, &res); err != nil {
		return "", "", err
	}
	if len(res.MediaSources) == 0 || res.MediaSources[0].TranscodingURL == "" {
		return "", "", errors.New("PlaybackInfo offered no transcoding URL")
	}
	return res.PlaySessionID, res.MediaSources[0].TranscodingURL, nil
}

// startHLS fetches the master playlist, the variant playlist and the first
// segments so the server really runs its transcoder.
func (s *scenarioRun) startHLS(master string) (int, error) {
	base, err := url.Parse(s.pl.c.root + "/")
	if err != nil {
		return 0, err
	}
	if s.pl.c.kind == "emby" && !strings.HasPrefix(master, "/emby") {
		master = "/emby" + master
	}
	mu, err := base.Parse(master)
	if err != nil {
		return 0, err
	}
	get := func(u *url.URL, limit int64) ([]byte, error) {
		status, b, err := s.pl.c.fetch(s.ctx, u.String(), limit)
		if err != nil {
			return nil, err
		}
		if status != 200 {
			return nil, fmt.Errorf("GET %s: HTTP %d", u.Path, status)
		}
		return b, nil
	}
	firstURI := func(b []byte) string {
		sc := bufio.NewScanner(strings.NewReader(string(b)))
		for sc.Scan() {
			if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
				return l
			}
		}
		return ""
	}
	m, err := get(mu, 1<<20)
	if err != nil {
		return 0, err
	}
	vref := firstURI(m)
	if vref == "" {
		return 0, errors.New("master playlist lists no variant")
	}
	vu, _ := mu.Parse(vref)
	v, err := get(vu, 1<<20)
	if err != nil {
		return 0, err
	}
	segs := 0
	sc := bufio.NewScanner(strings.NewReader(string(v)))
	for sc.Scan() && segs < 2 {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		su, _ := vu.Parse(l)
		if _, err := get(su, 32<<20); err != nil {
			return segs, err
		}
		segs++
	}
	if segs == 0 {
		return 0, errors.New("variant playlist lists no segment")
	}
	return segs, nil
}

func (s *scenarioRun) transcode(it *item) {
	audioIdx := it.streamIndex("Audio", "ac3")
	var mu sync.Mutex
	pos, paused, silent := int64(0), false, false
	var stop func()
	var playSession string
	s.rep.Run("transcode_start", func() (Status, string, any) {
		var turl string
		var err error
		playSession, turl, err = s.playbackInfo(it, audioIdx)
		if err != nil {
			return Fail, err.Error(), nil
		}
		segs, err := s.startHLS(turl)
		if err != nil {
			return Fail, "HLS: " + err.Error(), nil
		}
		if err := s.pl.report(s.ctx, "/Sessions/Playing", it, playSession, "Transcode", pos, false, audioIdx); err != nil {
			return Fail, err.Error(), nil
		}
		stop = s.keepReporting(it, playSession, "Transcode", audioIdx, &pos, &paused, &silent, &mu)
		sess, ok, err := s.waitSession(func(x providers.Session) bool { return x.Transcode != nil && x.Output != nil }, 30*time.Second)
		if !ok {
			return Fail, fmt.Sprintf("adapter reported no transcode (last: %s, err: %v)", describeSession(sess), err), sess
		}
		var c checks
		c.expect(sess.Method == providers.MethodTranscode, "method %s", sess.Method)
		c.expect(sess.Source.VideoCodec == "hevc", "source video codec %q", sess.Source.VideoCodec)
		c.expect(sess.Source.Width == 3840 && sess.Source.Height == 2160, "source size %dx%d", sess.Source.Width, sess.Source.Height)
		c.expect(sess.Source.HDR == "HDR10", "source dynamic range %q", sess.Source.HDR)
		c.expect(sess.Source.AudioCodec == "ac3", "source audio codec %q (the selected second track is AC-3)", sess.Source.AudioCodec)
		c.expect(sess.Source.AudioChannels == 6, "source audio channels %d", sess.Source.AudioChannels)
		t := sess.Transcode
		c.expect(t.VideoDecision == "transcode", "video decision %q", t.VideoDecision)
		c.expect(t.AudioDecision == "transcode", "audio decision %q", t.AudioDecision)
		c.expect(len(t.Reasons) > 0, "no transcode reasons")
		out := sess.Output
		c.expect(out.VideoCodec == "h264", "output video codec %q", out.VideoCodec)
		c.expect(out.AudioCodec == "aac", "output audio codec %q", out.AudioCodec)
		c.expect(out.Height > 0 && out.Height < 2160, "output height %d", out.Height)
		c.expect(out.Bitrate > 0 && out.Bitrate <= int64(s.o.scenario.transcodeBitrate), "output bitrate %d", out.Bitrate)
		c.expect(out.AudioChannels == 0 || out.AudioChannels <= 2, "output audio channels %d", out.AudioChannels)
		c.expect(out.HDR != "HDR10", "output still claims HDR10 after a re-encode to H.264")
		return c.result(fmt.Sprintf("%d segments fetched; %s", segs, describeSession(sess)), sess)
	})
	if stop == nil {
		return
	}
	// Speed needs two observations on some servers; report what is seen.
	s.rep.Run("transcode_progress", func() (Status, string, any) {
		sess, ok, _ := s.waitSession(func(x providers.Session) bool {
			return x.Transcode != nil && (x.Transcode.Speed != nil || x.Transcode.Framerate != nil)
		}, 12*time.Second)
		if !ok || sess.Transcode == nil {
			return Info, "no transcoder framerate or speed reported within 12s (the tiny clip may already be fully transcoded)", sess.Transcode
		}
		f := func(p *float64) string {
			if p == nil {
				return "-"
			}
			return fmt.Sprintf("%.2f", *p)
		}
		t := sess.Transcode
		return Info, fmt.Sprintf("framerate=%s speed=%s progress=%s cpu=%s hw=%q", f(t.Framerate), f(t.Speed), f(t.Progress), f(t.CPUUsage), t.HWAccel), t
	})
	s.hold()
	s.commands(it, playSession, &mu, &pos, stop, "Transcode", audioIdx)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = s.pl.c.do(ctx, http.MethodDelete, "/Videos/ActiveEncodings", url.Values{"DeviceId": {s.pl.c.deviceID}, "PlaySessionId": {playSession}}, nil, nil)
}

func (s *scenarioRun) audioPlay(it *item) {
	playSession := randomID("")
	var mu sync.Mutex
	pos, paused, silent := int64(10_000_000), false, false
	stop := func() {}
	s.rep.Run("audio_play", func() (Status, string, any) {
		status, body, err := s.pl.c.fetch(s.ctx, fmt.Sprintf("/Audio/%s/stream?static=true&mediaSourceId=%s&playSessionId=%s&deviceId=%s",
			it.ID, it.sourceID(), playSession, s.pl.c.deviceID), 256<<10)
		if err != nil || status != 200 || len(body) == 0 {
			return Fail, fmt.Sprintf("static audio stream: status %d, %d bytes, %v", status, len(body), err), nil
		}
		if err := s.pl.report(s.ctx, "/Sessions/Playing", it, playSession, "DirectPlay", pos, false, -1); err != nil {
			return Fail, err.Error(), nil
		}
		stop = s.keepReporting(it, playSession, "DirectPlay", -1, &pos, &paused, &silent, &mu)
		sess, ok, err := s.waitSession(func(x providers.Session) bool { return x.State == providers.StatePlaying }, 20*time.Second)
		if !ok {
			return Fail, fmt.Sprintf("adapter did not report the audio session (last: %s, err: %v)", describeSession(sess), err), sess
		}
		var c checks
		c.expect(sess.Item.Type == providers.ItemTrack, "item type %s", sess.Item.Type)
		c.expect(sess.Method == providers.MethodDirectPlay, "method %s", sess.Method)
		c.expect(sess.Source.AudioCodec == "mp3", "source audio codec %q", sess.Source.AudioCodec)
		c.expect(sess.Source.VideoCodec == "", "audio-only item reports video codec %q", sess.Source.VideoCodec)
		c.expect(sess.Source.Width == 0, "audio-only item reports width %d", sess.Source.Width)
		return c.result(describeSession(sess), sess)
	})
	s.hold()
	s.rep.Run("audio_stopped", func() (Status, string, any) {
		stop()
		mu.Lock()
		p := pos
		mu.Unlock()
		if err := s.pl.report(s.ctx, "/Sessions/Playing/Stopped", it, playSession, "DirectPlay", p, false, -1); err != nil {
			return Fail, err.Error(), nil
		}
		if gone, why := s.waitGone(15 * time.Second); !gone {
			return Fail, why, nil
		}
		return Pass, "session no longer has media loaded", nil
	})
}

func (pl *player) recent() []string {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	var out []string
	for _, m := range pl.msgs {
		out = append(out, m.Type+" "+truncate(string(m.Data), 120))
	}
	if len(out) > 10 {
		out = out[len(out)-10:]
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
