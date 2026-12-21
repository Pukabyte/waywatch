package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/sessions"
)

type captured struct {
	method, path, query string
	header              http.Header
	body                []byte
}

// recorder is an httptest server that records requests and answers with a
// fixed status, headers and body.
type recorder struct {
	srv    *httptest.Server
	mu     sync.Mutex
	reqs   []captured
	status int
	hdr    map[string]string
	resp   string
}

func newRecorder(t *testing.T, status int, resp string, hdr map[string]string) *recorder {
	rec := &recorder{status: status, resp: resp, hdr: hdr}
	rec.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.reqs = append(rec.reqs, captured{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), b})
		rec.mu.Unlock()
		for k, v := range rec.hdr {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rec.status)
		_, _ = io.WriteString(w, rec.resp)
	}))
	t.Cleanup(rec.srv.Close)
	return rec
}

func (rec *recorder) last(t *testing.T) captured {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.reqs) == 0 {
		t.Fatal("no request received")
	}
	return rec.reqs[len(rec.reqs)-1]
}

func mustDriver(t *testing.T, k Kind, cfg string, sec map[string]string) driver {
	t.Helper()
	d, err := newDriver(k, json.RawMessage(cfg), sec)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func sampleRendered(d driver, trig Trigger) *Rendered {
	return render(Template{}, sampleEvent(trig, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)), d.escape, d.discord())
}

func decodeBody(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("body %q: %v", b, err)
	}
	return m
}

