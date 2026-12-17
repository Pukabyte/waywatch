package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
)

// Message is pre-rendered content for a delivery that is not driven by a
// rule, such as a scheduled report. The caller renders it; the channel's
// driver only formats and sends it. Messages skip rules, conditions,
// deduplication, cooldowns and quiet hours, but they use the same drivers,
// SSRF-safe client, secret handling, error redaction and delivery log as
// rule notifications.
type Message struct {
	// Kind names the message type, for example "scheduled_report". It is
	// recorded as the trigger in the delivery log and sent as the generic
	// webhook's trigger and X-Waywatch-Event header.
	Kind string
	// Title is a single line; it becomes the email subject.
	Title string
	// Text is the plain-text body used by chat channels and as the email's
	// text/plain part. It must not contain channel markup: values are
	// escaped for the channel (Slack, Telegram) before sending.
	Text string
	// Fields are short highlights. Discord shows them as embed fields
	// below Lead; other channels rely on Text, which should already
	// contain them.
	Fields []MessageField
	// Lead is the Discord embed description used together with Fields.
	// Empty uses Text.
	Lead string
	// HTML is a complete, self-contained HTML document. Email channels send
	// it as the text/html alternative; other channels ignore it.
	HTML string
	// Inline lists images that HTML references as "cid:<ContentID>". They
	// are attached to email as inline parts.
	Inline []InlineImage
	// ServerID ties the message to one server (0 = not tied to a server).
	// In-app notifications are visible to accounts that may see that
	// server; with 0 they are visible to every account with
	// notifications.view, so InAppText should not reveal server data then.
	ServerID   int64
	ServerName string
	// InAppText is the body stored for in-app channels. Empty uses Text.
	InAppText string
	// Data is sent as the generic webhook's "data" object.
	Data map[string]any
	// At is when the message was produced (default: now).
	At time.Time
}

// MessageField is one highlight of a Message.
type MessageField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// InlineImage is an image embedded in an HTML email.
type InlineImage struct {
	ContentID   string // without angle brackets
	ContentType string // for example image/png
	Data        []byte
}

