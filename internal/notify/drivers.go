package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func init() {
	register(discordSpec)
	register(slackSpec)
	register(teamsSpec)
	register(telegramSpec)
	register(gotifySpec)
	register(ntfySpec)
	register(webhookSpec)
	register(inappSpec)
	register(emailSpec)
}

// noEscape is embedded by drivers whose format needs no value escaping.
type noEscape struct{}

func (noEscape) escape(s string) string { return s }
func (noEscape) discord() bool          { return false }

// ---------------------------------------------------------------- Discord

// Discord execute-webhook: https://docs.discord.com/developers/resources/webhook
var discordSpec = &kindSpec{
	info: KindInfo{Kind: KindDiscord, Name: "Discord", Available: true,
		Docs: "Channel settings > Integrations > Webhooks > New Webhook > Copy Webhook URL.",
		Fields: []FieldSpec{
			{Key: "webhook_url", Type: "string", Required: true, Secret: true, Description: "Discord webhook URL (https://discord.com/api/webhooks/...)"},
			{Key: "username", Type: "string", Default: DefaultDiscordUsername, Description: "Display name for messages (default Waywatch)"},
			{Key: "avatar_url", Type: "string", Default: DefaultDiscordAvatar, Description: "Avatar for messages (https URL; default the Waywatch icon)"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &discordDriver{url: sec["webhook_url"]}
		return d, strictDecode(cfg, &d.cfg)
	},
}

type discordDriver struct {
	cfg struct {
		Username  string `json:"username,omitempty"`
		AvatarURL string `json:"avatar_url,omitempty"`
	}
	url string
}

func (d *discordDriver) validate() error {
	if len(d.cfg.Username) > 80 {
		return errors.New("username: at most 80 characters")
	}
	if d.cfg.AvatarURL != "" {
		if _, err := validateURL("avatar_url", d.cfg.AvatarURL, true); err != nil {
			return err
		}
	}
	_, err := validateURL("webhook_url", d.url, true)
	return err
}

func (d *discordDriver) escape(s string) string { return s } // mentions are disabled via allowed_mentions
func (d *discordDriver) discord() bool          { return true }

func (d *discordDriver) payload(r *Rendered) any {
	p := *r.Discord
	p.Username, p.AvatarURL = d.cfg.Username, d.cfg.AvatarURL
	if p.Username == "" {
		p.Username = DefaultDiscordUsername
	}
	if p.AvatarURL == "" {
		p.AvatarURL = DefaultDiscordAvatar
	}
	return p
}

func (d *discordDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	u, err := validateURL("webhook_url", d.url, false)
	if err != nil {
		return permanentf("discord: %v", err)
	}
	// wait=true makes Discord confirm the message was saved.
	q := u.Query()
	q.Set("wait", "true")
	u.RawQuery = q.Encode()
	resp, err := postJSON(ctx, hc, "discord", u.String(), nil, d.payload(r))
	if err != nil {
		return err
	}
	if resp.status/100 == 2 {
		return nil
	}
	var body struct {
		Message    string  `json:"message"`
		RetryAfter float64 `json:"retry_after"`
	}
	_ = json.Unmarshal(resp.body, &body)
	ra := time.Duration(body.RetryAfter * float64(time.Second))
	if resp.status == http.StatusNotFound {
		return permanentf("discord: HTTP 404: the webhook no longer exists; create a new one and update the channel")
	}
	return httpFailure("discord", resp, body.Message, ra)
}

// ---------------------------------------------------------------- Slack

// Slack incoming webhooks: https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/
var slackSpec = &kindSpec{
	info: KindInfo{Kind: KindSlack, Name: "Slack", Available: true,
		Docs: "Create a Slack app with Incoming Webhooks enabled and add a webhook to a channel.",
		Fields: []FieldSpec{
			{Key: "webhook_url", Type: "string", Required: true, Secret: true, Description: "Slack incoming webhook URL (https://hooks.slack.com/services/...)"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		var empty struct{}
		return &slackDriver{url: sec["webhook_url"]}, strictDecode(cfg, &empty)
	},
}

type slackDriver struct{ url string }

func (d *slackDriver) validate() error {
	_, err := validateURL("webhook_url", d.url, true)
	return err
}

// escape applies Slack's required escaping of &, < and > so values cannot
// form links or mentions such as <!channel>.
func (d *slackDriver) escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
func (d *slackDriver) discord() bool { return false }

func (d *slackDriver) payload(r *Rendered) any {
	return map[string]any{"text": truncateRunes("*"+r.Title+"*\n"+r.Body, 4000)}
}

func (d *slackDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	resp, err := postJSON(ctx, hc, "slack", d.url, nil, d.payload(r))
	if err != nil {
		return err
	}
	if resp.status == http.StatusOK {
		return nil
	}
	return httpFailure("slack", resp, excerpt(resp.body), 0)
}

// ---------------------------------------------------------------- Microsoft Teams

// Teams Workflows ("When a Teams webhook request is received") with an
// Adaptive Card. Office 365 connector webhooks were retired in May 2026.
// https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-incoming-webhook
var teamsSpec = &kindSpec{
	info: KindInfo{Kind: KindTeams, Name: "Microsoft Teams (Workflows)", Available: true,
		Docs: "In Teams, open Workflows and create a flow from the template \"Post to a channel when a webhook request is received\"; copy its URL. Legacy Office 365 connector URLs no longer work.",
		Fields: []FieldSpec{
			{Key: "webhook_url", Type: "string", Required: true, Secret: true, Description: "Workflows webhook URL"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		var empty struct{}
		return &teamsDriver{url: sec["webhook_url"]}, strictDecode(cfg, &empty)
	},
}

type teamsDriver struct {
	noEscape
	url string
}

func (d *teamsDriver) validate() error {
	_, err := validateURL("webhook_url", d.url, true)
	return err
}

func (d *teamsDriver) payload(r *Rendered) any {
	card := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.4",
		"body": []any{
			map[string]any{"type": "TextBlock", "text": r.Title, "weight": "Bolder", "size": "Medium", "wrap": true},
			map[string]any{"type": "TextBlock", "text": truncateBytes(r.Body, 20000), "wrap": true},
		},
	}
	return map[string]any{
		"type": "message",
		"attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"contentUrl":  nil,
			"content":     card,
		}},
	}
}

func (d *teamsDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	resp, err := postJSON(ctx, hc, "teams", d.url, nil, d.payload(r))
	if err != nil {
		return err
	}
	if resp.status/100 == 2 { // Workflows answer 202 Accepted
		return nil
	}
	return httpFailure("teams", resp, "", 0)
}

// ---------------------------------------------------------------- Telegram

// Telegram Bot API sendMessage: https://core.telegram.org/bots/api#sendmessage
var telegramSpec = &kindSpec{
	info: KindInfo{Kind: KindTelegram, Name: "Telegram", Available: true,
		Docs: "Create a bot with @BotFather, add it to the chat and use the chat id (negative for groups).",
		Fields: []FieldSpec{
			{Key: "bot_token", Type: "string", Required: true, Secret: true, Description: "Bot token from @BotFather"},
			{Key: "chat_id", Type: "string", Required: true, Description: "Chat id (number) or @channelusername"},
			{Key: "parse_mode", Type: "enum", Options: []any{"", "HTML", "MarkdownV2"}, Default: "", Description: "Message formatting; empty sends plain text. With HTML or MarkdownV2, values in custom templates are escaped automatically and the template's literal text must be valid markup."},
			{Key: "message_thread_id", Type: "int", Description: "Forum topic id (optional)"},
			{Key: "disable_notification", Type: "bool", Description: "Send silently"},
			{Key: "disable_link_preview", Type: "bool", Description: "Disable link previews"},
			{Key: "api_base_url", Type: "string", Default: "https://api.telegram.org", Description: "Bot API server, for a self-hosted telegram-bot-api server"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &telegramDriver{token: sec["bot_token"]}
		return d, strictDecode(cfg, &d.cfg)
	},
}

type telegramDriver struct {
	cfg struct {
		ChatID              string `json:"chat_id"`
		ParseMode           string `json:"parse_mode,omitempty"`
		MessageThreadID     int64  `json:"message_thread_id,omitempty"`
		DisableNotification bool   `json:"disable_notification,omitempty"`
		DisableLinkPreview  bool   `json:"disable_link_preview,omitempty"`
		APIBaseURL          string `json:"api_base_url,omitempty"`
	}
	token string
}

func (d *telegramDriver) validate() error {
	c := &d.cfg
	c.ChatID = strings.TrimSpace(c.ChatID)
	if c.ChatID == "" || len(c.ChatID) > 64 {
		return errors.New("chat_id is required")
	}
	switch c.ParseMode {
	case "", "HTML", "MarkdownV2":
	default:
		return errors.New("parse_mode must be empty, HTML or MarkdownV2")
	}
	if c.APIBaseURL != "" {
		if _, err := validateURL("api_base_url", c.APIBaseURL, false); err != nil {
			return err
		}
	}
	tok := strings.TrimSpace(d.token)
	if tok == "" {
		return errors.New("bot_token is required")
	}
	if strings.ContainsAny(tok, "/?#% \t\r\n") || len(tok) > 200 {
		return errors.New("bot_token contains invalid characters")
	}
	return nil
}

var mdV2Escaper = func() *strings.Replacer {
	var pairs []string
	for _, c := range "\\_*[]()~`>#+-=|{}.!" {
		pairs = append(pairs, string(c), "\\"+string(c))
	}
	return strings.NewReplacer(pairs...)
}()

func (d *telegramDriver) escape(s string) string {
	switch d.cfg.ParseMode {
	case "HTML":
		return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	case "MarkdownV2":
		return mdV2Escaper.Replace(s)
	}
	return s
}
func (d *telegramDriver) discord() bool { return false }

func (d *telegramDriver) payload(r *Rendered) any {
	p := map[string]any{"chat_id": d.cfg.ChatID, "text": truncateRunes(r.Title+"\n\n"+r.Body, 4096)}
	if d.cfg.ParseMode != "" {
		p["parse_mode"] = d.cfg.ParseMode
	}
	if d.cfg.MessageThreadID != 0 {
		p["message_thread_id"] = d.cfg.MessageThreadID
	}
	if d.cfg.DisableNotification {
		p["disable_notification"] = true
	}
	if d.cfg.DisableLinkPreview {
		p["link_preview_options"] = map[string]any{"is_disabled": true}
	}
	return p
}

func (d *telegramDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	base := strings.TrimRight(d.cfg.APIBaseURL, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	resp, err := postJSON(ctx, hc, "telegram", base+"/bot"+strings.TrimSpace(d.token)+"/sendMessage", nil, d.payload(r))
	if err != nil {
		return err
	}
	var body struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	_ = json.Unmarshal(resp.body, &body)
	if resp.status == http.StatusOK && body.OK {
		return nil
	}
	return httpFailure("telegram", resp, body.Description, time.Duration(body.Parameters.RetryAfter)*time.Second)
}

// ---------------------------------------------------------------- Gotify

// Gotify: POST /message with X-Gotify-Key. https://gotify.net/docs/pushmsg
var gotifySpec = &kindSpec{
	info: KindInfo{Kind: KindGotify, Name: "Gotify", Available: true,
		Docs: "In Gotify, create an application and copy its token.",
		Fields: []FieldSpec{
			{Key: "server_url", Type: "string", Required: true, Description: "Gotify base URL, for example http://192.168.1.10:8080"},
			{Key: "token", Type: "string", Required: true, Secret: true, Description: "Application token"},
			{Key: "priority", Type: "int", Default: 5, Description: "Message priority 0-10"},
			{Key: "markdown", Type: "bool", Description: "Render the message as Markdown in Gotify clients"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &gotifyDriver{token: sec["token"]}
		d.cfg.Priority = 5
		return d, strictDecode(cfg, &d.cfg)
	},
}

type gotifyDriver struct {
	noEscape
	cfg struct {
		ServerURL string `json:"server_url"`
		Priority  int    `json:"priority"`
		Markdown  bool   `json:"markdown,omitempty"`
	}
	token string
}

func (d *gotifyDriver) validate() error {
	if _, err := validateURL("server_url", d.cfg.ServerURL, false); err != nil {
		return err
	}
	if d.cfg.Priority < 0 || d.cfg.Priority > 10 {
		return errors.New("priority must be between 0 and 10")
	}
	if strings.TrimSpace(d.token) == "" {
		return errors.New("token is required")
	}
	return nil
}

func (d *gotifyDriver) payload(r *Rendered) any {
	p := map[string]any{"title": r.Title, "message": r.Body, "priority": d.cfg.Priority}
	if d.cfg.Markdown {
		p["extras"] = map[string]any{"client::display": map[string]any{"contentType": "text/markdown"}}
	}
	return p
}

func (d *gotifyDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	u := strings.TrimRight(d.cfg.ServerURL, "/") + "/message"
	resp, err := postJSON(ctx, hc, "gotify", u, map[string]string{"X-Gotify-Key": strings.TrimSpace(d.token)}, d.payload(r))
	if err != nil {
		return err
	}
	if resp.status/100 == 2 {
		return nil
	}
	var body struct {
		ErrorDescription string `json:"errorDescription"`
	}
	_ = json.Unmarshal(resp.body, &body)
	return httpFailure("gotify", resp, body.ErrorDescription, 0)
}

// ---------------------------------------------------------------- ntfy

// ntfy JSON publishing to the server root: https://docs.ntfy.sh/publish/
var ntfySpec = &kindSpec{
	info: KindInfo{Kind: KindNtfy, Name: "ntfy", Available: true,
		Docs: "Use https://ntfy.sh or your own server. On ntfy.sh anyone who knows the topic can read it, so the topic is stored as a secret.",
		Fields: []FieldSpec{
			{Key: "server_url", Type: "string", Default: "https://ntfy.sh", Description: "ntfy server base URL"},
			{Key: "topic", Type: "string", Required: true, Secret: true, Description: "Topic name"},
			{Key: "token", Type: "string", Secret: true, Description: "Access token (tk_...), sent as a Bearer token"},
			{Key: "username", Type: "string", Description: "User name for basic authentication (instead of a token)"},
			{Key: "password", Type: "string", Secret: true, Description: "Password for basic authentication"},
			{Key: "priority", Type: "int", Description: "1 (min) to 5 (max); 0 uses the server default (3)"},
			{Key: "tags", Type: "string_list", Description: "Tags or emoji short codes"},
			{Key: "markdown", Type: "bool", Description: "Render the message as Markdown"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &ntfyDriver{sec: sec}
		return d, strictDecode(cfg, &d.cfg)
	},
}

type ntfyDriver struct {
	noEscape
	cfg struct {
		ServerURL string   `json:"server_url,omitempty"`
		Username  string   `json:"username,omitempty"`
		Priority  int      `json:"priority,omitempty"`
		Tags      []string `json:"tags,omitempty"`
		Markdown  bool     `json:"markdown,omitempty"`
	}
	sec map[string]string
}

func (d *ntfyDriver) base() string {
	if d.cfg.ServerURL == "" {
		return "https://ntfy.sh"
	}
	return strings.TrimRight(d.cfg.ServerURL, "/")
}

func (d *ntfyDriver) validate() error {
	if _, err := validateURL("server_url", d.base(), false); err != nil {
		return err
	}
	topic := d.sec["topic"]
	if topic == "" || len(topic) > 64 || strings.ContainsAny(topic, "/?#% ") {
		return errors.New("topic is required and may not contain / ? # % or spaces (at most 64 characters)")
	}
	if d.cfg.Priority < 0 || d.cfg.Priority > 5 {
		return errors.New("priority must be between 1 and 5 (or 0 for the default)")
	}
	if len(d.cfg.Tags) > 10 {
		return errors.New("at most 10 tags")
	}
	if d.sec["token"] != "" && (d.cfg.Username != "" || d.sec["password"] != "") {
		return errors.New("use either a token or a user name and password, not both")
	}
	if (d.cfg.Username == "") != (d.sec["password"] == "") {
		return errors.New("basic authentication needs both a user name and a password")
	}
	return nil
}

func (d *ntfyDriver) payload(r *Rendered) any {
	p := map[string]any{"topic": "[secret]", "title": truncateBytes(r.Title, 250), "message": truncateBytes(r.Body, 4000)}
	if d.cfg.Priority > 0 {
		p["priority"] = d.cfg.Priority
	}
	if len(d.cfg.Tags) > 0 {
		p["tags"] = d.cfg.Tags
	}
	if d.cfg.Markdown {
		p["markdown"] = true
	}
	p["icon"] = DefaultDiscordAvatar // ntfy shows it as the notification icon
	return p
}

func (d *ntfyDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	p := d.payload(r).(map[string]any)
	p["topic"] = d.sec["topic"]
	headers := map[string]string{}
	switch {
	case d.sec["token"] != "":
		headers["Authorization"] = "Bearer " + strings.TrimSpace(d.sec["token"])
	case d.cfg.Username != "":
		headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(d.cfg.Username+":"+d.sec["password"]))
	}
	resp, err := postJSON(ctx, hc, "ntfy", d.base()+"/", headers, p)
	if err != nil {
		return err
	}
	if resp.status/100 == 2 {
		return nil
	}
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(resp.body, &body)
	return httpFailure("ntfy", resp, body.Error, 0)
}

// ---------------------------------------------------------------- generic webhook

var webhookSpec = &kindSpec{
	info: KindInfo{Kind: KindWebhook, Name: "Generic webhook", Available: true,
		Docs: "POSTs a JSON document to any URL. With a signing secret, X-Waywatch-Signature carries sha256=HMAC-SHA256(secret, timestamp + \".\" + body) and X-Waywatch-Timestamp the Unix time.",
		Fields: []FieldSpec{
			{Key: "url", Type: "string", Required: true, Secret: true, Description: "Destination URL (http or https)"},
			{Key: "header_name", Type: "string", Description: "Optional extra header, for example Authorization"},
			{Key: "header_value", Type: "string", Secret: true, Description: "Value of the extra header"},
			{Key: "signing_secret", Type: "string", Secret: true, Description: "HMAC-SHA256 signing secret (optional)"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &webhookDriver{sec: sec}
		return d, strictDecode(cfg, &d.cfg)
	},
}

type webhookDriver struct {
	noEscape
	cfg struct {
		HeaderName string `json:"header_name,omitempty"`
	}
	sec map[string]string
	now func() time.Time
}

var reservedHeaders = []string{"content-type", "content-length", "host", "user-agent", "x-waywatch-signature", "x-waywatch-timestamp", "x-waywatch-event", "transfer-encoding", "connection"}

func (d *webhookDriver) validate() error {
	if _, err := validateURL("url", d.sec["url"], false); err != nil {
		return err
	}
	h := strings.TrimSpace(d.cfg.HeaderName)
	if h != "" {
		if len(h) > 100 || strings.ContainsAny(h, " :\r\n\t") || slicesContainsFold(reservedHeaders, h) {
			return errors.New("header_name is not an allowed HTTP header name")
		}
		if d.sec["header_value"] == "" {
			return errors.New("header_value is required with header_name")
		}
	}
	if strings.ContainsAny(d.sec["header_value"], "\r\n") {
		return errors.New("header_value must be a single line")
	}
	return nil
}

func slicesContainsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// WebhookBody is the generic webhook document.
type WebhookBody struct {
	Version    int            `json:"version"`
	Trigger    string         `json:"trigger"`
	Severity   string         `json:"severity"`
	Title      string         `json:"title"`
	Body       string         `json:"body"`
	ServerID   int64          `json:"server_id,omitempty"`
	ServerName string         `json:"server_name,omitempty"`
	At         time.Time      `json:"at"`
	Test       bool           `json:"test"`
	Sample     bool           `json:"sample"`
	Escalation bool           `json:"escalation"`
	Data       map[string]any `json:"data"`
}

func (d *webhookDriver) payload(r *Rendered) any {
	ev := r.event
	data := map[string]any{}
	for k, v := range ev.Fields {
		data[k] = v
	}
	return WebhookBody{Version: 1, Trigger: string(ev.Trigger), Severity: r.Severity, Title: r.Title, Body: r.Body,
		ServerID: ev.ServerID, ServerName: ev.ServerName, At: ev.At.UTC(), Test: ev.Test, Sample: ev.Sample, Escalation: ev.Escalation, Data: data}
}

func (d *webhookDriver) send(ctx context.Context, hc *http.Client, r *Rendered) error {
	b, err := json.Marshal(d.payload(r))
	if err != nil {
		return permanentf("webhook: encode payload: %v", err)
	}
	headers := map[string]string{"X-Waywatch-Event": string(r.event.Trigger)}
	if h := strings.TrimSpace(d.cfg.HeaderName); h != "" {
		headers[h] = d.sec["header_value"]
	}
	if s := d.sec["signing_secret"]; s != "" {
		now := time.Now
		if d.now != nil {
			now = d.now
		}
		ts := strconv.FormatInt(now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(s))
		mac.Write([]byte(ts + "."))
		mac.Write(b)
		headers["X-Waywatch-Timestamp"] = ts
		headers["X-Waywatch-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	resp, err := postRaw(ctx, hc, "webhook", d.sec["url"], headers, "application/json", b)
	if err != nil {
		return err
	}
	if resp.status/100 == 2 {
		return nil
	}
	return httpFailure("webhook", resp, "", 0)
}

// ---------------------------------------------------------------- in-app

var inappSpec = &kindSpec{
	info: KindInfo{Kind: KindInApp, Name: "In-app", Available: true,
		Docs:   "Shows notifications in the Waywatch web interface for every account with notifications.view that may see the server.",
		Fields: []FieldSpec{}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		var empty struct{}
		return &inappDriver{}, strictDecode(cfg, &empty)
	},
}

type inappDriver struct{ noEscape }

func (d *inappDriver) validate() error { return nil }
func (d *inappDriver) payload(r *Rendered) any {
	return map[string]any{"title": r.Title, "body": r.Body, "severity": r.Severity}
}

// send is never called: the service stores in-app notifications itself.
func (d *inappDriver) send(context.Context, *http.Client, *Rendered) error { return nil }