func TestDriverPayloads(t *testing.T) {
	cases := []struct {
		name   string
		kind   Kind
		cfg    string
		sec    func(base string) map[string]string
		status int
		resp   string
		check  func(t *testing.T, c captured)
	}{
		{"discord", KindDiscord, `{"username":"Waywatch"}`,
			func(b string) map[string]string {
				return map[string]string{"webhook_url": b + "/api/webhooks/1/SECRETTOKEN"}
			}, 200, `{"id":"1"}`,
			func(t *testing.T, c captured) {
				if c.path != "/api/webhooks/1/SECRETTOKEN" || c.query != "wait=true" {
					t.Fatalf("url %s?%s", c.path, c.query)
				}
				m := decodeBody(t, c.body)
				if m["username"] != "Waywatch" {
					t.Fatalf("username %v", m["username"])
				}
				if am := m["allowed_mentions"].(map[string]any); len(am["parse"].([]any)) != 0 {
					t.Fatal("mentions must be disabled")
				}
				e := m["embeds"].([]any)[0].(map[string]any)
				if !strings.Contains(e["title"].(string), "[Test] Playback started:") || e["color"].(float64) != float64(severityColors[SevInfo]) ||
					e["footer"].(map[string]any)["text"] != "Waywatch · Sample Server" || e["timestamp"] != "2026-12-01T12:00:00Z" {
					t.Fatalf("embed %v", e)
				}
				if a := e["author"].(map[string]any); a["name"] != "Waywatch" || a["icon_url"] != DefaultDiscordAvatar {
					t.Fatalf("author %v", a)
				}
				if m["avatar_url"] != DefaultDiscordAvatar {
					t.Fatalf("avatar %v", m["avatar_url"])
				}
				if _, ok := m["content"]; ok {
					t.Fatal("embed mode must not send content")
				}
			}},
		{"slack", KindSlack, `{}`,
			func(b string) map[string]string {
				return map[string]string{"webhook_url": b + "/services/T/B/SECRETTOKEN"}
			}, 200, "ok",
			func(t *testing.T, c captured) {
				m := decodeBody(t, c.body)
				if !strings.HasPrefix(m["text"].(string), "*[Test] Playback started: Sample Series - Sample Episode*\n") || len(m) != 1 {
					t.Fatalf("slack %v", m)
				}
			}},
		{"teams", KindTeams, `{}`,
			func(b string) map[string]string {
				return map[string]string{"webhook_url": b + "/workflows/SECRETTOKEN"}
			}, 202, "",
			func(t *testing.T, c captured) {
				m := decodeBody(t, c.body)
				att := m["attachments"].([]any)[0].(map[string]any)
				card := att["content"].(map[string]any)
				body := card["body"].([]any)
				if m["type"] != "message" || att["contentType"] != "application/vnd.microsoft.card.adaptive" || att["contentUrl"] != nil ||
					card["type"] != "AdaptiveCard" || card["version"] != "1.4" || !strings.HasPrefix(body[0].(map[string]any)["text"].(string), "[Test] Playback started") ||
					body[1].(map[string]any)["wrap"] != true {
					t.Fatalf("teams %s", c.body)
				}
			}},
		{"telegram", KindTelegram, `{"chat_id":"-100123","disable_link_preview":true,"message_thread_id":7}`,
			func(b string) map[string]string { return map[string]string{"bot_token": "123:SECRETTOKEN"} }, 200, `{"ok":true,"result":{}}`,
			func(t *testing.T, c captured) {
				if c.path != "/bot123:SECRETTOKEN/sendMessage" {
					t.Fatalf("path %s", c.path)
				}
				m := decodeBody(t, c.body)
				if m["chat_id"] != "-100123" || m["message_thread_id"].(float64) != 7 || !strings.HasPrefix(m["text"].(string), "[Test] Playback started") {
					t.Fatalf("telegram %v", m)
				}
				if _, ok := m["parse_mode"]; ok {
					t.Fatal("plain text must not set parse_mode")
				}
				if m["link_preview_options"].(map[string]any)["is_disabled"] != true {
					t.Fatal("link preview not disabled")
				}
			}},
		{"gotify", KindGotify, `{"server_url":"BASE","markdown":true}`,
			func(b string) map[string]string { return map[string]string{"token": "SECRETTOKEN"} }, 200, `{"id":1}`,
			func(t *testing.T, c captured) {
				if c.path != "/message" || c.header.Get("X-Gotify-Key") != "SECRETTOKEN" || strings.Contains(c.query, "token") {
					t.Fatalf("gotify request %s %v", c.path, c.header)
				}
				m := decodeBody(t, c.body)
				if m["priority"].(float64) != 5 || !strings.HasPrefix(m["title"].(string), "[Test]") || m["message"] == "" ||
					m["extras"].(map[string]any)["client::display"].(map[string]any)["contentType"] != "text/markdown" {
					t.Fatalf("gotify %v", m)
				}
			}},
		{"ntfy token", KindNtfy, `{"server_url":"BASE","priority":4,"tags":["warning"]}`,
			func(b string) map[string]string {
				return map[string]string{"topic": "secret-topic", "token": "tk_SECRETTOKEN"}
			}, 200, `{}`,
			func(t *testing.T, c captured) {
				if c.path != "/" || c.header.Get("Authorization") != "Bearer tk_SECRETTOKEN" {
					t.Fatalf("ntfy request %s %v", c.path, c.header)
				}
				m := decodeBody(t, c.body)
				if m["topic"] != "secret-topic" || m["priority"].(float64) != 4 || m["tags"].([]any)[0] != "warning" || m["message"] == "" {
					t.Fatalf("ntfy %v", m)
				}
			}},
		{"ntfy basic", KindNtfy, `{"server_url":"BASE","username":"alice"}`,
			func(b string) map[string]string { return map[string]string{"topic": "t", "password": "SECRETPASS"} }, 200, `{}`,
			func(t *testing.T, c captured) {
				if c.header.Get("Authorization") != "Basic YWxpY2U6U0VDUkVUUEFTUw==" {
					t.Fatalf("auth %q", c.header.Get("Authorization"))
				}
			}},
		{"webhook", KindWebhook, `{"header_name":"Authorization"}`,
			func(b string) map[string]string {
				return map[string]string{"url": b + "/hook?key=SECRETTOKEN", "header_value": "Bearer SECRETHDR", "signing_secret": "SECRETSIGN"}
			}, 204, "",
			func(t *testing.T, c captured) {
				if c.header.Get("Authorization") != "Bearer SECRETHDR" || c.header.Get("X-Waywatch-Event") != "play_started" {
					t.Fatalf("headers %v", c.header)
				}
				mac := hmac.New(sha256.New, []byte("SECRETSIGN"))
				mac.Write([]byte(c.header.Get("X-Waywatch-Timestamp") + "."))
				mac.Write(c.body)
				if c.header.Get("X-Waywatch-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
					t.Fatal("bad signature")
				}
				var wb WebhookBody
				if err := json.Unmarshal(c.body, &wb); err != nil {
					t.Fatal(err)
				}
				if wb.Version != 1 || wb.Trigger != "play_started" || !wb.Sample || wb.Data["User"] != "sample-user" || wb.ServerName != "Sample Server" {
					t.Fatalf("webhook body %+v", wb)
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorder(t, tc.status, tc.resp, nil)
			cfg := strings.ReplaceAll(tc.cfg, "BASE", rec.srv.URL)
			if tc.kind == KindTelegram {
				cfg = strings.TrimSuffix(cfg, "}") + `,"api_base_url":"` + rec.srv.URL + `"}`
			}
			d := mustDriver(t, tc.kind, cfg, tc.sec(rec.srv.URL))
			if err := d.send(context.Background(), rec.srv.Client(), sampleRendered(d, TrigPlayStarted)); err != nil {
				t.Fatal(err)
			}
			c := rec.last(t)
			if c.method != http.MethodPost || !strings.HasPrefix(c.header.Get("Content-Type"), "application/json") {
				t.Fatalf("%s %s", c.method, c.header.Get("Content-Type"))
			}
			tc.check(t, c)
		})
	}
}

func TestDriverRateLimitsHonourRetryAfter(t *testing.T) {
	cases := []struct {
		name string
		kind Kind
		cfg  string
		sec  map[string]string
		resp string
		hdr  map[string]string
		want time.Duration
	}{
		{"discord body", KindDiscord, `{}`, map[string]string{"webhook_url": "BASE/api/webhooks/1/x"}, `{"message":"You are being rate limited.","retry_after":1.5,"global":false}`, map[string]string{"Retry-After": "2"}, 1500 * time.Millisecond},
		{"telegram parameters", KindTelegram, `{"chat_id":"1","api_base_url":"BASE"}`, map[string]string{"bot_token": "1:x"}, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`, nil, 7 * time.Second},
		{"slack header", KindSlack, `{}`, map[string]string{"webhook_url": "BASE/services/x"}, `rate_limited`, map[string]string{"Retry-After": "3"}, 3 * time.Second},
		{"ntfy header", KindNtfy, `{"server_url":"BASE"}`, map[string]string{"topic": "t"}, `{"error":"limit reached"}`, map[string]string{"Retry-After": "4"}, 4 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := newRecorder(t, http.StatusTooManyRequests, tc.resp, tc.hdr)
			sec := map[string]string{}
			for k, v := range tc.sec {
				sec[k] = strings.ReplaceAll(v, "BASE", rec.srv.URL)
			}
			d := mustDriver(t, tc.kind, strings.ReplaceAll(tc.cfg, "BASE", rec.srv.URL), sec)
			err := d.send(context.Background(), rec.srv.Client(), sampleRendered(d, TrigServerOffline))
			var de *deliveryError
			if !errors.As(err, &de) || !de.retryable || de.retryAfter != tc.want {
				t.Fatalf("got %#v, want retryable after %s", err, tc.want)
			}
		})
	}
}

func TestDriverPermanentAndRetryableStatuses(t *testing.T) {
	for _, tc := range []struct {
		status    int
		retryable bool
	}{{400, false}, {401, false}, {404, false}, {408, true}, {500, true}, {503, true}} {
		rec := newRecorder(t, tc.status, `{"message":"nope"}`, nil)
		d := mustDriver(t, KindWebhook, `{}`, map[string]string{"url": rec.srv.URL})
		err := d.send(context.Background(), rec.srv.Client(), sampleRendered(d, TrigNewUser))
		var de *deliveryError
		if !errors.As(err, &de) || de.retryable != tc.retryable {
			t.Fatalf("status %d: %#v", tc.status, err)
		}
	}
}

// Secrets live in URLs, paths and headers. Neither transport errors nor
// (after redaction) echoed response bodies may reveal them.
func TestDriverErrorsNeverContainSecrets(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + ln.Addr().String()
	ln.Close()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"message":"bad request to `+r.URL.String()+` with `+r.Header.Get("Authorization")+r.Header.Get("X-Gotify-Key")+`"}`)
	}))
	defer echo.Close()
	cases := []struct {
		kind Kind
		cfg  string
		sec  map[string]string
	}{
		{KindDiscord, `{}`, map[string]string{"webhook_url": "BASE/api/webhooks/1/SECRETTOKEN"}},
		{KindSlack, `{}`, map[string]string{"webhook_url": "BASE/services/SECRETTOKEN"}},
		{KindTeams, `{}`, map[string]string{"webhook_url": "BASE/flow/SECRETTOKEN"}},
		{KindTelegram, `{"chat_id":"1","api_base_url":"BASE"}`, map[string]string{"bot_token": "1:SECRETTOKEN"}},
		{KindGotify, `{"server_url":"BASE"}`, map[string]string{"token": "SECRETTOKEN"}},
		{KindNtfy, `{"server_url":"BASE"}`, map[string]string{"topic": "SECRETTOPIC", "token": "tk_SECRETTOKEN"}},
		{KindWebhook, `{"header_name":"Authorization"}`, map[string]string{"url": "BASE/hook?key=SECRETTOKEN", "header_value": "Bearer SECRETHEADER"}},
	}
	for _, base := range []string{closed, echo.URL} {
		for _, tc := range cases {
			sec := map[string]string{}
			for k, v := range tc.sec {
				sec[k] = strings.ReplaceAll(v, "BASE", base)
			}
			d := mustDriver(t, tc.kind, strings.ReplaceAll(tc.cfg, "BASE", base), sec)
			err := d.send(context.Background(), echo.Client(), sampleRendered(d, TrigNewUser))
			if err == nil {
				t.Fatalf("%s: expected an error", tc.kind)
			}
			msg := redact(err.Error(), sec)
			if strings.Contains(msg, "SECRET") {
				t.Fatalf("%s via %s leaked a secret: %s", tc.kind, base, msg)
			}
			if base == closed && strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("%s: transport error contains the URL even before redaction: %s", tc.kind, err)
			}
		}
	}
}

