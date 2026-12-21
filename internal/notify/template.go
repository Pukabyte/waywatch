package notify

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"text/template"
	"text/template/parse"
	"time"
	"unicode/utf8"
)

// Template holds a rule's custom templates. Empty strings use the trigger's
// default. All fields are Go text/template source executed in a sandbox.
type Template struct {
	Title   string           `json:"title,omitempty"`
	Body    string           `json:"body,omitempty"`
	Discord *DiscordTemplate `json:"discord,omitempty"`
}

// DiscordTemplate customizes Discord messages.
type DiscordTemplate struct {
	// Mode is embed (default), text or both.
	Mode string `json:"mode,omitempty"`
	// Content is the plain message text (text and both modes). Empty uses
	// the title and body.
	Content string         `json:"content,omitempty"`
	Embed   *EmbedTemplate `json:"embed,omitempty"`
}

// EmbedTemplate customizes the Discord embed. Empty fields use defaults.
type EmbedTemplate struct {
	Title       string               `json:"title,omitempty"`
	Description string               `json:"description,omitempty"`
	URL         string               `json:"url,omitempty"`
	Color       string               `json:"color,omitempty"` // #RRGGBB; empty = by severity
	Footer      string               `json:"footer,omitempty"`
	Fields      []EmbedFieldTemplate `json:"fields,omitempty"`
}

// EmbedFieldTemplate is one embed field.
type EmbedFieldTemplate struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// Sandbox limits.
const (
	maxTemplateSource = 4096
	maxTemplateOutput = 8192
	maxRangeDepth     = 2
	renderTimeout     = time.Second
	maxEmbedFields    = 25
)

// rangeable lists the only fields a template may range over. Ranging over
// numbers or other values could make execution unbounded.
var rangeable = map[string]bool{"Sessions": true, "Items": true}

var colorRe = regexp.MustCompile(`^#?[0-9a-fA-F]{6}$`)

// unsafeVerb matches printf width or precision above three digits, or a
// star width, which could allocate huge strings.
var unsafeVerb = regexp.MustCompile(`%[-+# 0]*(\d{4,}|\*)|\.(\d{4,}|\*)`)

// funcs is the sandboxed function map. It has no file, environment, network
// or reflection access, and overrides the risky builtins printf and call.
var funcs = template.FuncMap{
	"upper": strings.ToUpper,
	"lower": strings.ToLower,
	"trim":  strings.TrimSpace,
	"truncate": func(n int, s string) string {
		return truncateRunes(s, n)
	},
	"default": func(def string, v any) string {
		if v == nil {
			return def
		}
		if s := fmt.Sprint(v); s != "" {
			return s
		}
		return def
	},
	"join": func(sep string, list []any) string {
		parts := make([]string, 0, len(list))
		for _, v := range list {
			parts = append(parts, fmt.Sprint(v))
		}
		return strings.Join(parts, sep)
	},
	"date": func(layout string, t time.Time) string {
		if len(layout) > 64 {
			layout = layout[:64]
		}
		return t.UTC().Format(layout)
	},
	"printf": func(format string, args ...any) (string, error) {
		if len(format) > 256 || unsafeVerb.MatchString(format) {
			return "", errors.New("printf: format too long or width/precision too large")
		}
		return fmt.Sprintf(format, args...), nil
	},
	"call": func(...any) (string, error) {
		return "", errors.New("call is not available in notification templates")
	},
}

// FuncNames lists the template functions for documentation and the API.
var FuncNames = []Field{
	{"upper", "func", "upper STRING: upper case"},
	{"lower", "func", "lower STRING: lower case"},
	{"trim", "func", "trim STRING: remove surrounding white space"},
	{"truncate", "func", "truncate N STRING: at most N characters, with an ellipsis"},
	{"default", "func", "default FALLBACK VALUE: FALLBACK when VALUE is empty"},
	{"join", "func", "join SEP LIST: join a list with SEP"},
	{"date", "func", "date LAYOUT TIME: format a time in UTC with a Go layout, e.g. \"2006-01-02 15:04\""},
	{"printf", "func", "printf FORMAT ARGS...: fmt.Sprintf with widths limited to 3 digits"},
	{"Builtins", "info", "and, or, not, eq, ne, lt, le, gt, ge, len, index, slice, print, println, html, js, urlquery; range only over .Sessions and .Items; define/template/block are not allowed"},
}

