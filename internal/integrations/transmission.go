package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Transmission RPC (docs/rpc-spec.md at 4.0.6, 4.1.5 and main;
// libtransmission/rpcimpl.cc and rpc-server.cc):
//   POST {base}{rpc path, default /transmission/rpc}
// The first request is answered with 409 and an X-Transmission-Session-Id
// header, which must be sent on every later request. Optional HTTP Basic
// authentication.
//
// Transmission 4.1 (RPC 6.0.0) moved to JSON-RPC 2.0 with snake_case names
// and announces itself with X-Transmission-Rpc-Version on the 409 response.
// The older format (method + arguments, answered with result "success")
// still works there but is deprecated, so it is used only when that header
// is absent or below 6.

var rpcPath = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{0,200}$`)

func init() {
	Register(&Definition{
		Kind:           "transmission",
		Name:           "Transmission",
		Category:       CatDownloader,
		Description:    "Torrent client: transfer speeds and torrents downloading, seeding, stopped or in error.",
		URLPlaceholder: "http://192.168.1.10:9091",
		Docs:           "Enter the RPC username and password if authentication is enabled (settings.json: rpc-authentication-required).",
		Fields: []Field{
			{Key: "username", Label: "Username", Type: "string", Description: "RPC username"},
			{Key: "password", Label: "Password", Type: "string", Secret: true, Description: "RPC password"},
			{Key: "rpc_path", Label: "RPC path", Type: "string", Default: "/transmission/rpc", Placeholder: "/transmission/rpc", Description: "Path of the RPC endpoint (rpc-url + rpc)"},
		},
		Stats:        []StatKey{StatDownloadRate, StatUploadRate, StatDownloadsTotal, StatDownloadsActive, StatDownloadsSeeding, StatDownloadsPaused, StatDownloadsErrored},
		APIReference: "https://github.com/transmission/transmission/blob/main/docs/rpc-spec.md",
		Validate: func(settings map[string]any, _ map[string]string) error {
			if p, _ := settings["rpc_path"].(string); p != "" && !rpcPath.MatchString(p) {
				return errors.New("the RPC path must start with / and contain only letters, digits and . _ ~ / -")
			}
			return nil
		},
		New: func(c Config) (Checker, error) {
			user, pass := c.Setting("username"), c.Secret("password")
			var auth func(*http.Request)
			if user != "" || pass != "" {
				auth = func(r *http.Request) { r.SetBasicAuth(user, pass) }
			}
			path := c.Setting("rpc_path")
			if path == "" {
				path = "/transmission/rpc"
			}
			return &transmission{c: newClient(c, auth), path: path}, nil
		},
	})
}

type transmission struct {
	c    *client
	path string

	mu      sync.Mutex
	session string
	jsonRPC bool // server speaks JSON-RPC 2.0 (RPC version 6+)
}

// Torrent status values (rpc-spec: 0 stopped, 1 check wait, 2 checking,
// 3 download wait, 4 downloading, 5 seed wait, 6 seeding).
const (
	trStopped     = 0
	trDownloading = 4
	trSeeding     = 6
)

// call sends one RPC. method and field names are given in both forms.
func (t *transmission) call(ctx context.Context, legacyMethod, method string, args map[string]any, out any) error {
	op := "POST " + t.path + " " + method
	for attempt := 0; attempt < 2; attempt++ {
		t.mu.Lock()
		session, jsonRPC := t.session, t.jsonRPC
		t.mu.Unlock()
		var body []byte
		if jsonRPC {
			req := map[string]any{"jsonrpc": "2.0", "method": method, "id": 1}
			if args != nil {
				req["params"] = args
			}
			body, _ = json.Marshal(req)
		} else {
			req := map[string]any{"method": legacyMethod, "tag": 1}
			if args != nil {
				req["arguments"] = args
			}
			body, _ = json.Marshal(req)
		}
		hdr := http.Header{"Content-Type": {"application/json"}}
		if session != "" {
			hdr.Set("X-Transmission-Session-Id", session)
		}
		resp, err := t.c.send(ctx, http.MethodPost, t.path, nil, body, hdr)
		if err != nil {
			return err
		}
		if resp.status == http.StatusConflict {
			id := resp.header.Get("X-Transmission-Session-Id")
			if id == "" || len(id) > 200 {
				return protocolErr(op, errors.New("409 without a session id"), "The URL answered, but not like Transmission's RPC endpoint. Check the URL and RPC path.")
			}
			t.mu.Lock()
			t.session = id
			t.jsonRPC = rpcMajor(resp.header.Get("X-Transmission-Rpc-Version")) >= 6
			t.mu.Unlock()
			continue
		}
		if resp.status == http.StatusForbidden {
			return &Error{Kind: ErrUnauthorized, Op: op, Status: resp.status,
				Hint: "Transmission refused this address. Add Waywatch's address to rpc-whitelist, or wait if it blocked repeated failed sign-ins."}
		}
		if err := checkStatus(op, resp); err != nil {
			return err
		}
		return decodeRPC(op, resp, jsonRPC, out)
	}
	return protocolErr(op, errors.New("session id rejected twice"), "")
}

func rpcMajor(v string) int {
	major, _, _ := strings.Cut(strings.TrimSpace(v), ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0
	}
	return n
}

func decodeRPC(op string, resp *response, jsonRPC bool, out any) error {
	if jsonRPC {
		var env struct {
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := decodeJSON(op, resp, &env); err != nil {
			return err
		}
		if env.Error != nil {
			return protocolErr(op, errors.New(truncate(env.Error.Message, 200)), "")
		}
		if err := json.Unmarshal(env.Result, out); err != nil {
			return protocolErr(op, errors.New("unexpected result shape"), "")
		}
		return nil
	}
	var env struct {
		Result    string          `json:"result"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := decodeJSON(op, resp, &env); err != nil {
		return err
	}
	if env.Result != "success" {
		return protocolErr(op, errors.New(truncate(env.Result, 200)), "")
	}
	if err := json.Unmarshal(env.Arguments, out); err != nil {
		return protocolErr(op, errors.New("unexpected arguments shape"), "")
	}
	return nil
}