func TestDriverValidation(t *testing.T) {
	cases := []struct {
		kind Kind
		cfg  string
		sec  map[string]string
		ok   bool
	}{
		{KindDiscord, `{}`, map[string]string{"webhook_url": "https://discord.com/api/webhooks/1/x"}, true},
		{KindDiscord, `{}`, map[string]string{"webhook_url": "http://discord.com/api/webhooks/1/x"}, false},
		{KindDiscord, `{}`, map[string]string{}, false},
		{KindSlack, `{}`, map[string]string{"webhook_url": "https://user:pw@hooks.slack.com/x"}, false},
		{KindTelegram, `{"chat_id":"1","parse_mode":"Markdown"}`, map[string]string{"bot_token": "1:x"}, false},
		{KindTelegram, `{"chat_id":"1"}`, map[string]string{"bot_token": "1:x/../y"}, false},
		{KindGotify, `{"server_url":"http://192.168.1.2:8080","priority":11}`, map[string]string{"token": "x"}, false},
		{KindNtfy, `{}`, map[string]string{"topic": "a/b"}, false},
		{KindNtfy, `{"username":"a"}`, map[string]string{"topic": "t"}, false},
		{KindWebhook, `{"header_name":"Content-Type"}`, map[string]string{"url": "http://h/x", "header_value": "x"}, false},
		{KindWebhook, `{}`, map[string]string{"url": "ftp://h/x"}, false},
		{KindEmail, `{"host":"smtp.example.com","from":"a@example.com","to":["b@example.com"]}`, nil, true},
		{KindEmail, `{"host":"smtp.example.com","from":"a@example.com","to":["b@example.com"],"security":"ssl"}`, nil, false},
		{KindEmail, `{"host":"smtp.example.com","from":"a@example.com","to":["b@example.com"],"username":"u"}`, nil, false},
	}
	for i, tc := range cases {
		d, err := newDriver(tc.kind, json.RawMessage(tc.cfg), tc.sec)
		if err == nil {
			err = d.validate()
		}
		if (err == nil) != tc.ok {
			t.Errorf("case %d (%s): err=%v want ok=%v", i, tc.kind, err, tc.ok)
		}
	}
	if _, err := newDriver(KindSlack, json.RawMessage(`{"unknown":1}`), nil); err == nil {
		t.Error("unknown config field accepted")
	}
	if _, err := newDriver(KindSlack, json.RawMessage(`{}`), map[string]string{"token": "x"}); err == nil {
		t.Error("unknown secret field accepted")
	}
}