// compile parses src in the sandbox and checks the tree for unbounded
// constructs.
func compile(name, src string) (*template.Template, error) {
	if len(src) > maxTemplateSource {
		return nil, fmt.Errorf("%s: template longer than %d bytes", name, maxTemplateSource)
	}
	t, err := template.New(name).Funcs(funcs).Option("missingkey=error").Parse(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(t.Templates()) > 1 {
		return nil, fmt.Errorf("%s: define and block are not allowed", name)
	}
	if t.Tree == nil || t.Root == nil {
		return t, nil
	}
	if err := checkNode(t.Root, 0); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return t, nil
}

func checkNode(n parse.Node, depth int) error {
	switch n := n.(type) {
	case nil:
		return nil
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		for _, c := range n.Nodes {
			if err := checkNode(c, depth); err != nil {
				return err
			}
		}
	case *parse.TemplateNode:
		return errors.New("the template action is not allowed")
	case *parse.IfNode:
		return checkBranch(&n.BranchNode, depth)
	case *parse.WithNode:
		return checkBranch(&n.BranchNode, depth)
	case *parse.RangeNode:
		if depth+1 > maxRangeDepth {
			return fmt.Errorf("range may be nested at most %d deep", maxRangeDepth)
		}
		if !rangeTargetAllowed(n.Pipe) {
			return errors.New("range is only allowed over .Sessions and .Items")
		}
		if err := checkNode(n.List, depth+1); err != nil {
			return err
		}
		return checkNode(n.ElseList, depth)
	}
	return nil
}

func checkBranch(b *parse.BranchNode, depth int) error {
	if err := checkNode(b.List, depth); err != nil {
		return err
	}
	return checkNode(b.ElseList, depth)
}

func rangeTargetAllowed(p *parse.PipeNode) bool {
	if p == nil || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 1 {
		return false
	}
	var idents []string
	switch a := p.Cmds[0].Args[0].(type) {
	case *parse.FieldNode:
		idents = a.Ident
	case *parse.VariableNode:
		if len(a.Ident) < 2 || a.Ident[0] != "$" {
			return false
		}
		idents = a.Ident[1:]
	default:
		return false
	}
	return len(idents) == 1 && rangeable[idents[0]]
}

// capWriter fails once more than max bytes are written, which aborts
// template execution.
type capWriter struct {
	buf bytes.Buffer
	max int
}

var errOutputTooLarge = errors.New("template output too large")

func (w *capWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.max {
		return 0, errOutputTooLarge
	}
	return w.buf.Write(p)
}

// execute runs t with a timeout and an output cap.
func execute(t *template.Template, data any) (string, error) {
	type result struct {
		s   string
		err error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if v := recover(); v != nil {
				done <- result{err: fmt.Errorf("template panicked: %v", v)}
			}
		}()
		w := &capWriter{max: maxTemplateOutput}
		err := t.Execute(w, data)
		done <- result{w.buf.String(), err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			if errors.Is(r.err, errOutputTooLarge) {
				return "", fmt.Errorf("output exceeds %d bytes", maxTemplateOutput)
			}
			return "", cleanTemplateError(r.err)
		}
		return r.s, nil
	case <-time.After(renderTimeout):
		return "", errors.New("template execution timed out")
	}
}

// cleanTemplateError shortens text/template errors.
func cleanTemplateError(err error) error {
	msg := err.Error()
	msg = strings.TrimPrefix(msg, "template: ")
	return errors.New(truncateRunes(msg, 300))
}

