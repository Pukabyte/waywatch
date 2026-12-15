package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// NZBGet JSON-RPC (https://github.com/nzbgetcom/nzbget/blob/develop/docs/api/API.md,
// STATUS.md, VERSION.md, LISTGROUPS.md):
//   POST {base}/jsonrpc  {"method":"status","params":[],"id":1}
// HTTP Basic authentication. The restricted user (RestrictedUsername /
// RestrictedPassword) may call status and read the queue and is the
// recommended account. Responses: {"version":"1.1","id":1,"result":...} or
// {"error":{"name":"JSONRPCError","code":..,"message":..}}.

func init() {
	Register(&Definition{
		Kind:           "nzbget",
		Name:           "NZBGet",
		Category:       CatDownloader,
		Description:    "Usenet downloader: queue by state, download speed, data left and whether downloads are paused.",
		URLPlaceholder: "http://192.168.1.10:6789",
		Docs:           "Use the restricted user from Settings > Security (RestrictedUsername and RestrictedPassword); it can read status and the queue but not change anything.",
		Fields: []Field{
			{Key: "username", Label: "Username", Type: "string", Description: "NZBGet user, preferably the restricted user"},
			{Key: "password", Label: "Password", Type: "string", Secret: true, Description: "Password of that user"},
		},
		Stats:        []StatKey{StatDownloadsTotal, StatDownloadsActive, StatDownloadsPaused, StatDownloadRate, StatRemainingBytes, StatPaused},
		APIReference: "https://github.com/nzbgetcom/nzbget/blob/develop/docs/api/API.md",
		New: func(c Config) (Checker, error) {
			user, pass := c.Setting("username"), c.Secret("password")
			var auth func(*http.Request)
			if user != "" || pass != "" {
				auth = func(r *http.Request) { r.SetBasicAuth(user, pass) }
			}
			return &nzbget{c: newClient(c, auth)}, nil
		},
	})
}

type nzbget struct{ c *client }

type nzbRPCError struct {
	Name    string `json:"name"`
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (n *nzbget) call(ctx context.Context, method string, params []any, out any) error {
	op := "POST /jsonrpc " + method
	if params == nil {
		params = []any{}
	}
	body, _ := json.Marshal(map[string]any{"method": method, "params": params, "id": 1})
	resp, err := n.c.send(ctx, http.MethodPost, "/jsonrpc", nil, body, http.Header{"Content-Type": {"application/json"}})
	if err != nil {
		return err
	}
	if err := checkStatus(op, resp); err != nil {
		return err
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *nzbRPCError    `json:"error"`
	}
	if err := decodeJSON(op, resp, &env); err != nil {
		return err
	}
	if env.Error != nil {
		if env.Error.Code == 401 {
			return &Error{Kind: ErrUnauthorized, Op: op, Err: errors.New(truncate(env.Error.Message, 200)),
				Hint: "NZBGet denied this call to the user. Use the restricted or control user."}
		}
		return protocolErr(op, errors.New(truncate(env.Error.Message, 200)), "")
	}
	if len(env.Result) == 0 {
		return protocolErr(op, errors.New("no result in response"), "The URL answered, but not like NZBGet. Check the URL.")
	}
	if err := json.Unmarshal(env.Result, out); err != nil {
		return protocolErr(op, errors.New("unexpected result shape"), "")
	}
	return nil
}

// nzbStatus is the result of "status" (fields used). The Lo/Hi pairs exist
// since v24.2; older versions only send the deprecated 32-bit fields.
type nzbStatus struct {
	DownloadRate    *int64 `json:"DownloadRate"`
	DownloadRateLo  *int64 `json:"DownloadRateLo"`
	DownloadRateHi  *int64 `json:"DownloadRateHi"`
	RemainingSizeLo *int64 `json:"RemainingSizeLo"`
	RemainingSizeHi *int64 `json:"RemainingSizeHi"`
	RemainingSizeMB *int64 `json:"RemainingSizeMB"`
	DownloadPaused  bool   `json:"DownloadPaused"`
	ServerStandBy   bool   `json:"ServerStandBy"`
}

func hiLo(hi, lo *int64) (float64, bool) {
	if lo == nil {
		return 0, false
	}
	v := uint64(uint32(*lo))
	if hi != nil {
		v |= uint64(uint32(*hi)) << 32
	}
	return float64(v), true
}

func (n *nzbget) Check(ctx context.Context) (*Result, error) {
	var version string
	if err := n.call(ctx, "version", nil, &version); err != nil {
		return nil, err
	}
	var st nzbStatus
	if err := n.call(ctx, "status", nil, &st); err != nil {
		return nil, err
	}
	r := newResult()
	r.Product = "NZBGet"
	r.Version = version
	if v, ok := hiLo(st.DownloadRateHi, st.DownloadRateLo); ok {
		r.set(StatDownloadRate, v)
	} else if st.DownloadRate != nil {
		r.set(StatDownloadRate, float64(*st.DownloadRate))
	}
	if v, ok := hiLo(st.RemainingSizeHi, st.RemainingSizeLo); ok {
		r.set(StatRemainingBytes, v)
	} else if st.RemainingSizeMB != nil {
		r.set(StatRemainingBytes, float64(*st.RemainingSizeMB)*1024*1024)
	}
	r.set(StatPaused, b2f(st.DownloadPaused))
	state := "downloading"
	switch {
	case st.DownloadPaused:
		state = "paused"
	case st.ServerStandBy:
		state = "idle"
	}
	r.Extra = map[string]string{"state": state}

	// listgroups has no cheaper count; its parameter is deprecated and must be 0.
	var groups []struct {
		Status string `json:"Status"`
	}
	if err := n.call(ctx, "listgroups", []any{0}, &groups); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read the queue: "+Message(err))
		return r, nil
	}
	active, paused := 0, 0
	for _, g := range groups {
		switch g.Status {
		case "DOWNLOADING", "FETCHING":
			active++
		case "PAUSED":
			paused++
		}
	}
	r.set(StatDownloadsTotal, float64(len(groups)))
	r.set(StatDownloadsActive, float64(active))
	r.set(StatDownloadsPaused, float64(paused))
	return r, nil
}