func TestParseRetryAfterDate(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := http.Header{"Retry-After": {now.Add(90 * time.Second).Format(http.TimeFormat)}}
	if d := parseRetryAfter(h, now); d != 90*time.Second {
		t.Fatalf("got %s", d)
	}
}

func TestDiscordDefaultsToWaywatchIdentity(t *testing.T) {
	d := &discordDriver{}
	p := d.payload(&Rendered{Discord: &discordPayload{}}).(discordPayload)
	if p.Username != DefaultDiscordUsername || p.AvatarURL != DefaultDiscordAvatar {
		t.Fatalf("payload %+v", p)
	}
	d.cfg.Username, d.cfg.AvatarURL = "Mine", "https://example.com/a.png"
	p = d.payload(&Rendered{Discord: &discordPayload{}}).(discordPayload)
	if p.Username != "Mine" || p.AvatarURL != "https://example.com/a.png" {
		t.Fatalf("custom payload %+v", p)
	}
}

func TestExplainStreamAudioOnlyTranscode(t *testing.T) {
	bi := false
	s := providers.Session{
		Method:         providers.MethodTranscode,
		Source:         providers.StreamInfo{VideoCodec: "h264", Height: 1080, AudioCodec: "truehd", AudioChannels: 8},
		Output:         &providers.StreamInfo{VideoCodec: "h264", Height: 1080, AudioCodec: "aac", AudioChannels: 2},
		Transcode:      &providers.TranscodeInfo{Reasons: []string{"AudioCodecNotSupported", "SomeNewReason"}, VideoDecision: "direct"},
		SubtitleBurnIn: &bi,
	}
	p := explainStream(s)
	if p.Video != "Video: untouched (H.264 1080p)" {
		t.Fatalf("video = %q", p.Video)
	}
	if p.Audio != "Audio: transcoding TrueHD 7.1 to AAC stereo" {
		t.Fatalf("audio = %q", p.Audio)
	}
	if p.Why != "audio codec not supported by the client; some new reason" {
		t.Fatalf("why = %q", p.Why)
	}
}