// renderString compiles and executes src.
func renderString(name, src string, data any) (string, error) {
	t, err := compile(name, src)
	if err != nil {
		return "", err
	}
	return execute(t, data)
}

// truncateRunes cuts s to at most n runes, ending with an ellipsis when cut.
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n == 1 {
		return "…"
	}
	return string(r[:n-1]) + "…"
}

// truncateBytes cuts s to at most n bytes on a rune boundary.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut < 0 {
		cut = 0
	}
	return s[:cut] + "…"
}

// ---------------------------------------------------------------- defaults

type defaultTemplate struct{ title, body string }

var defaults = map[Trigger]defaultTemplate{
	TrigPlayStarted: {"Playback started: {{.FullTitle}}",
		"{{.User}} started {{.FullTitle}} on {{.Device}} ({{.Client}}), server {{.ServerName}}. Method: {{.Method}}.{{if .Why}} Why: {{.Why}}.{{end}}{{if .Video}}\n- {{.Video}}{{end}}{{if .Audio}}\n- {{.Audio}}{{end}}{{if .Subtitles}}\n- {{.Subtitles}}{{end}}"},
	TrigPlayStopped: {"Playback stopped: {{.FullTitle}}",
		"{{.User}} stopped {{.FullTitle}} on {{.ServerName}} after {{.Watched}}{{if .Completion}} at {{.Completion}}{{end}}. Outcome: {{.Outcome}}."},
	TrigPlayCompleted: {"Finished: {{.FullTitle}}",
		"{{.User}} finished {{.FullTitle}} on {{.ServerName}} ({{.Watched}} watched)."},
	TrigServerOffline: {"{{if .Escalation}}Still offline: {{else}}Server offline: {{end}}{{.ServerName}}",
		"{{.ServerName}} is not reachable from Waywatch{{if .Escalation}} and has been offline for {{.OfflineFor}}{{end}}.{{if .Message}} Last error: {{.Message}}{{end}}"},
	TrigServerRestored: {"Server back online: {{.ServerName}}",
		"{{.ServerName}} is reachable again{{if .DownFor}} after {{.DownFor}} offline{{end}}."},
	TrigTranscodes: {"{{.Transcodes}} transcodes on {{.ServerName}}",
		"{{.ServerName}} is transcoding {{.Transcodes}} sessions (threshold {{.Threshold}}).{{range .Sessions}}\n- {{.User}}: {{.Title}} ({{.Client}}){{if .Why}}\n    Why: {{.Why}}{{end}}{{if .Video}}\n    {{.Video}}{{end}}{{if .Audio}}\n    {{.Audio}}{{end}}{{if .Subtitles}}\n    {{.Subtitles}}{{end}}{{if .Speed}}\n    {{.Speed}}{{end}}{{end}}"},
	TrigBandwidth: {"Bandwidth above {{.ThresholdMbps}} Mbps on {{.ServerName}}",
		"Estimated streaming bitrate on {{.ServerName}} is {{.Mbps}} Mbps across {{.Streams}} playing sessions (threshold {{.ThresholdMbps}} Mbps). This is an estimate from reported stream bitrates, not a measurement.{{range .Sessions}}\n- {{.User}}: {{.Title}} ({{.Mbps}} Mbps){{end}}"},
	TrigNewUser: {"New user on {{.ServerName}}: {{.User}}",
		"{{.User}} was seen for the first time on {{.ServerName}} (found by {{.Source}})."},
	TrigNewDevice: {"New device on {{.ServerName}}: {{.Device}}",
		"{{.User}} played on a device Waywatch has not seen before on {{.ServerName}}: {{.Device}} ({{.Client}}{{if .AppVersion}} {{.AppVersion}}{{end}})."},
	TrigTLSExpiring: {"{{if .Expired}}TLS certificate expired{{else}}TLS certificate expires in {{.DaysLeft}} days{{end}}: {{.ServerName}}",
		"The certificate presented by {{.Host}} (server {{.ServerName}}) {{if .Expired}}expired{{else}}expires{{end}} on {{date \"2006-01-02 15:04 UTC\" .NotAfter}}. Subject: {{.Subject}}. Issuer: {{.Issuer}}."},
	trigTest: {"Waywatch test notification",
		"This is a test message from Waywatch for the channel \"{{.ChannelName}}\". If you can read it, the channel works."},
}

