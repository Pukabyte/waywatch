package integrations

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// SABnzbd API (https://sabnzbd.org/wiki/configuration/5.3/api; field types
// from sabnzbd/api.py build_header/build_queue at tag 5.2.0):
//   GET {base}/api?mode=queue&output=json&limit=1&apikey=KEY
// The key is a query parameter, so request URLs are never logged or shown.
// A wrong or missing key returns HTTP 403 with a plain-text body.

func init() {
	Register(&Definition{
		Kind:           "sabnzbd",
		Name:           "SABnzbd",
		Category:       CatDownloader,
		Description:    "Usenet downloader: queue size, download speed, data left and whether downloads are paused.",
		URLPlaceholder: "http://192.168.1.10:8080",
		Docs:           "Config > General > Security > API Key. If you connect by host name, add it to host_whitelist under Config > Special.",
		Fields: []Field{
			{Key: "api_key", Label: "API key", Type: "string", Required: true, Secret: true, Description: "SABnzbd API key (not the NZB key)"},
		},
		Stats:        []StatKey{StatDownloadsTotal, StatDownloadRate, StatRemainingBytes, StatPaused},
		APIReference: "https://sabnzbd.org/wiki/configuration/5.3/api",
		New: func(c Config) (Checker, error) {
			return &sabnzbd{c: newClient(c, nil), key: c.Secret("api_key")}, nil
		},
	})
}

type sabnzbd struct {
	c   *client
	key string
}

// sabQueue is the queue object; numbers are mostly sent as strings.
type sabQueue struct {
	Queue *struct {
		Version   string `json:"version"`
		Status    string `json:"status"` // Paused, Downloading, Idle
		Paused    bool   `json:"paused"`
		KBPerSec  string `json:"kbpersec"` // KiB/s
		MBLeft    string `json:"mbleft"`   // MiB, excludes paused jobs
		NoOfSlots int    `json:"noofslots"`
	} `json:"queue"`
	Status *bool  `json:"status"` // false with error on in-call failures
	Error  string `json:"error"`
}

func (s *sabnzbd) Check(ctx context.Context) (*Result, error) {
	q := url.Values{"mode": {"queue"}, "output": {"json"}, "limit": {"1"}, "apikey": {s.key}}
	op := "GET /api?mode=queue"
	resp, err := s.c.send(ctx, http.MethodGet, "/api", q, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := checkStatus(op, resp); err != nil {
		var e *Error
		if errors.As(err, &e) && e.Status == http.StatusForbidden {
			e.Hint = "SABnzbd refused the request. Check the API key; if you connect by host name, add it to host_whitelist (Config > Special); and check external access (Config > General)."
		}
		return nil, err
	}
	var body sabQueue
	if err := decodeJSON(op, resp, &body); err != nil {
		return nil, err
	}
	if body.Status != nil && !*body.Status {
		return nil, protocolErr(op, errors.New(truncate(body.Error, 200)), "")
	}
	if body.Queue == nil {
		return nil, protocolErr(op, errors.New("no queue in response"), "The URL answered, but not like SABnzbd. Check the URL and any URL base.")
	}
	qu := body.Queue
	r := newResult()
	r.Product = "SABnzbd"
	r.Version = qu.Version
	r.Extra = map[string]string{"state": truncate(qu.Status, 30)}
	r.set(StatDownloadsTotal, float64(qu.NoOfSlots))
	r.set(StatPaused, b2f(qu.Paused))
	if v, ok := parseNum(qu.KBPerSec); ok {
		r.set(StatDownloadRate, v*1024)
	}
	if v, ok := parseNum(qu.MBLeft); ok {
		r.set(StatRemainingBytes, v*1024*1024)
	}
	return r, nil
}

// parseNum parses SABnzbd's numeric strings.
func parseNum(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}