func TestExplainStreamBurnedSubtitlesAndSlowSpeed(t *testing.T) {
	bi, sp := true, 0.7
	p := explainStream(providers.Session{
		Method:         providers.MethodTranscode,
		Source:         providers.StreamInfo{VideoCodec: "hevc", Height: 2160, HDR: "HDR10"},
		Output:         &providers.StreamInfo{VideoCodec: "h264", Height: 1080},
		Transcode:      &providers.TranscodeInfo{Speed: &sp},
		SubtitleBurnIn: &bi,
	})
	for _, want := range []string{"Video: transcoding HEVC 4K HDR10 to H.264 1080p"} {
		if p.Video != want {
			t.Fatalf("video = %q", p.Video)
		}
	}
	if p.Why != "subtitles are burned in" || !strings.Contains(p.Speed, "too slow") || !strings.Contains(p.Subtitles, "burned") {
		t.Fatalf("parts = %+v", p)
	}
}

func TestTranscodeEmbedExplainsEachSession(t *testing.T) {
	ev := sampleEvent(TrigTranscodes, time.Now())
	out := render(Template{}, ev, nil, true)
	e := out.Discord.Embeds[0]
	if strings.Contains(e.Description, "\n") {
		t.Fatalf("description should be the summary line only: %q", e.Description)
	}
	var found bool
	for _, f := range e.Fields {
		if strings.Contains(f.Name, "sample-user") && strings.Contains(f.Value, "Why: audio codec not supported") && strings.Contains(f.Value, "Audio: transcoding TrueHD") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no per-session explanation in %+v", e.Fields)
	}
	if !strings.Contains(out.Body, "Why: audio codec not supported") {
		t.Fatalf("plain body lacks the reason: %q", out.Body)
	}
}