const defaultFooter = "Waywatch · {{.ServerName}}"

// Discord shows these unless the channel sets its own name and avatar. The
// avatar is fetched by Discord from this public address, never by Waywatch.
const (
	DefaultDiscordUsername = "Waywatch"
	DefaultDiscordAvatar   = "https://raw.githubusercontent.com/TaakoOfficial/waywatch/main/docs/images/icon.png"
)

var severityEmoji = map[string]string{
	SevInfo:     "ℹ️",
	SevSuccess:  "✅",
	SevWarning:  "⚠️",
	SevCritical: "🔴",
}

var severityColors = map[string]int{
	SevInfo:     0x3498DB,
	SevSuccess:  0x2ECC71,
	SevWarning:  0xF1C40F,
	SevCritical: 0xE74C3C,
}

// ---------------------------------------------------------------- rendering

// Rendered is the output of a template set for one channel.
type Rendered struct {
	Title    string          `json:"title"`
	Body     string          `json:"body"`
	Severity string          `json:"severity"`
	Discord  *discordPayload `json:"-"`
	// Notes lists template problems that were worked around (for example a
	// failing custom template replaced by the default).
	Notes []string `json:"notes,omitempty"`
	event *Event
	// html and inline are set for pre-rendered messages (see Message); only
	// the email driver uses them.
	html   string
	inline []InlineImage
}

// escapeData returns a deep copy of data with every string passed through
// esc. Custom templates get escaped data so user-controlled values (titles,
// user names) cannot inject markup into the channel's format.
func escapeData(v any, esc func(string) string) any {
	switch x := v.(type) {
	case string:
		return esc(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = escapeData(val, esc)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = escapeData(val, esc)
		}
		return out
	default:
		return v
	}
}

func identity(s string) string { return s }

// renderer executes a rule's templates for one event and one channel format.
type renderer struct {
	ev      *Event
	raw     map[string]any
	escaped map[string]any
	esc     func(string) string
	notes   []string
}

func newRenderer(ev *Event, esc func(string) string) *renderer {
	if esc == nil {
		esc = identity
	}
	raw := ev.data()
	return &renderer{ev: ev, raw: raw, escaped: escapeData(raw, esc).(map[string]any), esc: esc}
}

// field renders a custom template when set (with escaped data) and falls
// back to the default (rendered with raw data, then escaped as a whole).
func (r *renderer) field(name, custom, def string, limit int) string {
	if strings.TrimSpace(custom) != "" {
		out, err := renderString(name, custom, r.escaped)
		if err == nil {
			return truncateRunes(strings.TrimSpace(out), limit)
		}
		r.notes = append(r.notes, fmt.Sprintf("custom %s template failed (%v); the default was used", name, err))
	}
	if def == "" {
		return ""
	}
	out, err := renderString(name, def, r.raw)
	if err != nil {
		// Defaults are tested; this only happens on programming errors.
		r.notes = append(r.notes, fmt.Sprintf("default %s template failed: %v", name, err))
		return ""
	}
	return truncateRunes(r.esc(strings.TrimSpace(out)), limit)
}

// render produces title and body (and the Discord payload when discord is
// true) for ev. esc escapes values for the channel's markup.
func render(tpl Template, ev *Event, esc func(string) string, discord bool) *Rendered {
	def := defaults[ev.Trigger]
	r := newRenderer(ev, esc)
	out := &Rendered{Severity: ev.severity(), event: ev}
	out.Title = r.field("title", tpl.Title, def.title, 250)
	out.Body = r.field("body", tpl.Body, def.body, 4000)
	if ev.Test || ev.Sample {
		out.Title = "[Test] " + out.Title
	}
	if discord {
		out.Discord = r.discord(tpl.Discord, out)
	}
	if out.Title == "" {
		out.Title = triggerName(ev.Trigger)
	}
	out.Notes = r.notes
	return out
}

