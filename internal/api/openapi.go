package api

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

//go:generate go run ../../scripts/openapigen

// openapiGen is derived from the handlers' source by internal/api/openapigen:
// parameter types, query parameters, request and response schemas.
// TestOpenAPIGeneratedIsCurrent fails when it is out of date.
//
//go:embed openapi_gen.json
var openapiGen []byte

type genBody struct {
	ContentType  string          `json:"content_type"`
	Alternatives []string        `json:"alternatives"`
	Schema       json.RawMessage `json:"schema"`
}

type genOperation struct {
	PathParams  map[string]string             `json:"path_params"`
	Query       []struct{ Name, Type string } `json:"query"`
	RequestBody *genBody                      `json:"request_body"`
	Responses   map[string]*genBody           `json:"responses"`
}

type genDoc struct {
	Operations map[string]*genOperation   `json:"operations"`
	Schemas    map[string]json.RawMessage `json:"schemas"`
}

var (
	genOnce   sync.Once
	genParsed genDoc
)

func generatedDoc() *genDoc {
	genOnce.Do(func() {
		if err := json.Unmarshal(openapiGen, &genParsed); err != nil {
			panic("openapi_gen.json: " + err.Error())
		}
	})
	return &genParsed
}

var pathParam = regexp.MustCompile(`\{([a-z_]+)\}`)

// handlerChecked lists routes without a permission in the route table whose
// handler requires one of several permissions (see anyAccountRoutes in
// routes_guard_test.go).
var handlerChecked = map[string][]auth.Permission{
	"GET /api/v1/stream":         {auth.PermActivityView, auth.PermNotificationsView},
	"GET /api/v1/rules/settings": {auth.PermRulesView, auth.PermSettingsManage},
}

// queryParamDocs describes query parameters that mean the same on every
// endpoint. Endpoint-specific values are listed in the operation summary.
var queryParamDocs = map[string]string{
	"server_id":      "Only this media server (id).",
	"user_id":        "Only this media server user (id).",
	"from":           "Start of the range, Unix milliseconds (UTC).",
	"to":             "End of the range, Unix milliseconds (UTC).",
	"tz":             "IANA time zone for day and hour boundaries, for example Europe/Berlin.",
	"limit":          "Maximum number of items; values outside the allowed range are clamped.",
	"offset":         "Number of items to skip (offset paging).",
	"before":         "Keyset paging: only items with an id below this one (the last id of the previous page).",
	"q":              "Text search.",
	"confirm":        "Confirmation for a destructive operation: true, or the item's name where the summary says so.",
	"format":         "Output format.",
	"status":         "Only items with this status.",
	"rule_id":        "Only entries of this rule (id).",
	"integration_id": "Only this integration (id).",
	"channel_id":     "Only entries of this channel (id).",
	"agent_id":       "Only results from this agent (id).",
	"include_active": "1 to include plays that are still running.",
	"metric":         "Metric name; repeat the parameter or separate names with commas.",
}

// apiAccess classifies who may call a route, for the document and for the
// web interface's API reference.
func apiAccess(rt route) string {
	switch {
	case rt.public && strings.HasPrefix(rt.path, "/api/v1/agent/"):
		return "agent"
	case rt.public:
		return "public"
	case len(rt.perms) > 0:
		return "permissions"
	case handlerChecked[rt.method+" "+rt.path] != nil:
		return "any-permission"
	}
	return "account"
}

func permStrings(ps []auth.Permission) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return out
}

