// Command fakejellyfin is a TEST FIXTURE for the end-to-end browser suite in
// e2e/. It is not a media server, it is not part of Waywatch, and nothing in
// the product imports or starts it. Passing tests against it says nothing
// about compatibility with a real Jellyfin installation.
//
// It answers the subset of the Jellyfin HTTP API that Waywatch's Jellyfin
// adapter (internal/providers/jellyfin) calls, with payloads shaped like the
// synthesized fixtures in internal/providers/jellyfin/testdata. Every path
// below /srv/{key}/ is one independent fake server, so each test can use its
// own server identity. Tests drive playback through the /control/ endpoints.
//
// Usage:
//
//	fakejellyfin [-listen 127.0.0.1:0] [-api-key KEY]
//
// The first line on stdout is "FAKE_JELLYFIN_URL=http://host:port".
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:0", "listen address (loopback only)")
	apiKey := flag.String("api-key", DefaultAPIKey, "API key every fake server accepts")
	flag.Parse()

	host, _, err := net.SplitHostPort(*listen)
	if err != nil {
		log.Fatal(err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		log.Fatal("fakejellyfin is a test fixture and only listens on a loopback address")
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("FAKE_JELLYFIN_URL=http://%s\n", ln.Addr().String())
	_ = os.Stdout.Sync()

	srv := &http.Server{Handler: New(*apiKey), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.Serve(ln))
}
