package integrations

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Sonarr, Radarr, Lidarr and Prowlarr share the Servarr API. Sources (the
// OpenAPI documents in each project's repository, develop branch):
//   Sonarr   src/Sonarr.Api.V3/openapi.json    (/api/v3; also served by v5 prereleases)
//   Radarr   src/Radarr.Api.V3/openapi.json    (/api/v3)
//   Lidarr   src/Lidarr.Api.V1/openapi.json    (/api/v1)
//   Prowlarr src/Prowlarr.Api.V1/openapi.json  (/api/v1)
// Authentication: the X-Api-Key header (ApiKeyAuthenticationHandler.cs).

type servarrApp struct {
	kind    Kind
	name    string
	appName string // appName reported by system/status
	prefix  string
	port    int
	// missing is what /wanted/missing counts; "" when the app has no such list.
	missing  string
	prowlarr bool
	repo     string
}

var servarrApps = []servarrApp{
	{kind: "sonarr", name: "Sonarr", appName: "Sonarr", prefix: "/api/v3", port: 8989, missing: "episodes", repo: "https://github.com/Sonarr/Sonarr/blob/develop/src/Sonarr.Api.V3/openapi.json"},
	{kind: "radarr", name: "Radarr", appName: "Radarr", prefix: "/api/v3", port: 7878, missing: "movies", repo: "https://github.com/Radarr/Radarr/blob/develop/src/Radarr.Api.V3/openapi.json"},
	{kind: "lidarr", name: "Lidarr", appName: "Lidarr", prefix: "/api/v1", port: 8686, missing: "albums", repo: "https://github.com/Lidarr/Lidarr/blob/develop/src/Lidarr.Api.V1/openapi.json"},
	{kind: "prowlarr", name: "Prowlarr", appName: "Prowlarr", prefix: "/api/v1", port: 9696, prowlarr: true, repo: "https://github.com/Prowlarr/Prowlarr/blob/develop/src/Prowlarr.Api.V1/openapi.json"},
}

func init() {
	for _, app := range servarrApps {
		d := &Definition{
			Kind:           app.kind,
			Name:           app.name,
			Category:       CatLibrary,
			URLPlaceholder: fmt.Sprintf("http://192.168.1.10:%d", app.port),
			Docs:           app.name + ": Settings > General > Security > API Key. Include any URL Base in the URL.",
			Fields: []Field{
				{Key: "api_key", Label: "API key", Type: "string", Required: true, Secret: true, Description: app.name + " API key"},
			},
			APIReference: app.repo,
			New: func(c Config) (Checker, error) {
				return &servarr{app: app, c: newClient(c, apiKeyHeader("X-Api-Key", c.Secret("api_key")))}, nil
			},
		}
		if app.prowlarr {
			d.Category = CatIndexer
			d.Description = "Indexer manager: health checks and indexers disabled after failures."
			d.Stats = []StatKey{StatHealthWarnings, StatHealthErrors, StatIndexers, StatIndexersEnabled, StatIndexersFailing}
		} else {
			d.Description = fmt.Sprintf("Library manager: health checks, download queue, missing %s and free disk space.", app.missing)
			d.Stats = []StatKey{StatHealthWarnings, StatHealthErrors, StatQueueItems, StatQueueErrors, StatQueueWarnings, StatMissingItems, StatDiskFreeMinBytes}
		}
		Register(d)
	}
}

func apiKeyHeader(name, key string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(name, key) }
}

type servarr struct {
	app servarrApp
	c   *client
}

// servarrStatus is SystemResource (fields used).
type servarrStatus struct {
	AppName      *string `json:"appName"`
	InstanceName *string `json:"instanceName"`
	Version      *string `json:"version"`
}

// servarrHealth is HealthResource; type is ok, notice, warning or error.
type servarrHealth struct {
	Source  *string `json:"source"`
	Type    string  `json:"type"`
	Message *string `json:"message"`
}

// servarrQueueStatus is QueueStatusResource.
type servarrQueueStatus struct {
	TotalCount int  `json:"totalCount"`
	Errors     bool `json:"errors"`
	Warnings   bool `json:"warnings"`
}

