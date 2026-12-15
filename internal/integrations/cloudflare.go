package integrations

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

// Cloudflare Tunnel health from the Cloudflare API (generally available):
//   GET /client/v4/accounts/{account_id}/cfd_tunnel/{tunnel_id}
//   GET /client/v4/accounts/{account_id}/cfd_tunnel/{tunnel_id}/connections
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/get/
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/subresources/connections/methods/get/
// Authentication: Authorization: Bearer <API token> with the "Cloudflare
// Tunnel Read" permission. Responses use the {success, errors, messages,
// result} envelope.

var (
	cfAccountID = regexp.MustCompile(`^[0-9a-f]{32}$`)
	cfTunnelID  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func init() {
	Register(&Definition{
		Kind:     "cloudflare_tunnel",
		Name:     "Cloudflare Tunnel",
		Category: CatMonitoring,
		Description: "Health of a Cloudflare Tunnel that publishes the media server: healthy, degraded, down or inactive, " +
			"and its edge connections.",
		FixedURL: "https://api.cloudflare.com",
		Docs: "Create an API token with the Account > Cloudflare Tunnel > Read permission. The account ID is shown on the " +
			"account's overview page; the tunnel ID under Zero Trust > Networks > Tunnels.",
		Fields: []Field{
			{Key: "account_id", Label: "Account ID", Type: "string", Required: true, Description: "32-character Cloudflare account ID"},
			{Key: "tunnel_id", Label: "Tunnel ID", Type: "string", Required: true, Description: "Tunnel UUID"},
			{Key: "api_token", Label: "API token", Type: "string", Required: true, Secret: true, Description: "API token with Cloudflare Tunnel Read permission"},
		},
		Stats:        []StatKey{StatTunnelHealthy, StatTunnelConnectors, StatTunnelConnections},
		APIReference: "https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/get/",
		Validate: func(settings map[string]any, _ map[string]string) error {
			acc, _ := settings["account_id"].(string)
			tun, _ := settings["tunnel_id"].(string)
			if !cfAccountID.MatchString(strings.ToLower(acc)) {
				return errors.New("the account ID must be 32 hexadecimal characters")
			}
			if !cfTunnelID.MatchString(strings.ToLower(tun)) {
				return errors.New("the tunnel ID must be a UUID such as f70ff985-a4ef-4643-bbbc-4a0ed4fc8415")
			}
			return nil
		},
		New: func(c Config) (Checker, error) {
			tok := c.Secret("api_token")
			return &cloudflareTunnel{
				c:       newClient(c, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }),
				account: strings.ToLower(c.Setting("account_id")),
				tunnel:  strings.ToLower(c.Setting("tunnel_id")),
			}, nil
		},
	})
}

type cloudflareTunnel struct {
	c               *client
	account, tunnel string
}

type cfEnvelope[T any] struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result T `json:"result"`
}

func (e *cfEnvelope[T]) err(op string) error {
	if e.Success {
		return nil
	}
	msg := "the API reported a failure"
	if len(e.Errors) > 0 {
		msg = truncate(e.Errors[0].Message, 200)
	}
	return protocolErr(op, errors.New(msg), "")
}

// get reads a Cloudflare API response. Non-2xx responses carry the
// envelope too, so its error message is preferred when present.
func cfGet[T any](ctx context.Context, c *client, path string, out *cfEnvelope[T]) error {
	op := "GET " + path
	r, err := c.send(ctx, http.MethodGet, path, nil, nil, nil)
	if err != nil {
		return err
	}
	if serr := checkStatus(op, r); serr != nil {
		var e *Error
		if errors.As(serr, &e) && decodeJSON(op, r, out) == nil && len(out.Errors) > 0 {
			e.Err = errors.New(truncate(out.Errors[0].Message, 200))
		}
		return serr
	}
	if err := decodeJSON(op, r, out); err != nil {
		return err
	}
	return out.err(op)
}

func (t *cloudflareTunnel) Check(ctx context.Context) (*Result, error) {
	base := "/client/v4/accounts/" + t.account + "/cfd_tunnel/" + t.tunnel
	var tun cfEnvelope[struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}]
	if err := cfGet(ctx, t.c, base, &tun); err != nil {
		return nil, err
	}
	r := newResult()
	r.Product = "Cloudflare Tunnel"
	status := tun.Result.Status
	r.Extra = map[string]string{"tunnel_status": truncate(status, 20)}
	if tun.Result.Name != "" {
		r.Extra["tunnel"] = truncate(tun.Result.Name, 100)
	}
	r.set(StatTunnelHealthy, b2f(status == "healthy"))
	switch status {
	case "healthy":
	case "degraded":
		r.issue(HealthWarning, "Cloudflare", "The tunnel is degraded: it serves traffic but some connections are unhealthy.")
	case "down":
		r.issue(HealthError, "Cloudflare", "The tunnel is down: it has no connections to Cloudflare's edge.")
	case "inactive":
		r.issue(HealthWarning, "Cloudflare", "The tunnel is inactive: it has never been run.")
	default:
		r.issue(HealthWarning, "Cloudflare", "Unknown tunnel status "+truncate(status, 20)+".")
	}

	var conns cfEnvelope[[]struct {
		Conns []struct {
			ColoName string `json:"colo_name"`
		} `json:"conns"`
	}]
	if err := cfGet(ctx, t.c, base+"/connections", &conns); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read tunnel connections: "+Message(err))
	} else {
		n := 0
		for _, c := range conns.Result {
			n += len(c.Conns)
		}
		r.set(StatTunnelConnectors, float64(len(conns.Result)))
		r.set(StatTunnelConnections, float64(n))
	}
	return r, nil
}
