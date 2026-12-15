package integrations

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// qBittorrent WebUI API v2 (wiki pages "WebUI API (qBittorrent 4.1)" and
// "(qBittorrent 5.0)", WebAPI_Changelog.md, and src/webui at release-5.3.1).
//
// Authentication:
//   - API key (5.2.0+): Authorization: Bearer qbt_...
//   - Username and password: POST /api/v2/auth/login (form). Before 5.2.0
//     success is 200 "Ok." and failure 200 "Fails."; from 5.2.0 success is
//     204 and failure 401. The session cookie (SID, or QBT_SID_<port> from
//     5.2.0) is kept in a cookie jar, so its name is never hard-coded.
//   - None, when qBittorrent bypasses authentication for this address.
// Calls without a valid session return 403. Referer and Origin are not
// sent: when present they must match the Host header.

func init() {
	Register(&Definition{
		Kind:           "qbittorrent",
		Name:           "qBittorrent",
		Category:       CatDownloader,
		Description:    "Torrent client: connection status, transfer speeds, and torrents downloading or in error.",
		URLPlaceholder: "http://192.168.1.10:8080",
		Docs: "Use an API key (qBittorrent 5.2 or later, Options > Web UI) or the Web UI username and password. " +
			"If Docker remaps the Web UI port, disable host header validation or use the same port, or qBittorrent answers 401.",
		Fields: []Field{
			{Key: "api_key", Label: "API key", Type: "string", Secret: true, Description: "API key (qBittorrent 5.2 or later). Leave empty to sign in with a username and password."},
			{Key: "username", Label: "Username", Type: "string", Description: "Web UI username"},
			{Key: "password", Label: "Password", Type: "string", Secret: true, Description: "Web UI password"},
		},
		Stats:        []StatKey{StatDownloadRate, StatUploadRate, StatDownloadsTotal, StatDownloadsActive, StatDownloadsPaused, StatDownloadsErrored},
		APIReference: "https://github.com/qbittorrent/qBittorrent/wiki/WebUI-API-(qBittorrent-5.0)",
		New: func(c Config) (Checker, error) {
			jar, _ := cookiejar.New(nil)
			hc := *c.HTTP // copy: the jar belongs to this checker only
			hc.Jar = jar
			c.HTTP = &hc
			q := &qbittorrent{key: c.Secret("api_key"), user: c.Setting("username"), pass: c.Secret("password")}
			q.c = newClient(c, func(r *http.Request) {
				if q.key != "" {
					r.Header.Set("Authorization", "Bearer "+q.key)
				}
			})
			return q, nil
		},
	})
}

type qbittorrent struct {
	c               *client
	key, user, pass string
	mu              sync.Mutex // serialises sign-in
}

func (q *qbittorrent) login(ctx context.Context) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	op := "POST /api/v2/auth/login"
	form := url.Values{"username": {q.user}, "password": {q.pass}}
	resp, err := q.c.send(ctx, http.MethodPost, "/api/v2/auth/login", nil, []byte(form.Encode()),
		http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/plain"}})
	if err != nil {
		return err
	}
	body := strings.TrimSpace(string(resp.body))
	switch {
	case resp.status == http.StatusForbidden:
		return &Error{Kind: ErrUnauthorized, Op: op, Status: resp.status,
			Hint: "qBittorrent has banned this address after too many failed sign-ins. Wait, or restart qBittorrent, then check the credentials."}
	case resp.status == http.StatusUnauthorized || (resp.status == http.StatusOK && body == "Fails."):
		return &Error{Kind: ErrUnauthorized, Op: op, Status: resp.status,
			Hint: "qBittorrent rejected the username or password. If the Web UI port is remapped (Docker), host header validation can also cause this."}
	case resp.status == http.StatusNoContent || (resp.status == http.StatusOK && body == "Ok."):
		return nil
	}
	if err := checkStatus(op, resp); err != nil {
		return err
	}
	return protocolErr(op, errors.New("unexpected sign-in response"), "The URL answered, but not like qBittorrent's Web UI. Check the URL.")
}

