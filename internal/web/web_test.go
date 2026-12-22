package web

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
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

func TestAssetsAreCompressed(t *testing.T) {
	js := strings.Repeat("export const answer = 42;\n", 400)
	files := fstest.MapFS{
		"_app/x.js":  {Data: []byte(js)},
		"tiny.json":  {Data: []byte("{}")},
		"poster.png": {Data: []byte(strings.Repeat("p", 4000))},
	}
	h := &handler{fs: files, files: http.FileServerFS(files)}
	get := func(path, accept, rng string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept-Encoding", accept)
		if rng != "" {
			r.Header.Set("Range", rng)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for range 2 { // the second answer comes from the cache
		w := get("/_app/x.js", "br, gzip;q=0.8", "")
		if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" || w.Body.Len() > len(js)/10 {
			t.Fatalf("not compressed: %v, %d bytes", w.Header(), w.Body.Len())
		}
		zr, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(zr); err != nil || string(b) != js {
			t.Fatalf("does not unpack to the file: %v", err)
		}
	}
	for name, w := range map[string]*httptest.ResponseRecorder{
		"client without gzip": get("/_app/x.js", "br", ""),
		"gzip refused":        get("/_app/x.js", "gzip;q=0", ""),
		"range":               get("/_app/x.js", "gzip", "bytes=0-9"),
		"grows":               get("/tiny.json", "gzip", ""),
		"image":               get("/poster.png", "gzip", ""),
	} {
		if w.Header().Get("Content-Encoding") != "" || w.Code >= 300 {
			t.Errorf("%s: %d %v", name, w.Code, w.Header())
		}
	}
}
