package integrations

import (
	"context"
	"errors"
)

// Seerr, Jellyseerr and Overseerr share one API (base path /api/v1,
// X-Api-Key header). Jellyseerr was renamed Seerr when the two projects
// merged; Overseerr is archived. Sources:
//   https://github.com/seerr-team/seerr/blob/develop/seerr-api.yml
//   https://github.com/seerr-team/seerr/blob/v2.7.3/jellyseerr-api.yml
//   https://github.com/sct/overseerr/blob/develop/overseerr-api.yml

func init() {
	Register(&Definition{
		Kind:           "seerr",
		Name:           "Seerr / Jellyseerr / Overseerr",
		Category:       CatRequests,
		Description:    "Request manager: request counts by status, open issues and update status.",
		URLPlaceholder: "http://192.168.1.10:5055",
		Docs:           "Settings > General > API Key.",
		Fields: []Field{
			{Key: "api_key", Label: "API key", Type: "string", Required: true, Secret: true, Description: "API key from Settings > General"},
		},
		Stats: []StatKey{StatRequestsTotal, StatRequestsPending, StatRequestsApproved, StatRequestsProcessing,
			StatRequestsAvailable, StatRequestsDeclined, StatRequestsCompleted, StatIssuesOpen, StatUpdateAvailable},
		APIReference: "https://github.com/seerr-team/seerr/blob/develop/seerr-api.yml",
		New: func(c Config) (Checker, error) {
			return &seerr{c: newClient(c, apiKeyHeader("X-Api-Key", c.Secret("api_key")))}, nil
		},
	})
}

type seerr struct{ c *client }

// seerrStatus is GET /status. updateAvailable and commitsBehind are omitted
// by current Seerr unless its version check is enabled.
type seerrStatus struct {
	Version         string `json:"version"`
	UpdateAvailable *bool  `json:"updateAvailable"`
	RestartRequired *bool  `json:"restartRequired"`
}

// seerrRequestCount is GET /request/count; completed exists in Seerr only.
type seerrRequestCount struct {
	Total      *float64 `json:"total"`
	Pending    *float64 `json:"pending"`
	Approved   *float64 `json:"approved"`
	Declined   *float64 `json:"declined"`
	Processing *float64 `json:"processing"`
	Available  *float64 `json:"available"`
	Completed  *float64 `json:"completed"`
}

// seerrIssueCount is GET /issue/count (fields used).
type seerrIssueCount struct {
	Open *float64 `json:"open"`
}

func (s *seerr) Check(ctx context.Context) (*Result, error) {
	var st seerrStatus
	if err := s.c.getJSON(ctx, "/api/v1/status", nil, &st); err != nil {
		return nil, err
	}
	// /status needs no authentication; /request/count does, so it doubles as
	// the credential check.
	var rc seerrRequestCount
	if err := s.c.getJSON(ctx, "/api/v1/request/count", nil, &rc); err != nil {
		return nil, err
	}
	if rc.Total == nil {
		return nil, protocolErr("GET /api/v1/request/count", errors.New("no total in response"),
			"The URL answered, but not like Seerr, Jellyseerr or Overseerr. Check the URL.")
	}
	r := newResult()
	r.Version = st.Version
	setPtr(r, StatRequestsTotal, rc.Total)
	setPtr(r, StatRequestsPending, rc.Pending)
	setPtr(r, StatRequestsApproved, rc.Approved)
	setPtr(r, StatRequestsDeclined, rc.Declined)
	setPtr(r, StatRequestsProcessing, rc.Processing)
	setPtr(r, StatRequestsAvailable, rc.Available)
	setPtr(r, StatRequestsCompleted, rc.Completed)
	if st.UpdateAvailable != nil {
		r.set(StatUpdateAvailable, b2f(*st.UpdateAvailable))
	}
	if st.RestartRequired != nil && *st.RestartRequired {
		r.issue(HealthWarning, "Seerr", "A restart is required to apply settings changes.")
	}
	var ic seerrIssueCount
	if err := s.c.getJSON(ctx, "/api/v1/issue/count", nil, &ic); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read issue counts: "+Message(err))
	} else {
		setPtr(r, StatIssuesOpen, ic.Open)
	}
	return r, nil
}

func setPtr(r *Result, k StatKey, v *float64) {
	if v != nil {
		r.set(k, *v)
	}
}
