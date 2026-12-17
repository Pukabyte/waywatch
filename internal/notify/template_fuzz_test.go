package notify

import (
	"testing"
	"time"
)

// FuzzTemplateSandbox renders arbitrary template source against a sample
// event. Whatever the source, rendering must return (no hang past the
// timeout, no unrecovered panic) and never exceed the output cap.
func FuzzTemplateSandbox(f *testing.F) {
	for _, s := range []string{
		"{{.UserName}} is watching {{.Title}}",
		`{{range .Sessions}}{{.User}}{{end}}`,
		`{{printf "%999999d" 1}}`,
		`{{define "x"}}{{template "x"}}{{end}}{{template "x"}}`,
		`{{range .Sessions}}{{range .Sessions}}{{range .Sessions}}{{end}}{{end}}{{end}}`,
		`{{index . "nope"}}`, `{{slice .Title 5 1}}`, `{{call .Title}}`, "{{", "}}{{.",
	} {
		f.Add(s)
	}
	data := sampleEvent(TrigPlayStarted, time.Unix(1_700_000_000, 0)).data()
	f.Fuzz(func(t *testing.T, src string) {
		start := time.Now()
		out, err := renderString("fuzz", src, data)
		if err == nil && len(out) > maxTemplateOutput {
			t.Fatalf("output of %d bytes exceeds the cap", len(out))
		}
		if d := time.Since(start); d > renderTimeout+2*time.Second {
			t.Fatalf("rendering took %v", d)
		}
	})
}
