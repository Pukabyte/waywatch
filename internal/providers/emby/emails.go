package emby

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// UserEmails implements providers.UserEmailer. Emby has no email field. An
// account linked to Emby Connect carries ConnectUserName, which is used when
// it is an address; whether Emby ever puts one there is not documented
// (docs/research/emby-api.md).
func (p *Provider) UserEmails(ctx context.Context) (map[string]string, error) {
	const page = 500
	out := map[string]string{}
	for start := 0; ; start += page {
		var res struct {
			Items []struct {
				ID              string `json:"Id"`
				ConnectUserName string `json:"ConnectUserName"`
			} `json:"Items"`
			TotalRecordCount int `json:"TotalRecordCount"`
		}
		q := url.Values{"StartIndex": {strconv.Itoa(start)}, "Limit": {strconv.Itoa(page)}}
		if err := p.client.Do(ctx, http.MethodGet, "/Users/Query", q, nil, &res); err != nil {
			return nil, err
		}
		for _, u := range res.Items {
			if strings.Contains(u.ConnectUserName, "@") {
				out[u.ID] = u.ConnectUserName
			}
		}
		if len(res.Items) < page || (res.TotalRecordCount > 0 && start+len(res.Items) >= res.TotalRecordCount) {
			return out, nil
		}
	}
}