// get performs an authenticated GET, signing in again once on 403 when a
// username and password are configured.
func (q *qbittorrent) get(ctx context.Context, path string, query url.Values) (*response, error) {
	resp, err := q.c.send(ctx, http.MethodGet, path, query, nil, nil)
	if err != nil {
		return nil, err
	}
	if resp.status == http.StatusForbidden && q.key == "" && (q.user != "" || q.pass != "") {
		if err := q.login(ctx); err != nil {
			return nil, err
		}
		if resp, err = q.c.send(ctx, http.MethodGet, path, query, nil, nil); err != nil {
			return nil, err
		}
	}
	if err := checkStatus("GET "+path, resp); err != nil {
		var e *Error
		if errors.As(err, &e) && e.Kind == ErrUnauthorized {
			if q.key != "" {
				e.Hint = "qBittorrent rejected the API key. API keys need qBittorrent 5.2 or later."
			} else if q.user == "" {
				e.Hint = "qBittorrent requires a sign-in. Enter an API key or the Web UI username and password."
			}
		}
		return nil, err
	}
	return resp, nil
}

type qbTransfer struct {
	DLSpeed          *float64 `json:"dl_info_speed"`
	UPSpeed          *float64 `json:"up_info_speed"`
	ConnectionStatus string   `json:"connection_status"` // connected, firewalled, disconnected
}

// Torrent states counted as downloading or paused (wiki "Get torrent list";
// 5.x renamed pausedDL to stoppedDL).
var (
	qbActive = map[string]bool{"downloading": true, "forcedDL": true, "metaDL": true, "forcedMetaDL": true, "stalledDL": true}
	qbPaused = map[string]bool{"pausedDL": true, "stoppedDL": true}
)

func (q *qbittorrent) Check(ctx context.Context) (*Result, error) {
	resp, err := q.get(ctx, "/api/v2/app/version", nil)
	if err != nil {
		return nil, err
	}
	version := strings.TrimPrefix(strings.TrimSpace(string(resp.body)), "v")
	if len(version) > 40 || strings.ContainsAny(version, "<{") {
		return nil, protocolErr("GET /api/v2/app/version", errors.New("unexpected response"), "The URL answered, but not like qBittorrent's Web UI. Check the URL.")
	}
	r := newResult()
	r.Product = "qBittorrent"
	r.Version = version

	tresp, err := q.get(ctx, "/api/v2/transfer/info", nil)
	if err != nil {
		return nil, err
	}
	var t qbTransfer
	if err := decodeJSON("GET /api/v2/transfer/info", tresp, &t); err != nil {
		return nil, err
	}
	setPtr(r, StatDownloadRate, t.DLSpeed)
	setPtr(r, StatUploadRate, t.UPSpeed)
	r.Extra = map[string]string{"connection": truncate(t.ConnectionStatus, 20)}
	switch t.ConnectionStatus {
	case "disconnected":
		r.issue(HealthWarning, "qBittorrent", "qBittorrent is disconnected from the network.")
	case "firewalled":
		r.issue(HealthWarning, "qBittorrent", "qBittorrent reports that its listening port is firewalled; incoming peer connections fail.")
	}

	// Total count (qBittorrent 4.6.1+, plain text).
	if cresp, err := q.get(ctx, "/api/v2/torrents/count", nil); err == nil {
		if n, perr := strconv.Atoi(strings.TrimSpace(string(cresp.body))); perr == nil && n >= 0 {
			r.set(StatDownloadsTotal, float64(n))
		}
	}
	// Incomplete torrents and errored torrents are usually few, so these
	// lists stay small; only the state field is decoded.
	var incomplete []struct {
		State string `json:"state"`
	}
	if dresp, err := q.get(ctx, "/api/v2/torrents/info", url.Values{"filter": {"downloading"}}); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read downloading torrents: "+Message(err))
	} else if err := decodeJSON("GET /api/v2/torrents/info", dresp, &incomplete); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read downloading torrents: "+Message(err))
	} else {
		active, paused := 0, 0
		for _, t := range incomplete {
			switch {
			case qbActive[t.State]:
				active++
			case qbPaused[t.State]:
				paused++
			}
		}
		r.set(StatDownloadsActive, float64(active))
		r.set(StatDownloadsPaused, float64(paused))
	}
	var errored []struct {
		State string `json:"state"`
	}
	if eresp, err := q.get(ctx, "/api/v2/torrents/info", url.Values{"filter": {"errored"}}); err == nil &&
		decodeJSON("GET /api/v2/torrents/info", eresp, &errored) == nil {
		n := 0
		for _, t := range errored {
			if t.State == "error" || t.State == "missingFiles" {
				n++
			}
		}
		r.set(StatDownloadsErrored, float64(n))
		if n > 0 {
			r.issue(HealthWarning, "qBittorrent", strconv.Itoa(n)+" "+plural(n, "torrent is", "torrents are")+" in an error state.")
		}
	}
	return r, nil
}