// ---------------------------------------------------------------- Discord

type discordField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

type discordFooter struct {
	Text string `json:"text"`
}

type discordAuthor struct {
	Name    string `json:"name"`
	IconURL string `json:"icon_url,omitempty"`
}

type discordEmbed struct {
	Author      *discordAuthor `json:"author,omitempty"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	URL         string         `json:"url,omitempty"`
	Color       int            `json:"color"`
	Fields      []discordField `json:"fields,omitempty"`
	Footer      *discordFooter `json:"footer,omitempty"`
	Timestamp   string         `json:"timestamp,omitempty"`
}

type discordPayload struct {
	Content         string         `json:"content,omitempty"`
	Username        string         `json:"username,omitempty"`
	AvatarURL       string         `json:"avatar_url,omitempty"`
	Embeds          []discordEmbed `json:"embeds,omitempty"`
	AllowedMentions map[string]any `json:"allowed_mentions"`
}

// Discord limits (https://docs.discord.com/developers/resources/message).
const (
	discordContentMax     = 2000
	discordTitleMax       = 256
	discordDescriptionMax = 4096
	discordFieldNameMax   = 256
	discordFieldValueMax  = 1024
	discordFooterMax      = 2048
	discordEmbedTotalMax  = 6000
)

func (r *renderer) discord(dt *DiscordTemplate, base *Rendered) *discordPayload {
	if dt == nil {
		dt = &DiscordTemplate{}
	}
	mode := dt.Mode
	if mode == "" {
		mode = "embed"
	}
	p := &discordPayload{AllowedMentions: map[string]any{"parse": []string{}}}
	if mode == "text" || mode == "both" {
		content := ""
		if strings.TrimSpace(dt.Content) != "" {
			content = r.field("discord content", dt.Content, "", discordContentMax)
		}
		if content == "" {
			content = base.Title + "\n" + base.Body
		}
		p.Content = truncateRunes(content, discordContentMax)
	}
	if mode == "embed" || mode == "both" {
		et := dt.Embed
		if et == nil {
			et = &EmbedTemplate{}
		}
		e := discordEmbed{
			Timestamp: r.ev.At.UTC().Format(time.RFC3339),
			Author:    &discordAuthor{Name: DefaultDiscordUsername, IconURL: DefaultDiscordAvatar},
		}
		e.Title = base.Title
		if et.Title == "" && severityEmoji[base.Severity] != "" {
			e.Title = severityEmoji[base.Severity] + " " + base.Title
		}
		if et.Title != "" {
			e.Title = r.field("embed title", et.Title, "", discordTitleMax)
			if r.ev.Test || r.ev.Sample {
				e.Title = "[Test] " + e.Title
			}
		}
		e.Title = truncateRunes(e.Title, discordTitleMax)
		e.Description = base.Body
		if et.Description != "" {
			e.Description = r.field("embed description", et.Description, "", discordDescriptionMax)
		}
		e.Description = truncateRunes(e.Description, discordDescriptionMax)
		if et.URL != "" {
			u := r.field("embed url", et.URL, "", 2000)
			if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
				e.URL = u
			}
		}
		e.Color = severityColors[base.Severity]
		if colorRe.MatchString(et.Color) {
			var c int
			_, _ = fmt.Sscanf(strings.TrimPrefix(et.Color, "#"), "%x", &c)
			e.Color = c
		}
		footer := r.field("embed footer", et.Footer, defaultFooter, discordFooterMax)
		if r.ev.ServerName == "" && et.Footer == "" {
			footer = "Waywatch"
		}
		if footer != "" {
			e.Footer = &discordFooter{Text: footer}
		}
		if len(et.Fields) == 0 {
			// Default highlights; a custom field list replaces them.
			e.Fields = r.defaultFields(&e, et.Description == "" && dt.Content == "")
		}
		for i, f := range et.Fields {
			if i >= maxEmbedFields {
				break
			}
			name := r.field(fmt.Sprintf("embed field %d name", i+1), f.Name, "", discordFieldNameMax)
			value := r.field(fmt.Sprintf("embed field %d value", i+1), f.Value, "", discordFieldValueMax)
			if strings.TrimSpace(name) == "" || strings.TrimSpace(value) == "" {
				continue // Discord rejects empty field names or values
			}
			e.Fields = append(e.Fields, discordField{Name: name, Value: value, Inline: f.Inline})
		}
		fitEmbed(&e)
		p.Embeds = []discordEmbed{e}
	}
	if p.Content == "" && len(p.Embeds) == 0 {
		p.Content = truncateRunes(base.Title, discordContentMax)
	}
	return p
}

// providerName is the display name of a provider id ("emby" becomes "Emby").
func providerName(p string) string {
	if p == "" {
		return ""
	}
	return strings.ToUpper(p[:1]) + p[1:]
}

func embedSize(e *discordEmbed) int {
	n := utf8.RuneCountInString(e.Title) + utf8.RuneCountInString(e.Description)
	for _, f := range e.Fields {
		n += utf8.RuneCountInString(f.Name) + utf8.RuneCountInString(f.Value)
	}
	if e.Footer != nil {
		n += utf8.RuneCountInString(e.Footer.Text)
	}
	return n
}

// fitEmbed keeps the embed within Discord's 6000-character total by
// shortening the description, then dropping fields from the end.
func fitEmbed(e *discordEmbed) {
	over := embedSize(e) - discordEmbedTotalMax
	if over <= 0 {
		return
	}
	dl := utf8.RuneCountInString(e.Description)
	keep := int(math.Max(0, float64(dl-over)))
	e.Description = truncateRunes(e.Description, keep)
	for embedSize(e) > discordEmbedTotalMax && len(e.Fields) > 0 {
		e.Fields = e.Fields[:len(e.Fields)-1]
	}
	if embedSize(e) > discordEmbedTotalMax && e.Footer != nil {
		e.Footer = nil
	}
}

// ---------------------------------------------------------------- validation

// Validate compiles every template in t and renders it against the sample
// event of trigger, for every escaping mode, so typos in field names are
// reported when the rule is saved rather than when it fires.
func (t *Template) Validate(trigger Trigger) error {
	if t.Discord != nil {
		switch t.Discord.Mode {
		case "", "embed", "text", "both":
		default:
			return errors.New("discord.mode must be embed, text or both")
		}
		if e := t.Discord.Embed; e != nil {
			if e.Color != "" && !colorRe.MatchString(e.Color) {
				return errors.New("discord.embed.color must be a #RRGGBB colour")
			}
			if len(e.Fields) > maxEmbedFields {
				return fmt.Errorf("discord.embed.fields: at most %d fields", maxEmbedFields)
			}
		}
	}
	srcs := map[string]string{"title": t.Title, "body": t.Body}
	if t.Discord != nil {
		srcs["discord.content"] = t.Discord.Content
		if e := t.Discord.Embed; e != nil {
			srcs["discord.embed.title"] = e.Title
			srcs["discord.embed.description"] = e.Description
			srcs["discord.embed.url"] = e.URL
			srcs["discord.embed.footer"] = e.Footer
			for i, f := range e.Fields {
				srcs[fmt.Sprintf("discord.embed.fields[%d].name", i)] = f.Name
				srcs[fmt.Sprintf("discord.embed.fields[%d].value", i)] = f.Value
			}
		}
	}
	sample := sampleEvent(trigger, time.Now()).data()
	for name, src := range srcs {
		if strings.TrimSpace(src) == "" {
			continue
		}
		if _, err := renderString(name, src, sample); err != nil {
			return err
		}
	}
	return nil
}