// openapiOperation builds the OpenAPI operation object of one route.
func openapiOperation(rt route, gen *genOperation) map[string]any {
	op := map[string]any{
		"summary":     rt.summary,
		"tags":        []string{rt.tag},
		"operationId": strings.ToLower(rt.method) + strings.NewReplacer("/api/v1/", "_", "/", "_", "{", "", "}", "").Replace(rt.path),
		"x-access":    apiAccess(rt),
	}
	var desc []string
	switch access := apiAccess(rt); access {
	case "agent":
		op["security"] = []any{map[string]any{"agent": []any{}}}
		if rt.path == "/api/v1/agent/enroll" {
			op["security"] = []any{}
			desc = append(desc, "Called by the monitoring agent with a single-use enrollment token in the body; not for user sessions or API tokens.")
		} else {
			desc = append(desc, "Called by the monitoring agent with its own credential (Authorization: Bearer wwa_...); user sessions and API tokens are refused.")
		}
	case "public":
		op["security"] = []any{}
		desc = append(desc, "No sign-in needed.")
	case "permissions":
		perms := permStrings(rt.perms)
		op["x-permissions"] = perms
		desc = append(desc, "Requires permission: "+strings.Join(perms, ", ")+".")
		if slices.ContainsFunc(rt.perms, globalOnly) {
			op["x-global"] = true
			desc = append(desc, "Not available to accounts restricted to specific servers.")
		}
	case "any-permission":
		perms := permStrings(handlerChecked[rt.method+" "+rt.path])
		op["x-permissions-any"] = perms
		desc = append(desc, "Requires one of: "+strings.Join(perms, ", ")+".")
	default:
		desc = append(desc, "Any signed-in account.")
	}
	if !safeMethod(rt.method) && apiAccess(rt) != "agent" {
		desc = append(desc, "With a session cookie, send the X-CSRF-Token header.")
	}
	op["description"] = strings.Join(desc, " ")

	var params []any
	for _, m := range pathParam.FindAllStringSubmatch(rt.path, -1) {
		typ := "string"
		if gen != nil && gen.PathParams[m[1]] != "" {
			typ = gen.PathParams[m[1]]
		}
		params = append(params, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]any{"type": typ}})
	}
	if gen != nil {
		for _, q := range gen.Query {
			schema := map[string]any{"type": q.Type}
			p := map[string]any{"name": q.Name, "in": "query", "required": false, "schema": schema}
			if q.Type == "array" {
				schema["items"] = map[string]any{"type": "string"}
				p["explode"] = true
			}
			if d := queryParamDocs[q.Name]; d != "" {
				p["description"] = d
			}
			params = append(params, p)
		}
	}
	if params != nil {
		op["parameters"] = params
	}

	responses := map[string]any{
		"default": map[string]any{"description": "Error", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}},
	}
	if gen != nil {
		if rb := gen.RequestBody; rb != nil {
			body := map[string]any{"required": true}
			if rb.ContentType != "" {
				body["content"] = map[string]any{rb.ContentType: mediaType(rb)}
			} else {
				body["description"] = "The request body is read by the handler but its format is not derived from the source; see the feature documentation."
				body["content"] = map[string]any{"application/octet-stream": map[string]any{}}
			}
			op["requestBody"] = body
		}
		for status, b := range gen.Responses {
			resp := map[string]any{"description": http.StatusText(atoiStatus(status))}
			if b.ContentType != "" {
				content := map[string]any{b.ContentType: mediaType(b)}
				for _, alt := range b.Alternatives {
					content[alt] = map[string]any{}
				}
				resp["content"] = content
			}
			responses[status] = resp
		}
	}
	if len(responses) == 1 {
		responses["200"] = map[string]any{"description": "Success"}
	}
	op["responses"] = responses
	return op
}

func mediaType(b *genBody) map[string]any {
	if len(b.Schema) == 0 {
		return map[string]any{}
	}
	return map[string]any{"schema": b.Schema}
}

func atoiStatus(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// openapiDocument is the OpenAPI 3.1 document of the route table.
func (s *Server) openapiDocument() map[string]any {
	gen := generatedDoc()
	paths := map[string]map[string]any{}
	for _, rt := range s.table() {
		if paths[rt.path] == nil {
			paths[rt.path] = map[string]any{}
		}
		paths[rt.path][strings.ToLower(rt.method)] = openapiOperation(rt, gen.Operations[rt.method+" "+rt.path])
	}
	schemas := map[string]any{
		"Error": map[string]any{"type": "object", "properties": map[string]any{
			"error": map[string]any{"type": "object", "properties": map[string]any{
				"code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"}, "hint": map[string]any{"type": "string"},
			}},
		}},
	}
	for name, sc := range gen.Schemas {
		schemas[name] = sc
	}
	perms := make([]any, 0, len(auth.AllPermissions))
	for _, p := range auth.AllPermissions {
		perms = append(perms, map[string]any{"name": string(p.Perm), "description": p.Description, "global": globalOnly(p.Perm)})
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   "Waywatch API",
			"version": s.Version,
			"description": "Waywatch REST API. Authenticate with the session cookie (browser; send X-CSRF-Token on state-changing requests) or an API token: `Authorization: Bearer wwt_...`. " +
				"Timestamps are Unix milliseconds (UTC). Errors use {\"error\":{\"code\",\"message\",\"hint\"}}. Login is rate limited to 10 attempts per minute per client IP. " +
				"Parameter types and schemas are derived from the server's source code; x-permissions lists the permissions an operation requires (all of them), x-permissions-any lists alternatives, " +
				"and x-global marks operations refused to accounts restricted to specific servers.",
		},
		"servers": []any{map[string]any{"url": "/"}},
		"paths":   paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearer": map[string]any{"type": "http", "scheme": "bearer", "description": "API token (wwt_...)"},
				"cookie": map[string]any{"type": "apiKey", "in": "cookie", "name": sessionCookie},
				"agent":  map[string]any{"type": "http", "scheme": "bearer", "description": "Agent credential (wwa_...), agent endpoints only"},
			},
			"schemas": schemas,
		},
		"security":      []any{map[string]any{"bearer": []any{}}, map[string]any{"cookie": []any{}}},
		"x-permissions": perms,
		"x-csrf-header": "X-CSRF-Token",
	}
}

// openapi serves an OpenAPI 3.1 document generated from the route table.
func (s *Server) openapi(w http.ResponseWriter, r *http.Request) error {
	return ok(w, s.openapiDocument())
}
