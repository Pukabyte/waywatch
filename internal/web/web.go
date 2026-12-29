// Package web serves the compiled SvelteKit frontend embedded in the binary.
//
// The frontend is built by `pnpm build` in frontend/, which writes static
// files into internal/web/dist. Unknown paths receive the SPA fallback page.
package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

//go:embed all:dist
var dist embed.FS

const fallbackName = "200.html"

// The platform MIME tables (the Windows registry, /etc/mime.types) may not
// know these, and browsers expect exact types for the PWA files.
func init() {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	_ = mime.AddExtensionType(".js", "text/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".mjs", "text/javascript; charset=utf-8")
	_ = mime.AddExtensionType(".svg", "image/svg+xml")
}

var inlineScript = regexp.MustCompile(`(?s)<script(?:\s[^>]*)?>(.*?)</script>`)

// Handler returns the UI handler, or a reverse proxy to devURL when set.
func Handler(devURL string) (http.Handler, error) {
	if devURL != "" {
		u, err := url.Parse(devURL)
		if err != nil {
			return nil, err
		}
		return httputil.NewSingleHostReverseProxy(u), nil
	}
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, err
	}
	fallback, err := fs.ReadFile(sub, fallbackName)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("The Waywatch web interface was not included in this build. Run `make frontend` and rebuild, or use the API at /api/v1.\n"))
		}), nil
	}
	return &handler{fs: sub, files: http.FileServerFS(sub), fallback: fallback, csp: buildCSP(fallback)}, nil
}

// buildCSP allows exactly the inline scripts present in the fallback page.
func buildCSP(page []byte) string {
	var hashes []string
	for _, m := range inlineScript.FindAllSubmatch(page, -1) {
		if len(bytes.TrimSpace(m[1])) == 0 {
			continue // external script tag
		}
		sum := sha256.Sum256(m[1])
		hashes = append(hashes, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self' " + strings.Join(hashes, " "),
		// Svelte transitions and ECharts set inline styles.
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:",
		"font-src 'self'",
		"connect-src 'self'",
		"manifest-src 'self'",
		"worker-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

type handler struct {
	fs       fs.FS
	files    http.Handler
	fallback []byte
	csp      string
	gz       sync.Map // path -> []byte, nil when compressing does not help
}

// serveGzip answers with a compressed copy of a text asset when the client
// accepts one. Files are embedded and never change while running, so each is
// compressed once, on first use. It reports false when the plain file must
// be served instead.
func (h *handler) serveGzip(w http.ResponseWriter, r *http.Request, p string) bool {
	switch path.Ext(p) {
	case ".js", ".mjs", ".css", ".svg", ".json", ".webmanifest":
	default:
		return false
	}
	w.Header().Add("Vary", "Accept-Encoding")
	if r.Header.Get("Range") != "" || !AcceptsGzip(r.Header.Get("Accept-Encoding")) {
		return false
	}
	v, ok := h.gz.Load(p)
	if !ok {
		raw, err := fs.ReadFile(h.fs, p)
		if err != nil {
			return false
		}
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(raw)
		_ = zw.Close()
		b := buf.Bytes()
		if len(b) >= len(raw) {
			b = nil
		}
		v, _ = h.gz.LoadOrStore(p, b)
	}
	b := v.([]byte)
	if b == nil {
		return false
	}
	w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(p)))
	w.Header().Set("Content-Encoding", "gzip")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
	return true
}

// AcceptsGzip reports whether an Accept-Encoding header allows gzip.
func AcceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") {
			q := strings.TrimPrefix(strings.ReplaceAll(params, " ", ""), "q=")
			f, err := strconv.ParseFloat(q, 64)
			return err != nil || f > 0
		}
	}
	return false
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if p != "" && p != fallbackName {
		if st, err := fs.Stat(h.fs, p); err == nil && !st.IsDir() {
			switch {
			case strings.HasPrefix(p, "_app/immutable/"):
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			case p == "service-worker.js":
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("Service-Worker-Allowed", "/")
			default:
				w.Header().Set("Cache-Control", "no-cache")
			}
			if h.serveGzip(w, r, p) {
				return
			}
			h.files.ServeHTTP(w, r)
			return
		}
		if path.Ext(p) != "" {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", h.csp)
	_, _ = w.Write(h.fallback)
}
