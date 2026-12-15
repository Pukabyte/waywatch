package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func sampleMessage() *Message {
	return &Message{Kind: "scheduled_report", Title: "Weekly <report>", Text: "Plays: 3\nTop user: <!channel> & co",
		Lead: "7 Dec – 13 Dec 2026", Fields: []MessageField{{Name: "Plays", Value: "3", Inline: true}, {Name: "", Value: "dropped"}},
		HTML:   "<!DOCTYPE html><html><body><img src=\"cid:logo@waywatch\"><p>Ünïcode report</p></body></html>",
		Inline: []InlineImage{{ContentID: "logo@waywatch", ContentType: "image/png", Data: []byte("\x89PNGfake")}},
		Data:   map[string]any{"report": map[string]any{"name": "Weekly"}}, At: time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)}
}

func TestDeliverMessageWebhookAndLog(t *testing.T) {
	h := newHarness(t)
	h.s.now = time.Now
	rec := newRecorder(t, 200, "", nil)
	id := h.channel("hook", KindWebhook, `{}`, map[string]string{"url": rec.srv.URL + "/in"}, nil)
	res := h.s.DeliverMessage(h.ctx, id, sampleMessage(), 3)
	if !res.OK || res.Status != StatusSent || res.Attempts != 1 || res.ChannelName != "hook" {
		t.Fatalf("result = %+v", res)
	}
	c := rec.last(t)
	if c.header.Get("X-Waywatch-Event") != "scheduled_report" {
		t.Fatalf("event header %q", c.header.Get("X-Waywatch-Event"))
	}
	var body WebhookBody
	if err := json.Unmarshal(c.body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Trigger != "scheduled_report" || body.Title != "Weekly <report>" || !strings.Contains(body.Body, "Top user") || body.Data["report"] == nil {
		t.Fatalf("webhook body = %+v", body)
	}
	log := h.deliveries(StatusSent)
	if len(log) != 1 || log[0].Trigger != "scheduled_report" || log[0].RuleID != nil {
		t.Fatalf("delivery log = %+v", log)
	}
}

func TestDeliverMessageRetriesThenFails(t *testing.T) {
	h := newHarness(t)
	h.s.now = time.Now
	h.s.opts.BackoffBase, h.s.opts.BackoffMax = time.Millisecond, 2*time.Millisecond
	rec := newRecorder(t, 503, "busy", nil)
	id := h.channel("hook", KindWebhook, `{}`, map[string]string{"url": rec.srv.URL + "/secret-path-123456"}, nil)
	res := h.s.DeliverMessage(h.ctx, id, sampleMessage(), 2)
	if res.OK || res.Status != StatusFailed || res.Attempts != 2 || !strings.Contains(res.Error, "HTTP 503") {
		t.Fatalf("result = %+v", res)
	}
	if strings.Contains(res.Error, "secret-path-123456") {
		t.Fatalf("error leaks the URL: %q", res.Error)
	}
	rec.mu.Lock()
	n := len(rec.reqs)
	rec.mu.Unlock()
	if n != 2 {
		t.Fatalf("requests = %d", n)
	}
	// A permanent failure is not retried.
	rec.status = 400
	res = h.s.DeliverMessage(h.ctx, id, sampleMessage(), 3)
	if res.Attempts != 1 || res.Status != StatusFailed {
		t.Fatalf("permanent = %+v", res)
	}
}

func TestDeliverMessageDisabledAndMissingChannel(t *testing.T) {
	h := newHarness(t)
	id := h.webhook("off")
	off := false
	ch, _ := h.s.Store.GetChannel(h.ctx, id)
	if err := h.s.Store.UpdateChannel(h.ctx, id, ChannelInput{Name: ch.Name, Kind: ch.Kind, Enabled: &off, Config: ch.Config}); err != nil {
		t.Fatal(err)
	}
	if res := h.s.DeliverMessage(h.ctx, id, sampleMessage(), 1); res.Status != StatusSuppressed || res.OK {
		t.Fatalf("disabled = %+v", res)
	}
	if res := h.s.DeliverMessage(h.ctx, 9999, sampleMessage(), 1); res.Status != StatusFailed {
		t.Fatalf("missing = %+v", res)
	}
	bad := sampleMessage()
	bad.Inline[0].ContentID = "a>b"
	if res := h.s.DeliverMessage(h.ctx, id, bad, 1); res.Status != StatusFailed {
		t.Fatalf("invalid inline accepted: %+v", res)
	}
}

func TestDeliverMessageInAppUsesInAppText(t *testing.T) {
	h := newHarness(t)
	id := h.channel("app", KindInApp, `{}`, nil, nil)
	m := sampleMessage()
	m.InAppText = "Open Reports to view it."
	if res := h.s.DeliverMessage(h.ctx, id, m, 1); !res.OK {
		t.Fatalf("in-app = %+v", res)
	}
	list, _, err := h.s.Store.ListInbox(h.ctx, InboxFilter{AccountID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Body != "Open Reports to view it." || list[0].ServerID != nil || list[0].Trigger != "scheduled_report" {
		t.Fatalf("inbox = %+v", list)
	}
}

func TestRenderMessageFormats(t *testing.T) {
	m := sampleMessage()
	d := mustDriver(t, KindDiscord, `{}`, map[string]string{"webhook_url": "https://discord.com/api/webhooks/1/x"})
	r := renderMessage(m, d)
	p := d.payload(r).(discordPayload)
	if len(p.Embeds) != 1 || p.Embeds[0].Description != m.Lead || len(p.Embeds[0].Fields) != 1 || p.Embeds[0].Fields[0].Name != "Plays" {
		t.Fatalf("discord = %+v", p)
	}
	if p.AllowedMentions == nil {
		t.Fatal("discord mentions must be disabled")
	}
	sl := mustDriver(t, KindSlack, `{}`, map[string]string{"webhook_url": "https://hooks.slack.com/services/x"})
	text := sl.payload(renderMessage(m, sl)).(map[string]any)["text"].(string)
	if strings.Contains(text, "<!channel>") || !strings.Contains(text, "&lt;!channel&gt; &amp; co") {
		t.Fatalf("slack text not escaped: %q", text)
	}
	tg := mustDriver(t, KindTelegram, `{"chat_id":"1","parse_mode":"HTML"}`, map[string]string{"bot_token": "1:x"})
	if txt := tg.payload(renderMessage(m, tg)).(map[string]any)["text"].(string); !strings.Contains(txt, "Weekly &lt;report&gt;") {
		t.Fatalf("telegram text not escaped: %q", txt)
	}
}

func TestEmailMessageIsMultipartWithInlineLogo(t *testing.T) {
	d := emailDriverFor(t, 25, "none", "").(*emailDriver)
	d.now = func() time.Time { return time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC) }
	r := renderMessage(sampleMessage(), d)
	from, _ := mail.ParseAddress(d.cfg.From)
	to, _ := mail.ParseAddress(d.cfg.To[0])
	raw, err := d.message(r, from, []*mail.Address{to})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q: %v", msg.Header.Get("Content-Type"), err)
	}
	if dec, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); dec != "Weekly <report>" {
		t.Fatalf("subject %q", dec)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	plain, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("first part %q", plain.Header.Get("Content-Type"))
	}
	pb, _ := io.ReadAll(quotedprintable.NewReader(plain))
	if !strings.Contains(string(pb), "Top user") {
		t.Fatalf("plain part %q", pb)
	}
	rel, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	rt, rparams, _ := mime.ParseMediaType(rel.Header.Get("Content-Type"))
	if rt != "multipart/related" {
		t.Fatalf("second part %q", rel.Header.Get("Content-Type"))
	}
	rr := multipart.NewReader(rel, rparams["boundary"])
	hp, err := rr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	hb, _ := io.ReadAll(quotedprintable.NewReader(hp))
	if !strings.HasPrefix(hp.Header.Get("Content-Type"), "text/html") || !strings.Contains(string(hb), "Ünïcode report") {
		t.Fatalf("html part %q %q", hp.Header.Get("Content-Type"), hb)
	}
	img, err := rr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if img.Header.Get("Content-ID") != "<logo@waywatch>" || img.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("image headers %v", img.Header)
	}
	ib, _ := io.ReadAll(img)
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSpace(string(ib)), "\r\n", ""))
	if err != nil || string(data) != "\x89PNGfake" {
		t.Fatalf("image data %q: %v", data, err)
	}
}

func TestEmailMessageSendsOverSMTP(t *testing.T) {
	f := startSMTP(t, false, false, nil)
	d := emailDriverFor(t, f.port(), "none", "")
	m := sampleMessage()
	m.Inline = nil
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.send(ctx, nil, renderMessage(m, d)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(f.data, "multipart/alternative") || !strings.Contains(f.data, "text/html") {
		t.Fatalf("data %q", f.data)
	}
}
