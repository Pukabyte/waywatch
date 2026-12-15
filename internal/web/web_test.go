package web

import (
	"mime"
	"strings"
	"testing"
)

func TestBuildCSPHashesInlineScriptsOnly(t *testing.T) {
	page := []byte(`<html><script type="module" src="/_app/x.js"></script><script>console.log(1)</script></html>`)
	csp := buildCSP(page)
	if strings.Count(csp, "'sha256-") != 1 {
		t.Fatalf("csp = %s", csp)
	}
	if strings.Contains(csp, "'unsafe-inline'") && strings.Contains(strings.Split(csp, ";")[1], "unsafe-inline") {
		t.Fatal("script-src allows unsafe-inline")
	}
}

func TestPWAMimeTypes(t *testing.T) {
	for ext, want := range map[string]string{".webmanifest": "application/manifest+json", ".js": "text/javascript; charset=utf-8"} {
		if got := mime.TypeByExtension(ext); got != want {
			t.Errorf("%s: %q, want %q", ext, got, want)
		}
	}
}