// trStats accepts both name forms of session stats.
type trStats struct {
	DownloadSpeed      *float64 `json:"download_speed"`
	UploadSpeed        *float64 `json:"upload_speed"`
	TorrentCount       *float64 `json:"torrent_count"`
	LegacyDownload     *float64 `json:"downloadSpeed"`
	LegacyUpload       *float64 `json:"uploadSpeed"`
	LegacyTorrentCount *float64 `json:"torrentCount"`
}

func first(a, b *float64) *float64 {
	if a != nil {
		return a
	}
	return b
}

func (t *transmission) Check(ctx context.Context) (*Result, error) {
	// session_get first: it also completes the session-id handshake.
	// "version" has the same name in both formats.
	var sess map[string]json.RawMessage
	if err := t.call(ctx, "session-get", "session_get", map[string]any{"fields": []string{"version"}}, &sess); err != nil {
		return nil, err
	}
	r := newResult()
	r.Product = "Transmission"
	if raw, ok := sess["version"]; ok {
		var v string
		if json.Unmarshal(raw, &v) == nil {
			r.Version = v
		}
	}
	if r.Version == "" {
		return nil, protocolErr("session_get", errors.New("no version in response"), "The URL answered, but not like Transmission. Check the URL.")
	}

	var st trStats
	if err := t.call(ctx, "session-stats", "session_stats", nil, &st); err != nil {
		return nil, err
	}
	setPtr(r, StatDownloadRate, first(st.DownloadSpeed, st.LegacyDownload))
	setPtr(r, StatUploadRate, first(st.UploadSpeed, st.LegacyUpload))
	setPtr(r, StatDownloadsTotal, first(st.TorrentCount, st.LegacyTorrentCount))

	var list struct {
		Torrents []struct {
			Status int `json:"status"`
			Error  int `json:"error"`
		} `json:"torrents"`
	}
	if err := t.call(ctx, "torrent-get", "torrent_get", map[string]any{"fields": []string{"status", "error"}}, &list); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read torrent states: "+Message(err))
		return r, nil
	}
	var active, seeding, stopped, errored int
	for _, tr := range list.Torrents {
		switch tr.Status {
		case trDownloading:
			active++
		case trSeeding:
			seeding++
		case trStopped:
			stopped++
		}
		if tr.Error != 0 {
			errored++
		}
	}
	r.set(StatDownloadsActive, float64(active))
	r.set(StatDownloadsSeeding, float64(seeding))
	r.set(StatDownloadsPaused, float64(stopped))
	r.set(StatDownloadsErrored, float64(errored))
	if errored > 0 {
		r.issue(HealthWarning, "Transmission", strconv.Itoa(errored)+" "+plural(errored, "torrent has", "torrents have")+" an error.")
	}
	return r, nil
}