func TestDownscaleFilterKeepsOnly4KVideoTranscodedTo1080p(t *testing.T) {
	c := Conditions{MinSourceHeight: 2000, MaxOutputHeight: 1080}
	cases := []struct {
		name          string
		src, out      int
		videoTC, want bool
	}{
		{"4K to 1080p video transcode", 2160, 1080, true, true},
		{"4K to 720p also counts", 2160, 720, true, true},
		{"4K audio-only transcode", 2160, 2160, false, false},
		{"4K to 4K re-encode", 2160, 2160, true, false},
		{"1080p to 720p", 1080, 720, true, false},
		{"delivered height unknown", 2160, 0, true, false},
	}
	for _, tc := range cases {
		if got := c.downscales(tc.src, tc.out, tc.videoTC); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
	if !(&Conditions{}).downscales(0, 0, false) {
		t.Error("an unset filter must pass everything")
	}
}

func TestTranscodesForAppliesTheDownscaleFilter(t *testing.T) {
	mk := func(user string, srcH, outH int, vd string) sessions.LiveSession {
		return sessions.LiveSession{Session: providers.Session{UserName: user, Method: providers.MethodTranscode,
			Source: providers.StreamInfo{Height: srcH, VideoCodec: "hevc"}, Output: &providers.StreamInfo{Height: outH, VideoCodec: "h264"},
			Transcode: &providers.TranscodeInfo{VideoDecision: vd}}}
	}
	snap := &sessions.ServerSnapshot{ServerName: "S", Sessions: []sessions.LiveSession{
		mk("a", 2160, 1080, "transcode"), mk("b", 1080, 720, "transcode"), mk("c", 2160, 2160, "direct"),
	}}
	if n, l := transcodesFor(snap, Conditions{}); n != 3 || len(l) != 3 {
		t.Fatalf("unfiltered = %d", n)
	}
	n, l := transcodesFor(snap, Conditions{MinSourceHeight: 2000, MaxOutputHeight: 1080})
	if n != 1 || l[0].(map[string]any)["User"] != "a" {
		t.Fatalf("filtered = %d %+v", n, l)
	}
}

func TestPlayEventDownscaleFilter(t *testing.T) {
	p := sessions.PlaySummary{PlayID: 1, ServerID: 1, UserName: "u", Method: "transcode",
		Source: providers.StreamInfo{Height: 2160, VideoCodec: "hevc"}, Output: &providers.StreamInfo{Height: 1080, VideoCodec: "h264"}}
	c := Conditions{MinSourceHeight: 2000, MaxOutputHeight: 1080}
	if !c.match(playEvent(TrigPlayStarted, p, time.Now())) {
		t.Fatal("4K to 1080p should match")
	}
	p.Output = &providers.StreamInfo{Height: 2160, VideoCodec: "h264"}
	if c.match(playEvent(TrigPlayStarted, p, time.Now())) {
		t.Fatal("4K to 4K must not match")
	}
}
