package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/TaakoOfficial/waywatch/internal/api/openapigen"
	"github.com/TaakoOfficial/waywatch/internal/auth"
)

// fetchOpenAPI loads the document through the API as the administrator.
func fetchOpenAPI(t *testing.T, g *guardEnv) map[string]any {
	t.Helper()
	tok := g.token(t, []auth.Permission{auth.PermStatsView})
	req := httptest.NewRequest("GET", "/api/v1/openapi.json", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	g.s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi.json: %d %s", rec.Code, rec.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func toStrings(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		out = append(out, x.(string))
	}
	return out
}

// Every route of the table is in the document, with exactly the permissions
// the middleware enforces, and nothing else is.
func TestOpenAPICoversEveryRoute(t *testing.T) {
	g := newGuardEnv(t)
	doc := fetchOpenAPI(t, g)
	paths := doc["paths"].(map[string]any)
	gen := generatedDoc()
	seen := 0
	for _, rt := range g.s.table() {
		k := routeKey(rt)
		item, _ := paths[rt.path].(map[string]any)
		op, _ := item[strings.ToLower(rt.method)].(map[string]any)
		if op == nil {
			t.Errorf("%s is missing from the OpenAPI document", k)
			continue
		}
		seen++
		if gen.Operations[k] == nil {
			t.Errorf("%s has no generated description; run go generate ./internal/api", k)
		}
		if op["summary"] != rt.summary || len(toStrings(op["tags"])) != 1 || toStrings(op["tags"])[0] != rt.tag {
			t.Errorf("%s: summary or tag differ from the route table", k)
		}
		perms := toStrings(op["x-permissions"])
		if want := permStrings(rt.perms); !slices.Equal(perms, want) {
			t.Errorf("%s: x-permissions %v, route table %v", k, perms, want)
		}
		access := op["x-access"]
		switch {
		case rt.public:
			if sec, ok := op["security"].([]any); !ok || (len(sec) != 0 && access != "agent") {
				t.Errorf("%s is public but the document asks for credentials", k)
			}
		case len(rt.perms) == 0:
			if alt := handlerChecked[k]; alt != nil {
				if got := toStrings(op["x-permissions-any"]); !slices.Equal(got, permStrings(alt)) {
					t.Errorf("%s: x-permissions-any %v, want %v", k, got, alt)
				}
			} else if access != "account" {
				t.Errorf("%s: x-access %v, want account", k, access)
			}
		default:
			if access != "permissions" {
				t.Errorf("%s: x-access %v, want permissions", k, access)
			}
			global := slices.ContainsFunc(rt.perms, globalOnly)
			if got, _ := op["x-global"].(bool); got != global {
				t.Errorf("%s: x-global %v, want %v", k, got, global)
			}
			for _, p := range rt.perms {
				if !strings.Contains(op["description"].(string), string(p)) {
					t.Errorf("%s: description does not name %s", k, p)
				}
			}
		}
		// Path parameters are declared and required.
		var names []string
		params, _ := op["parameters"].([]any)
		for _, p := range params {
			pm := p.(map[string]any)
			if pm["in"] == "path" {
				names = append(names, pm["name"].(string))
				if pm["required"] != true {
					t.Errorf("%s: path parameter %v not required", k, pm["name"])
				}
			}
		}
		for _, m := range pathParam.FindAllStringSubmatch(rt.path, -1) {
			if !slices.Contains(names, m[1]) {
				t.Errorf("%s: path parameter %s not declared", k, m[1])
			}
		}
	}
	total := 0
	for _, item := range paths {
		total += len(item.(map[string]any))
	}
	if total != seen {
		t.Errorf("document has %d operations, route table %d", total, seen)
	}
	for k := range handlerChecked {
		if _, ok := anyAccountRoutes[k]; !ok {
			t.Errorf("handlerChecked lists %s, which is not an any-account route", k)
		}
	}
	// Every $ref resolves.
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	b, _ := json.Marshal(doc)
	for _, part := range strings.Split(string(b), `"$ref":"#/components/schemas/`)[1:] {
		name := part[:strings.IndexByte(part, '"')]
		if schemas[name] == nil {
			t.Errorf("$ref to missing schema %s", name)
		}
	}
}

// Spot checks that the derived parts match the handlers.
func TestOpenAPIDerivedDetails(t *testing.T) {
	g := newGuardEnv(t)
	paths := fetchOpenAPI(t, g)["paths"].(map[string]any)
	op := func(method, path string) map[string]any {
		return paths[path].(map[string]any)[method].(map[string]any)
	}
	param := func(o map[string]any, name string) map[string]any {
		for _, p := range o["parameters"].([]any) {
			if pm := p.(map[string]any); pm["name"] == name {
				return pm
			}
		}
		return nil
	}
	hist := op("get", "/api/v1/history")
	for name, typ := range map[string]string{"server_id": "integer", "from": "integer", "limit": "integer", "q": "string", "sort": "string"} {
		p := param(hist, name)
		if p == nil || p["schema"].(map[string]any)["type"] != typ {
			t.Errorf("history parameter %s: %v, want type %s", name, p, typ)
		}
	}
	if p := param(op("get", "/api/v1/servers/{id}"), "id"); p["schema"].(map[string]any)["type"] != "integer" {
		t.Errorf("server id parameter: %v", p)
	}
	if p := param(op("get", "/api/v1/agents/{id}/metrics"), "metric"); p == nil || p["schema"].(map[string]any)["type"] != "array" {
		t.Errorf("metric parameter: %v", p)
	}
	login := op("post", "/api/v1/auth/login")
	if _, ok := login["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"]; !ok {
		t.Errorf("login request body: %v", login["requestBody"])
	}
	me, _ := json.Marshal(op("get", "/api/v1/auth/me")["responses"])
	for _, s := range []string{"csrf_token", "auth.Principal"} {
		if !bytes.Contains(me, []byte(s)) {
			t.Errorf("me response lacks %s: %s", s, me)
		}
	}
	created, _ := json.Marshal(op("post", "/api/v1/servers")["responses"])
	if !bytes.Contains(created, []byte(`"201"`)) {
		t.Errorf("server creation lacks its 201 response: %s", created)
	}
	export, _ := json.Marshal(op("get", "/api/v1/history/export")["responses"])
	if !bytes.Contains(export, []byte("text/csv")) {
		t.Errorf("export lacks the CSV content type: %s", export)
	}
	if op("get", "/api/v1/stream")["x-access"] != "any-permission" {
		t.Error("stream is not marked as needing one of several permissions")
	}
}

// openapi_gen.json must match the handlers. Regenerate with
// go generate ./internal/api.
func TestOpenAPIGeneratedIsCurrent(t *testing.T) {
	want, err := openapigen.Generate(".")
	if err != nil {
		t.Fatal(err)
	}
	have, err := os.ReadFile("openapi_gen.json")
	if err != nil {
		t.Fatal(err)
	}
	// A Windows checkout may have converted the line endings.
	have = bytes.ReplaceAll(have, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(have, want) {
		t.Fatal("internal/api/openapi_gen.json is out of date; run: go generate ./internal/api")
	}
}