// servarrDisk is DiskSpaceResource.
type servarrDisk struct {
	FreeSpace  int64 `json:"freeSpace"`
	TotalSpace int64 `json:"totalSpace"`
}

// servarrPage is the paging wrapper (only totalRecords is used).
type servarrPage struct {
	TotalRecords *int64 `json:"totalRecords"`
}

// prowlarrIndexer is IndexerResource (fields used).
type prowlarrIndexer struct {
	ID     int  `json:"id"`
	Enable bool `json:"enable"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *servarr) Check(ctx context.Context) (*Result, error) {
	p := s.app.prefix
	var st servarrStatus
	if err := s.c.getJSON(ctx, p+"/system/status", nil, &st); err != nil {
		return nil, err
	}
	if app := str(st.AppName); app != "" && !strings.EqualFold(app, s.app.appName) {
		return nil, protocolErr("GET "+p+"/system/status", fmt.Errorf("the service is %s", app),
			fmt.Sprintf("This URL belongs to %s, not %s. Choose the matching integration type.", app, s.app.name))
	}
	r := newResult()
	r.Product = s.app.name
	if v := str(st.InstanceName); v != "" && v != s.app.name {
		r.Extra = map[string]string{"instance": truncate(v, 100)}
	}
	r.Version = str(st.Version)

	var health []servarrHealth
	if err := s.c.getJSON(ctx, p+"/health", nil, &health); err != nil {
		return nil, err
	}
	var warn, errs int
	for _, h := range health {
		switch h.Type {
		case "warning":
			warn++
			r.issue(HealthWarning, str(h.Source), str(h.Message))
		case "error":
			errs++
			r.issue(HealthError, str(h.Source), str(h.Message))
		}
	}
	r.set(StatHealthWarnings, float64(warn))
	r.set(StatHealthErrors, float64(errs))

	if s.app.prowlarr {
		var idx []prowlarrIndexer
		if s.optional(ctx, r, p+"/indexer", nil, &idx, "indexers") {
			enabled := 0
			for _, i := range idx {
				if i.Enable {
					enabled++
				}
			}
			r.set(StatIndexers, float64(len(idx)))
			r.set(StatIndexersEnabled, float64(enabled))
		}
		// indexerstatus lists only indexers currently disabled after failures.
		var failing []struct {
			IndexerID int `json:"indexerId"`
		}
		if s.optional(ctx, r, p+"/indexerstatus", nil, &failing, "indexer status") {
			r.set(StatIndexersFailing, float64(len(failing)))
		}
		return r, nil
	}

	var q servarrQueueStatus
	if s.optional(ctx, r, p+"/queue/status", nil, &q, "queue") {
		r.set(StatQueueItems, float64(q.TotalCount))
		r.set(StatQueueErrors, b2f(q.Errors))
		r.set(StatQueueWarnings, b2f(q.Warnings))
	}
	var missing servarrPage
	mq := url.Values{"page": {"1"}, "pageSize": {"1"}, "monitored": {"true"}}
	if s.optional(ctx, r, p+"/wanted/missing", mq, &missing, "missing "+s.app.missing) && missing.TotalRecords != nil {
		r.set(StatMissingItems, float64(*missing.TotalRecords))
	}
	var disks []servarrDisk
	if s.optional(ctx, r, p+"/diskspace", nil, &disks, "disk space") {
		var minFree int64 = -1
		for _, d := range disks {
			if d.TotalSpace <= 0 {
				continue
			}
			if minFree < 0 || d.FreeSpace < minFree {
				minFree = d.FreeSpace
			}
		}
		if minFree >= 0 {
			r.set(StatDiskFreeMinBytes, float64(minFree))
		}
	}
	return r, nil
}

// optional reads a secondary endpoint. A failure leaves its statistics out
// and is reported as a warning from Waywatch rather than failing the check.
func (s *servarr) optional(ctx context.Context, r *Result, path string, q url.Values, out any, what string) bool {
	if err := s.c.getJSON(ctx, path, q, out); err != nil {
		r.issue(HealthWarning, "Waywatch", "Could not read "+what+": "+Message(err))
		return false
	}
	return true
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
