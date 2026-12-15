package notify

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTemplateSandboxRejectsUnboundedConstructs(t *testing.T) {
	cases := map[string]string{
		"range over number":   `{{range 1000000000}}x{{end}}`,
		"range over field":    `{{range .PlayID}}x{{end}}`,
		"range over variable": `{{$n := 5}}{{range $n}}x{{end}}`,
		"nested too deep":     `{{range .Sessions}}{{range $.Sessions}}{{range $.Sessions}}x{{end}}{{end}}{{end}}`,
		"define":              `{{define "x"}}{{template "x"}}{{end}}`,
		"template action":     `{{template "y"}}`,
		"too long":            strings.Repeat("a", maxTemplateSource+1),
		"parse error":         `{{.User`,
	}
	for name, src := range cases {
		if _, err := compile("t", src); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := compile("t", `{{range .Sessions}}{{range $.Sessions}}{{.User}}{{end}}{{end}}`); err != nil {
		t.Errorf("two-level range over Sessions rejected: %v", err)
	}
}

func TestTemplateSandboxRuntimeLimits(t *testing.T) {
	data := sampleEvent(TrigTranscodes, time.Now()).data()
	cases := map[string]string{
		"huge printf width": `{{printf "%099999d" 1}}`,
		"star width":        `{{printf "%*d" 100000 1}}`,
		"call":              `{{call .User}}`,
		"missing key":       `{{.NoSuchField}}`,
		"output cap":        `{{range .Sessions}}{{range $.Sessions}}` + strings.Repeat("x", 3000) + `{{end}}{{end}}`,
	}
	for name, src := range cases {
		if _, err := renderString("t", src, data); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	out, err := renderString("t", `{{upper .ServerName}} {{truncate 6 "abcdefghij"}} {{printf "%5.1f" .Transcodes}} {{date "2006" .At}} {{default "none" ""}}`, data)
	if err != nil || !strings.HasPrefix(out, "SAMPLE SERVER abcde… ") || !strings.Contains(out, "none") {
		t.Fatalf("funcs: %q %v", out, err)
	}
}

func TestDefaultTemplatesRenderForEveryTrigger(t *testing.T) {
	for trig := range defaults {
		for _, esc := range []func(string) string{nil, (&slackDriver{}).escape, mdV2Escaper.Replace} {
			r := render(Template{}, sampleEvent(trig, time.Now()), esc, true)
			if len(r.Notes) > 0 || r.Title == "" || r.Body == "" || r.Discord == nil || len(r.Discord.Embeds) != 1 {
				t.Fatalf("%s: %+v", trig, r)
			}
			if strings.Contains(r.Title+r.Body, "<no value>") {
				t.Fatalf("%s: missing value in %q", trig, r.Body)
			}
		}
	}
}

func TestCustomTemplatesEscapeDataNotMarkup(t *testing.T) {
	ev := sampleEvent(TrigPlayStarted, time.Now())
	ev.Fields["User"] = "<!channel> & co"
	d := &slackDriver{}
	r := render(Template{Title: "<b>{{.User}}</b>", Body: "{{.User}}"}, ev, d.escape, false)
	if r.Title != "[Test] <b>&lt;!channel&gt; &amp; co</b>" {
		t.Fatalf("custom title %q", r.Title)
	}
	// Defaults are rendered with raw data and escaped as a whole.
	r = render(Template{}, ev, d.escape, false)
	if strings.Contains(r.Body, "<!channel>") || !strings.Contains(r.Body, "&lt;!channel&gt;") {
		t.Fatalf("default body %q", r.Body)
	}
	tg := &telegramDriver{}
	tg.cfg.ParseMode = "MarkdownV2"
	r = render(Template{}, ev, tg.escape, false)
	if !strings.Contains(r.Title, `Sample Series \- Sample Episode`) {
		t.Fatalf("markdown escaping %q", r.Title)
	}
}

func TestBrokenCustomTemplateFallsBackToDefault(t *testing.T) {
	r := render(Template{Title: "{{.Nope}}"}, sampleEvent(TrigNewUser, time.Now()), nil, false)
	if !strings.Contains(r.Title, "New user on Sample Server") || len(r.Notes) != 1 {
		t.Fatalf("%q %v", r.Title, r.Notes)
	}
}

func TestDiscordLimits(t *testing.T) {
	long := strings.Repeat("é", 5000)
	ev := sampleEvent(TrigNewUser, time.Now())
	ev.Fields["User"] = long
	fields := make([]EmbedFieldTemplate, 0, maxEmbedFields)
	for i := 0; i < maxEmbedFields; i++ {
		fields = append(fields, EmbedFieldTemplate{Name: "{{.User}}", Value: "{{.User}}"})
	}
	tpl := Template{Discord: &DiscordTemplate{Mode: "both", Content: "{{.User}}", Embed: &EmbedTemplate{
		Title: "{{.User}}", Description: "{{.User}}", Footer: "{{.User}}", Color: "#00ff00", Fields: fields}}}
	r := render(tpl, ev, nil, true)
	p := r.Discord
	if utf8.RuneCountInString(p.Content) > discordContentMax {
		t.Fatalf("content %d", utf8.RuneCountInString(p.Content))
	}
	e := p.Embeds[0]
	if utf8.RuneCountInString(e.Title) > discordTitleMax || utf8.RuneCountInString(e.Description) > discordDescriptionMax ||
		embedSize(&e) > discordEmbedTotalMax || len(e.Fields) > maxEmbedFields || e.Color != 0x00ff00 {
		t.Fatalf("title %d desc %d total %d fields %d", utf8.RuneCountInString(e.Title), utf8.RuneCountInString(e.Description), embedSize(&e), len(e.Fields))
	}
	for _, f := range e.Fields {
		if utf8.RuneCountInString(f.Name) > discordFieldNameMax || utf8.RuneCountInString(f.Value) > discordFieldValueMax {
			t.Fatal("field too long")
		}
	}
	bad := Template{Discord: &DiscordTemplate{Embed: &EmbedTemplate{Fields: make([]EmbedFieldTemplate, maxEmbedFields+1)}}}
	if err := bad.Validate(TrigNewUser); err == nil {
		t.Fatal("26 fields accepted")
	}
	if err := (&Template{Discord: &DiscordTemplate{Mode: "fancy"}}).Validate(TrigNewUser); err == nil {
		t.Fatal("bad mode accepted")
	}
}

func TestTemplateValidateCatchesFieldTypos(t *testing.T) {
	if err := (&Template{Body: "{{.Usr}}"}).Validate(TrigPlayStarted); err == nil {
		t.Fatal("typo accepted")
	}
	// Fields of another trigger are not available.
	if err := (&Template{Body: "{{.Transcodes}}"}).Validate(TrigPlayStarted); err == nil {
		t.Fatal("foreign field accepted")
	}
	if err := (&Template{Body: "{{.User}} {{range .Sessions}}{{.Title}}{{end}}"}).Validate(TrigTranscodes); err == nil {
		t.Fatal(".User is not a transcoding field")
	}
	if err := (&Template{Body: "{{range .Sessions}}{{.User}} {{.Mbps}}{{end}}"}).Validate(TrigBandwidth); err != nil {
		t.Fatal(err)
	}
}

func TestQuietHours(t *testing.T) {
	q, err := QuietHours{Enabled: true, Start: "22:00", End: "07:00", Timezone: "Europe/Berlin"}.compile()
	if err != nil {
		t.Fatal(err)
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	for _, c := range []struct {
		hh, mm int
		want   bool
	}{{21, 59, false}, {22, 0, true}, {23, 30, true}, {3, 0, true}, {6, 59, true}, {7, 0, false}, {12, 0, false}} {
		at := time.Date(2026, 7, 1, c.hh, c.mm, 0, 0, berlin).UTC()
		if q.active(at) != c.want {
			t.Errorf("%02d:%02d: got %v", c.hh, c.mm, !c.want)
		}
	}
	day, _ := QuietHours{Enabled: true, Start: "09:00", End: "17:00"}.compile()
	if !day.active(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)) || day.active(time.Date(2026, 1, 1, 18, 0, 0, 0, time.UTC)) {
		t.Fatal("daytime window in UTC")
	}
	for _, bad := range []QuietHours{
		{Enabled: true, Start: "25:00", End: "07:00"},
		{Enabled: true, Start: "07:00", End: "07:00"},
		{Enabled: true, Start: "22:00", End: "07:00", Timezone: "Mars/Olympus"},
		{Enabled: true, Start: "22:00", End: "07:00", Timezone: "Local"},
	} {
		if _, err := bad.compile(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}