// MessageResult is the outcome of delivering a Message to one channel.
type MessageResult struct {
	ChannelID   int64  `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	ChannelKind string `json:"channel_kind"`
	OK          bool   `json:"ok"`
	Status      string `json:"status"` // sent, failed, suppressed or dropped
	Attempts    int    `json:"attempts"`
	Error       string `json:"error,omitempty"`
	DeliveryID  int64  `json:"delivery_id,omitempty"`
}

// Message limits.
const (
	maxMessageHTML   = 1 << 20
	maxMessageInline = 256 << 10
)

func (m *Message) validate() error {
	if strings.TrimSpace(m.Kind) == "" || len(m.Kind) > 64 {
		return errors.New("message kind is required")
	}
	if strings.TrimSpace(m.Title) == "" {
		return errors.New("message title is required")
	}
	if len(m.HTML) > maxMessageHTML {
		return fmt.Errorf("message HTML exceeds %d bytes", maxMessageHTML)
	}
	total := 0
	for _, im := range m.Inline {
		total += len(im.Data)
		if im.ContentID == "" || strings.ContainsAny(im.ContentID, "<>\r\n \"") || !strings.HasPrefix(im.ContentType, "image/") {
			return errors.New("invalid inline image")
		}
	}
	if total > maxMessageInline {
		return fmt.Errorf("inline images exceed %d bytes", maxMessageInline)
	}
	return nil
}

// renderMessage turns a Message into the driver input for one channel.
func renderMessage(m *Message, drv driver) *Rendered {
	esc := drv.escape
	at := m.At
	if at.IsZero() {
		at = time.Now()
	}
	data := map[string]any{}
	for k, v := range m.Data {
		data[k] = v
	}
	ev := &Event{Trigger: Trigger(m.Kind), ServerID: m.ServerID, ServerName: m.ServerName, At: at.UTC(), Fields: data,
		Key: m.Kind, Occurrence: m.Kind}
	r := &Rendered{
		Title:    truncateRunes(esc(strings.Join(strings.Fields(m.Title), " ")), 250),
		Body:     truncateRunes(esc(strings.TrimSpace(m.Text)), 4000),
		Severity: SevInfo,
		event:    ev,
		html:     m.HTML,
		inline:   m.Inline,
	}
	if drv.discord() {
		desc := r.Body
		if strings.TrimSpace(m.Lead) != "" {
			desc = strings.TrimSpace(m.Lead)
		}
		e := discordEmbed{Title: truncateRunes(r.Title, discordTitleMax), Description: truncateRunes(desc, discordDescriptionMax),
			Color: severityColors[SevInfo], Footer: &discordFooter{Text: "Waywatch"}, Timestamp: at.UTC().Format(time.RFC3339)}
		for i, f := range m.Fields {
			if i >= maxEmbedFields {
				break
			}
			name := truncateRunes(strings.TrimSpace(f.Name), discordFieldNameMax)
			value := truncateRunes(strings.TrimSpace(f.Value), discordFieldValueMax)
			if name == "" || value == "" {
				continue // Discord rejects empty field names or values
			}
			e.Fields = append(e.Fields, discordField{Name: name, Value: value, Inline: f.Inline})
		}
		fitEmbed(&e)
		r.Discord = &discordPayload{Embeds: []discordEmbed{e}, AllowedMentions: map[string]any{"parse": []string{}}}
	}
	return r
}

// DeliverMessage sends m to one channel now, retrying retryable failures up
// to attempts times (at least 1) with the engine's backoff. It blocks until
// the message is sent, fails for good, or ctx ends, and records the outcome
// in the delivery log. Disabled channels are skipped and logged as
// suppressed. Errors never contain secrets.
func (s *Service) DeliverMessage(ctx context.Context, channelID int64, m *Message, attempts int) MessageResult {
	res := MessageResult{ChannelID: channelID}
	if err := m.validate(); err != nil {
		res.Status, res.Error = StatusFailed, err.Error()
		return res
	}
	if attempts < 1 {
		attempts = 1
	}
	if attempts > s.opts.MaxAttempts {
		attempts = s.opts.MaxAttempts
	}
	ch, err := s.Store.GetChannel(ctx, channelID)
	if err != nil {
		res.Status, res.Error = StatusFailed, "the channel no longer exists"
		if !errors.Is(err, ErrChannelNotFound) {
			res.Error = "load channel: " + err.Error()
		}
		return res
	}
	res.ChannelName, res.ChannelKind = ch.Name, string(ch.Kind)
	d := &Delivery{ChannelID: &ch.ID, ChannelName: ch.Name, ChannelKind: string(ch.Kind), Trigger: m.Kind, DedupKey: m.Kind,
		Title: m.Title, Status: StatusQueued}
	if m.ServerID > 0 {
		d.ServerID = &m.ServerID
	}
	if !ch.Enabled {
		d.Status, d.Reason = StatusSuppressed, "channel_disabled"
		res.DeliveryID, _ = s.Store.insertDelivery(dbctx(ctx), d, s.now().UnixMilli())
		res.Status, res.Error = StatusSuppressed, "the channel is disabled"
		return res
	}
	res.DeliveryID, err = s.Store.insertDelivery(dbctx(ctx), d, s.now().UnixMilli())
	if err != nil {
		s.log.Warn("write notification log", "err", err)
	}
	finish := func(status, reason, msg string) MessageResult {
		res.Status, res.OK = status, status == StatusSent
		if status != StatusSent {
			res.Error = msg
		}
		if res.DeliveryID > 0 {
			if err := s.Store.updateDelivery(dbctx(ctx), res.DeliveryID, status, reason, res.Attempts, msg, "", s.now().UnixMilli()); err != nil {
				s.log.Warn("update notification log", "err", err)
			}
		}
		return res
	}
	for {
		res.Attempts++
		err := s.deliverMessage(ctx, ch.ID, m)
		if err == nil {
			return finish(StatusSent, "", "")
		}
		if ctx.Err() != nil {
			return finish(StatusDropped, "shutdown", err.Error())
		}
		var de *deliveryError
		if !errors.As(err, &de) || !de.retryable || res.Attempts >= attempts {
			return finish(StatusFailed, "", err.Error())
		}
		if de.retryAfter > s.opts.MaxRetryAfter {
			return finish(StatusFailed, "rate_limited", err.Error()+fmt.Sprintf(" (asked to wait %s, longer than the %s limit)",
				de.retryAfter.Round(time.Second), s.opts.MaxRetryAfter))
		}
		if res.DeliveryID > 0 {
			_ = s.Store.updateDelivery(dbctx(ctx), res.DeliveryID, StatusRetrying, "", res.Attempts, err.Error(), "", s.now().UnixMilli())
		}
		t := time.NewTimer(s.backoff(res.Attempts, de.retryAfter))
		select {
		case <-ctx.Done():
			t.Stop()
			return finish(StatusDropped, "shutdown", err.Error())
		case <-t.C:
		}
	}
}

// deliverMessage performs one attempt.
func (s *Service) deliverMessage(ctx context.Context, channelID int64, m *Message) error {
	ch, drv, sec, err := s.Store.channelDriver(ctx, channelID)
	if err != nil {
		if errors.Is(err, ErrChannelNotFound) {
			return permanentf("the channel was deleted")
		}
		return permanentf("load channel: %v", err)
	}
	r := renderMessage(m, drv)
	if ch.Kind == KindInApp {
		if m.InAppText != "" {
			r.Body = truncateRunes(strings.TrimSpace(m.InAppText), 4000)
		}
		n, err := s.Store.insertInApp(dbctx(ctx), 0, channelID, r, s.now().UnixMilli())
		if err != nil {
			return retryablef(0, "store in-app notification: %v", err)
		}
		var sid int64
		if n.ServerID != nil {
			sid = *n.ServerID
		}
		s.hub.Publish(events.Event{Topic: events.TopicNotification, ServerID: sid, Data: n})
		return nil
	}
	if ch.Kind == KindBrowserPush && m.InAppText != "" {
		r.Body = truncateRunes(strings.TrimSpace(m.InAppText), 4000)
	}
	sctx, cancel := context.WithTimeout(ctx, s.opts.SendTimeout)
	defer cancel()
	err = s.send(sctx, drv, r)
	if err == nil {
		return nil
	}
	var de *deliveryError
	if errors.As(err, &de) {
		return &deliveryError{msg: redact(de.msg, sec), retryable: de.retryable, retryAfter: de.retryAfter}
	}
	return permanentf("%s", redact(stripURL(err).Error(), sec))
}
