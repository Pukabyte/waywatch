package silo

import (
	"context"
	"net/http"
)

// UserEmails implements providers.UserEmailer. The addresses are read only
// when an administrator asked for them, so Users leaves them out; this always
// uses the API, also when the rest is read from Silo's database.
func (p *Provider) UserEmails(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	err := paginate(ctx, func(cursor string) (*pageInfo, error) {
		var col struct {
			Items []struct {
				ID    string `json:"id"`
				Email string `json:"email"` // "" when none is set
			} `json:"items"`
			Page *pageInfo `json:"page,omitempty"`
		}
		if err := p.c.Do(ctx, http.MethodGet, apiPrefix+"/admin/users", pageQuery(pageLimit, cursor), nil, &col); err != nil {
			return nil, forbidden(err, monitorNeed)
		}
		for _, u := range col.Items {
			if u.Email != "" {
				out[u.ID] = u.Email
			}
		}
		return col.Page, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
