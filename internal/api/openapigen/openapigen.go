// Package openapigen derives the parts of the OpenAPI document that the
// route table cannot express from the source of package api: path parameter
// types, query parameters, request bodies and response schemas.
//
// It type-checks package api (dependencies come from the build cache via
// `go list -export`), finds every route literal, and follows each handler
// through the package's own helper functions:
//
//   - query parameters: url.Values.Get calls with a constant name, directly
//     or through a helper that passes its string argument to Get;
//   - path parameters: pathID(r, "name") marks the parameter as an integer;
//   - request bodies: the type passed to decode (or to a helper that hands an
//     `any` argument to a JSON decoder); a handler that reads the body in
//     another way is listed with an undescribed body;
//   - responses: the static type passed to ok and writeJSON, with the keys of
//     map literals, and the Content-Type of non-JSON responses.
//
// Types become JSON Schemas following encoding/json rules (field tags,
// omitempty, embedded structs, Marshaler implementations). Named structs from
// other packages become shared components. Nothing is guessed: what cannot be
// derived is left out, and the document says so.
//
// The result is written to internal/api/openapi_gen.json by
// `go generate ./internal/api`; a test in package api fails when that file
// is out of date.
package openapigen

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

// Output is the generated description.
type Output struct {
	Operations map[string]*Operation `json:"operations"`
	Schemas    map[string]any        `json:"schemas"`
}

// Operation is what was derived for one route ("METHOD /path").
type Operation struct {
	Handler     string            `json:"handler"`
	PathParams  map[string]string `json:"path_params,omitempty"`
	Query       []Param           `json:"query,omitempty"`
	RequestBody *Body             `json:"request_body,omitempty"`
	Responses   map[string]*Body  `json:"responses,omitempty"`
}

// Param is a query parameter and its JSON Schema type.
type Param struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Body is a request or response body. Schema is nil when the content is
// not JSON or could not be derived.
type Body struct {
	ContentType  string   `json:"content_type,omitempty"`
	Alternatives []string `json:"alternatives,omitempty"` // other content types of the same response
	Schema       any      `json:"schema,omitempty"`
}

// Generate analyses the package in dir (package api) and returns the
// indented JSON encoding of its Output.
func Generate(dir string) ([]byte, error) {
	out, err := Analyse(dir)
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type listedPackage struct {
	Dir        string
	ImportPath string
	Export     string
	GoFiles    []string
	DepOnly    bool
	Error      *struct{ Err string }
}

// Analyse type-checks the package in dir and derives every operation.
func Analyse(dir string) (*Output, error) {
	cmd := exec.Command("go", "list", "-export", "-deps", "-json", ".")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, stderr.String())
	}
	exports := map[string]string{}
	var target *listedPackage
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		if p.Error != nil {
			return nil, fmt.Errorf("go list %s: %s", p.ImportPath, p.Error.Err)
		}
		exports[p.ImportPath] = p.Export
		if !p.DepOnly {
			cp := p
			target = &cp
		}
	}
	if target == nil {
		return nil, errors.New("go list returned no package")
	}

	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range target.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(target.Dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file := exports[path]
		if file == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	})
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	conf := types.Config{Importer: imp}
	pkg, err := conf.Check(target.ImportPath, fset, files, info)
	if err != nil {
		return nil, fmt.Errorf("type-check %s: %w", target.ImportPath, err)
	}
	a := &analyser{pkg: pkg, info: info, decls: map[*types.Func]*ast.FuncDecl{}, schemas: map[string]any{}, inProgress: map[string]bool{}}
	if err := a.loadInterfaces(imp); err != nil {
		return nil, err
	}
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				if fn, ok := info.Defs[fd.Name].(*types.Func); ok {
					a.decls[fn] = fd
				}
			}
		}
	}
	a.findSinks()

	out := &Output{Operations: map[string]*Operation{}, Schemas: a.schemas}
	for _, f := range files {
		var walkErr error
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || walkErr != nil || !a.isRoute(info.Types[lit].Type) {
				return true
			}
			method, path, handler := a.routeFields(lit)
			if method == "" || path == "" || handler == nil {
				return true
			}
			key := method + " " + path
			if _, dup := out.Operations[key]; dup {
				walkErr = fmt.Errorf("route %s appears twice", key)
				return false
			}
			out.Operations[key] = a.operation(path, handler)
			return true
		})
		if walkErr != nil {
			return nil, walkErr
		}
	}
	return out, nil
}

type sinkKind int

const (
	sinkQuery sinkKind = iota + 1 // string argument names a query parameter
	sinkBody                      // `any` argument receives the decoded body
)

type sink struct {
	kind    sinkKind
	arg     int
	integer bool // query helper returns an integer
}

type analyser struct {
	pkg        *types.Package
	info       *types.Info
	decls      map[*types.Func]*ast.FuncDecl
	sinks      map[types.Object]sink
	schemas    map[string]any
	inProgress map[string]bool
	marshaler  *types.Interface
	textMarsh  *types.Interface
}

func (a *analyser) loadInterfaces(imp types.Importer) error {
	jp, err := imp.Import("encoding/json")
	if err != nil {
		return err
	}
	ep, err := imp.Import("encoding")
	if err != nil {
		return err
	}
	a.marshaler = jp.Scope().Lookup("Marshaler").Type().Underlying().(*types.Interface)
	a.textMarsh = ep.Scope().Lookup("TextMarshaler").Type().Underlying().(*types.Interface)
	return nil
}

// isRoute reports whether t is package api's route type.
func (a *analyser) isRoute(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj().Pkg() == a.pkg && n.Obj().Name() == "route"
}

func (a *analyser) routeFields(lit *ast.CompositeLit) (method, path string, handler *types.Func) {
	st, _ := a.info.Types[lit].Type.Underlying().(*types.Struct)
	if st == nil {
		return "", "", nil
	}
	field := func(i int, e ast.Expr) {
		switch st.Field(i).Name() {
		case "method":
			method = a.constString(e)
		case "path":
			path = a.constString(e)
		case "h":
			handler = a.handlerOf(e)
		}
	}
	for i, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			name := kv.Key.(*ast.Ident).Name
			for j := 0; j < st.NumFields(); j++ {
				if st.Field(j).Name() == name {
					field(j, kv.Value)
				}
			}
			continue
		}
		if i < st.NumFields() {
			field(i, e)
		}
	}
	return method, path, handler
}

func (a *analyser) constString(e ast.Expr) string {
	tv := a.info.Types[e]
	if tv.Value == nil || tv.Value.Kind() != constant.String {
		return ""
	}
	return constant.StringVal(tv.Value)
}

// handlerOf finds the handler method in a route's handler expression:
// s.listServers, or the method passed to a wrapper such as
// s.agentAuthed(s.agentReport).
func (a *analyser) handlerOf(e ast.Expr) *types.Func {
	switch x := e.(type) {
	case *ast.SelectorExpr:
		if fn, ok := a.callee(x).(*types.Func); ok && a.decls[fn] != nil {
			return fn
		}
	case *ast.CallExpr:
		for i := len(x.Args) - 1; i >= 0; i-- {
			if fn := a.handlerOf(x.Args[i]); fn != nil {
				return fn
			}
		}
	case *ast.ParenExpr:
		return a.handlerOf(x.X)
	}
	return nil
}

// callee resolves the function an expression names, if any.
func (a *analyser) callee(e ast.Expr) types.Object {
	switch x := e.(type) {
	case *ast.Ident:
		return a.info.Uses[x]
	case *ast.SelectorExpr:
		if sel, ok := a.info.Selections[x]; ok {
			return sel.Obj()
		}
		return a.info.Uses[x.Sel]
	case *ast.ParenExpr:
		return a.callee(x.X)
	}
	return nil
}

func (a *analyser) calleeFunc(call *ast.CallExpr) *types.Func {
	fn, _ := a.callee(call.Fun).(*types.Func)
	return fn
}

// isURLValuesGet reports whether fn is url.Values.Get.
func isURLValuesGet(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "net/url" || fn.Name() != "Get" {
		return false
	}
	recv := fn.Type().(*types.Signature).Recv()
	if recv == nil {
		return false
	}
	n, ok := types.Unalias(recv.Type()).(*types.Named)
	return ok && n.Obj().Name() == "Values"
}

func isURLValues(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "net/url" && n.Obj().Name() == "Values"
}

// isJSONDecode reports whether fn is (*json.Decoder).Decode or
// json.Unmarshal, and which argument receives the value.
func isJSONDecode(fn *types.Func) (int, bool) {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "encoding/json" {
		return 0, false
	}
	switch fn.Name() {
	case "Decode":
		return 0, fn.Type().(*types.Signature).Recv() != nil
	case "Unmarshal":
		return 1, fn.Type().(*types.Signature).Recv() == nil
	}
	return 0, false
}

// findSinks finds the package's helpers that read a query parameter named
// by one of their string arguments (queryInt(r, "limit")) or decode the
// body into one of their `any` arguments (decode(r, &in)), including
// helpers that pass the argument on to another such helper.
func (a *analyser) findSinks() {
	a.sinks = map[types.Object]sink{}
	for changed := true; changed; {
		changed = false
		for fn, fd := range a.decls {
			if _, done := a.sinks[fn]; done {
				continue
			}
			if s, ok := a.sinkOf(fn.Type().(*types.Signature), fd.Body); ok {
				a.sinks[fn] = s
				changed = true
			}
		}
	}
}

// sinkOf reports whether a function body hands one of its parameters to
// url.Values.Get, to a JSON decoder or to another sink.
func (a *analyser) sinkOf(sig *types.Signature, body *ast.BlockStmt) (sink, bool) {
	params := map[types.Object]int{}
	for i := 0; i < sig.Params().Len(); i++ {
		params[sig.Params().At(i)] = i
	}
	numeric := a.numericCalls(body)
	var s sink
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || found {
			return !found
		}
		callee := a.callee(call.Fun)
		argParam := func(i int) (int, bool) {
			if i >= len(call.Args) {
				return 0, false
			}
			id, ok := ast.Unparen(call.Args[i]).(*ast.Ident)
			if !ok {
				return 0, false
			}
			idx, ok := params[a.info.Uses[id]]
			return idx, ok
		}
		fn, _ := callee.(*types.Func)
		if isURLValuesGet(fn) {
			if idx, ok := argParam(0); ok {
				s, found = sink{kind: sinkQuery, arg: idx, integer: returnsInteger(sig) || numeric[call]}, true
			}
		}
		if i, ok := isJSONDecode(fn); ok {
			if idx, ok := argParam(i); ok && isEmptyInterface(sig.Params().At(idx).Type()) {
				s, found = sink{kind: sinkBody, arg: idx}, true
			}
		}
		if inner, ok := a.sinks[callee]; ok && callee != nil {
			if idx, ok := argParam(inner.arg); ok {
				s, found = sink{kind: inner.kind, arg: idx, integer: inner.integer || (inner.kind == sinkQuery && (returnsInteger(sig) || numeric[call]))}, true
			}
		}
		return true
	})
	return s, found
}

func returnsInteger(sig *types.Signature) bool {
	if sig.Results().Len() == 0 {
		return false
	}
	b, ok := sig.Results().At(0).Type().Underlying().(*types.Basic)
	return ok && b.Info()&types.IsInteger != 0
}

func isEmptyInterface(t types.Type) bool {
	it, ok := t.Underlying().(*types.Interface)
	return ok && it.Empty()
}

// numericParsers turn a query string into a number.
var numericParsers = map[string]bool{
	"strconv.ParseInt": true, "strconv.ParseUint": true, "strconv.Atoi": true, "strconv.ParseFloat": true,
}

// numericCalls finds the calls in body whose string result is parsed as a
// number: passed to a parser or clampInt directly, or through a variable.
func (a *analyser) numericCalls(body *ast.BlockStmt) map[*ast.CallExpr]bool {
	calls := map[*ast.CallExpr]bool{}
	vars := map[types.Object]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		c := a.calleeFunc(call)
		if c == nil || c.Pkg() == nil {
			return true
		}
		if numericParsers[c.Pkg().Path()+"."+c.Name()] || (c.Pkg() == a.pkg && c.Name() == "clampInt") {
			for _, arg := range call.Args {
				switch x := ast.Unparen(arg).(type) {
				case *ast.CallExpr:
					calls[x] = true
				case *ast.Ident:
					if obj := a.info.Uses[x]; obj != nil {
						vars[obj] = true
					}
				}
			}
		}
		return true
	})
	ast.Inspect(body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return true
		}
		for i, l := range as.Lhs {
			id, ok := l.(*ast.Ident)
			if !ok {
				continue
			}
			obj := a.info.Defs[id]
			if obj == nil {
				obj = a.info.Uses[id]
			}
			if call, ok := ast.Unparen(as.Rhs[i]).(*ast.CallExpr); ok && vars[obj] {
				calls[call] = true
			}
		}
		return true
	})
	return calls
}

// stopAt are helpers whose bodies must not be followed: they are the sinks
// that the analysis interprets at the call site, and error writers.
var stopAt = map[string]bool{"ok": true, "writeJSON": true, "writeError": true, "handleErr": true, "decode": true}

type opState struct {
	op       *Operation
	query    map[string]bool
	visited  map[*types.Func]bool
	readBody bool
	ctypes   []string
}

func (a *analyser) operation(path string, handler *types.Func) *Operation {
	st := &opState{
		op:      &Operation{Handler: handler.Name(), Responses: map[string]*Body{}},
		query:   map[string]bool{},
		visited: map[*types.Func]bool{},
	}
	integerPath := map[string]bool{}
	a.walk(handler, st, integerPath)

	for _, name := range pathParamNames(path) {
		if st.op.PathParams == nil {
			st.op.PathParams = map[string]string{}
		}
		t := "string"
		if integerPath[name] {
			t = "integer"
		}
		st.op.PathParams[name] = t
	}
	if st.op.RequestBody == nil && st.readBody {
		st.op.RequestBody = &Body{}
	}
	if len(st.ctypes) > 0 {
		// A handler that sets its own Content-Type sends a file, an image or
		// an event stream, sometimes JSON as one of the formats.
		b := st.op.Responses["200"]
		if b == nil {
			b = &Body{}
			st.op.Responses["200"] = b
		}
		for _, ct := range st.ctypes {
			switch {
			case b.ContentType == "":
				b.ContentType = ct
			case ct != b.ContentType && !strings.HasPrefix(ct, b.ContentType):
				b.Alternatives = append(b.Alternatives, ct)
			}
		}
	}
	if len(st.op.Responses) == 0 {
		st.op.Responses = nil
	}
	return st.op
}

func pathParamNames(path string) []string {
	var out []string
	for {
		i := strings.IndexByte(path, '{')
		if i < 0 {
			return out
		}
		j := strings.IndexByte(path[i:], '}')
		if j < 0 {
			return out
		}
		out = append(out, strings.TrimSuffix(path[i+1:i+j], "..."))
		path = path[i+j+1:]
	}
}

func (a *analyser) walk(fn *types.Func, st *opState, integerPath map[string]bool) {
	if st.visited[fn] || stopAt[fn.Name()] && fn.Pkg() == a.pkg {
		return
	}
	st.visited[fn] = true
	fd := a.decls[fn]
	if fd == nil {
		return
	}
	numeric := a.numericCalls(fd.Body)
	// Closures that read a query parameter named by their argument, and
	// loop variables over literal tables of such names.
	local := map[types.Object]sink{}
	ranges := map[types.Object]*ast.CompositeLit{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) == 1 && len(x.Rhs) == 1 {
				if lit, ok := x.Rhs[0].(*ast.FuncLit); ok {
					if id, ok := x.Lhs[0].(*ast.Ident); ok && a.info.Defs[id] != nil {
						if sig, ok := a.info.Types[lit].Type.(*types.Signature); ok {
							if s, ok := a.sinkOf(sig, lit.Body); ok {
								local[a.info.Defs[id]] = s
							}
						}
					}
				}
			}
		case *ast.RangeStmt:
			if id, ok := x.Value.(*ast.Ident); ok && a.info.Defs[id] != nil {
				if lit, ok := ast.Unparen(x.X).(*ast.CompositeLit); ok {
					ranges[a.info.Defs[id]] = lit
				}
			}
		}
		return true
	})
	addQuery := func(names []string, integer bool) {
		for _, name := range names {
			t := "string"
			if integer {
				t = "integer"
			}
			if st.query[name] {
				if integer {
					for i := range st.op.Query {
						if st.op.Query[i].Name == name {
							st.op.Query[i].Type = t
						}
					}
				}
				continue
			}
			st.query[name] = true
			st.op.Query = append(st.op.Query, Param{Name: name, Type: t})
		}
	}
	setRequest := func(e ast.Expr) {
		if st.op.RequestBody != nil {
			return
		}
		t := a.info.Types[e].Type
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
		}
		if t == nil || isEmptyInterface(t) {
			return
		}
		st.op.RequestBody = &Body{ContentType: "application/json", Schema: a.schema(t)}
	}
	setResponse := func(status string, e ast.Expr) {
		if b := st.op.Responses[status]; b != nil && b.Schema != nil {
			return
		}
		st.op.Responses[status] = &Body{ContentType: "application/json", Schema: a.exprSchema(fd, e)}
	}

	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if x.Sel.Name == "Body" && isRequest(a.info.Types[x.X].Type) {
				st.readBody = true
			}
		case *ast.IndexExpr:
			// q["metric"]: every value of a repeatable parameter.
			if isURLValues(a.info.Types[x.X].Type) {
				for _, name := range a.constStrings(x.Index, ranges) {
					if !st.query[name] {
						st.query[name] = true
						st.op.Query = append(st.op.Query, Param{Name: name, Type: "array"})
					}
				}
			}
		case *ast.CallExpr:
			obj := a.callee(x.Fun)
			if s, ok := local[obj]; ok && obj != nil && s.arg < len(x.Args) {
				if s.kind == sinkQuery {
					addQuery(a.constStrings(x.Args[s.arg], ranges), s.integer || numeric[x])
				}
				return true
			}
			c, _ := obj.(*types.Func)
			if c == nil {
				return true
			}
			if isURLValuesGet(c) && len(x.Args) == 1 {
				addQuery(a.constStrings(x.Args[0], ranges), numeric[x])
				return true
			}
			if i, ok := isJSONDecode(c); ok && st.readBody && i < len(x.Args) {
				setRequest(x.Args[i])
			}
			if c.Pkg() != a.pkg {
				// Header().Set("Content-Type", "text/csv") and WriteHeader(204).
				if c.Pkg() != nil && c.Pkg().Path() == "net/http" && c.Name() == "Set" && len(x.Args) == 2 &&
					strings.EqualFold(a.constString(x.Args[0]), "Content-Type") {
					ct := a.constString(x.Args[1])
					if ct == "" {
						ct = "*/*" // chosen at run time (images, report formats)
					}
					st.ctypes = append(st.ctypes, ct)
				}
				if c.Pkg() != nil && c.Pkg().Path() == "net/http" && c.Name() == "WriteHeader" && len(x.Args) == 1 {
					if s := a.constInt(x.Args[0]); s != "" && st.op.Responses[s] == nil {
						st.op.Responses[s] = &Body{}
					}
				}
				return true
			}
			if s, ok := a.sinks[c]; ok && s.arg < len(x.Args) {
				switch s.kind {
				case sinkQuery:
					addQuery(a.constStrings(x.Args[s.arg], ranges), s.integer || numeric[x])
				case sinkBody:
					st.readBody = true
					setRequest(x.Args[s.arg])
				}
			}
			switch c.Name() {
			case "ok":
				if len(x.Args) == 2 {
					setResponse("200", x.Args[1])
				}
				return true
			case "writeJSON":
				if len(x.Args) == 3 {
					status := a.constInt(x.Args[1])
					if status == "" {
						status = "200"
					}
					setResponse(status, x.Args[2])
				}
				return true
			case "pathID":
				if len(x.Args) == 2 {
					integerPath[a.constString(x.Args[1])] = true
				}
				return true
			}
			if a.passesRequestOrWriter(x) {
				a.walk(c, st, integerPath)
			}
		}
		return true
	})
}

// constStrings returns the constant string an argument evaluates to, or,
// for a field of a loop variable ranging over a literal table
// (for _, f := range []struct{ name string }{{"from"}, {"to"}}), the
// field's value in every row.
func (a *analyser) constStrings(e ast.Expr, ranges map[types.Object]*ast.CompositeLit) []string {
	if s := a.constString(e); s != "" {
		return []string{s}
	}
	sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return nil
	}
	table := ranges[a.info.Uses[id]]
	if table == nil {
		return nil
	}
	var out []string
	for _, row := range table.Elts {
		cl, ok := row.(*ast.CompositeLit)
		if !ok {
			return nil
		}
		st, ok := a.info.Types[cl].Type.Underlying().(*types.Struct)
		if !ok {
			return nil
		}
		for i, el := range cl.Elts {
			name := ""
			val := el
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				name, val = kv.Key.(*ast.Ident).Name, kv.Value
			} else if i < st.NumFields() {
				name = st.Field(i).Name()
			}
			if name == sel.Sel.Name {
				if s := a.constString(val); s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func (a *analyser) constInt(e ast.Expr) string {
	tv := a.info.Types[e]
	if tv.Value == nil || tv.Value.Kind() != constant.Int {
		return ""
	}
	return tv.Value.ExactString()
}

func isRequest(t types.Type) bool {
	p, ok := t.(*types.Pointer)
	if !ok {
		return false
	}
	n, ok := p.Elem().(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "net/http" && n.Obj().Name() == "Request"
}

func isWriter(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "net/http" && n.Obj().Name() == "ResponseWriter"
}

// passesRequestOrWriter reports whether a call hands the request or the
// response writer to a helper, which then reads or answers on its behalf.
func (a *analyser) passesRequestOrWriter(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		t := a.info.Types[arg].Type
		if isRequest(t) || isWriter(t) {
			return true
		}
	}
	return false
}

// exprSchema describes a response value: map literals with constant keys
// (directly or through a local variable they were assigned to) become
// objects with those properties; anything else is described by its type.
func (a *analyser) exprSchema(fd *ast.FuncDecl, e ast.Expr) any {
	e = ast.Unparen(e)
	if lit, ok := e.(*ast.CompositeLit); ok {
		if s := a.mapLiteralSchema(fd, lit, nil); s != nil {
			return s
		}
	}
	if id, ok := e.(*ast.Ident); ok {
		if obj := a.info.Uses[id]; obj != nil {
			if lit, extra := a.localMapLiteral(fd, obj); lit != nil {
				if s := a.mapLiteralSchema(fd, lit, extra); s != nil {
					return s
				}
			}
		}
	}
	if call, ok := e.(*ast.CallExpr); ok {
		// A helper that builds the response: meResponse(p).
		if fn := a.calleeFunc(call); fn != nil && a.decls[fn] != nil {
			if s := a.returnedMapSchema(a.decls[fn]); s != nil {
				return s
			}
		}
	}
	return a.schema(a.info.Types[e].Type)
}

// returnedMapSchema describes a function whose first result is a map
// literal (or a local variable holding one) in its first return statement.
func (a *analyser) returnedMapSchema(fd *ast.FuncDecl) any {
	var out any
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if out != nil {
			return false
		}
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		ret, ok := n.(*ast.ReturnStmt)
		if !ok || len(ret.Results) == 0 {
			return true
		}
		switch r := ast.Unparen(ret.Results[0]).(type) {
		case *ast.CompositeLit:
			out = a.mapLiteralSchema(fd, r, nil)
		case *ast.Ident:
			if lit, extra := a.localMapLiteral(fd, a.info.Uses[r]); lit != nil {
				out = a.mapLiteralSchema(fd, lit, extra)
			}
		}
		if out == nil {
			out = false // only the first return statement counts
		}
		return false
	})
	if out == false {
		return nil
	}
	return out
}

// localMapLiteral finds `x := map[string]any{...}` for obj in fd, and the
// later `x["key"] = value` assignments.
func (a *analyser) localMapLiteral(fd *ast.FuncDecl, obj types.Object) (*ast.CompositeLit, map[string]ast.Expr) {
	var lit *ast.CompositeLit
	extra := map[string]ast.Expr{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return true
		}
		for i, l := range as.Lhs {
			switch lx := l.(type) {
			case *ast.Ident:
				if a.info.Defs[lx] == obj || a.info.Uses[lx] == obj {
					if cl, ok := ast.Unparen(as.Rhs[i]).(*ast.CompositeLit); ok {
						lit = cl
					}
				}
			case *ast.IndexExpr:
				if id, ok := lx.X.(*ast.Ident); ok && a.info.Uses[id] == obj {
					if k := a.constString(lx.Index); k != "" {
						extra[k] = as.Rhs[i]
					}
				}
			}
		}
		return true
	})
	return lit, extra
}

func (a *analyser) mapLiteralSchema(fd *ast.FuncDecl, lit *ast.CompositeLit, extra map[string]ast.Expr) any {
	m, ok := a.info.Types[lit].Type.Underlying().(*types.Map)
	if !ok {
		return nil
	}
	if b, ok := m.Key().Underlying().(*types.Basic); !ok || b.Kind() != types.String {
		return nil
	}
	props := map[string]any{}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			return nil
		}
		k := a.constString(kv.Key)
		if k == "" {
			return nil
		}
		props[k] = a.valueSchema(fd, kv.Value, m.Elem())
	}
	for k, v := range extra {
		if _, dup := props[k]; !dup {
			props[k] = a.valueSchema(fd, v, m.Elem())
		}
	}
	return map[string]any{"type": "object", "properties": props}
}

func (a *analyser) valueSchema(fd *ast.FuncDecl, v ast.Expr, elem types.Type) any {
	v = ast.Unparen(v)
	if cl, ok := v.(*ast.CompositeLit); ok {
		if s := a.mapLiteralSchema(fd, cl, nil); s != nil {
			return s
		}
	}
	if t := a.info.Types[v].Type; t != nil && !isUntypedNil(t) {
		return a.schema(t)
	}
	return a.schema(elem)
}

func isUntypedNil(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind() == types.UntypedNil
}

// ---------------------------------------------------------------- schemas

func (a *analyser) implements(t types.Type, it *types.Interface) bool {
	return types.Implements(t, it) || types.Implements(types.NewPointer(t), it)
}

// schema converts a Go type to a JSON Schema as encoding/json encodes it.
func (a *analyser) schema(t types.Type) any {
	if t == nil {
		return map[string]any{}
	}
	t = types.Unalias(t)
	switch x := t.(type) {
	case *types.Pointer:
		return a.schema(x.Elem())
	case *types.Named:
		obj := x.Obj()
		if obj.Pkg() != nil && obj.Pkg().Path() == "time" && obj.Name() == "Time" {
			return map[string]any{"type": "string", "format": "date-time"}
		}
		if obj.Pkg() != nil && obj.Pkg().Path() == "encoding/json" && obj.Name() == "RawMessage" {
			return map[string]any{}
		}
		if a.implements(x, a.marshaler) {
			return map[string]any{"description": "Custom JSON encoding (" + typeName(x) + ")."}
		}
		if a.implements(x, a.textMarsh) {
			return map[string]any{"type": "string"}
		}
		if _, isStruct := x.Underlying().(*types.Struct); isStruct && x.TypeArgs().Len() == 0 &&
			obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope() {
			name := typeName(x)
			if _, done := a.schemas[name]; !done && !a.inProgress[name] {
				a.inProgress[name] = true
				a.schemas[name] = a.structSchema(x.Underlying().(*types.Struct))
				delete(a.inProgress, name)
			}
			return map[string]any{"$ref": "#/components/schemas/" + name}
		}
		s := a.schema(x.Underlying())
		if m, ok := s.(map[string]any); ok {
			if enum := a.enumOf(x); len(enum) > 1 {
				m["enum"] = enum
			}
		}
		return s
	case *types.Basic:
		switch {
		case x.Info()&types.IsBoolean != 0:
			return map[string]any{"type": "boolean"}
		case x.Info()&types.IsInteger != 0:
			return map[string]any{"type": "integer"}
		case x.Info()&types.IsFloat != 0:
			return map[string]any{"type": "number"}
		case x.Info()&types.IsString != 0:
			return map[string]any{"type": "string"}
		}
		return map[string]any{}
	case *types.Slice:
		if b, ok := x.Elem().Underlying().(*types.Basic); ok && b.Kind() == types.Byte {
			return map[string]any{"type": "string", "contentEncoding": "base64"}
		}
		return map[string]any{"type": "array", "items": a.schema(x.Elem())}
	case *types.Array:
		return map[string]any{"type": "array", "items": a.schema(x.Elem()), "minItems": x.Len(), "maxItems": x.Len()}
	case *types.Map:
		return map[string]any{"type": "object", "additionalProperties": a.schema(x.Elem())}
	case *types.Struct:
		return a.structSchema(x)
	}
	// Interfaces and type parameters: any JSON value.
	return map[string]any{}
}

func typeName(n *types.Named) string {
	if n.Obj().Pkg() == nil {
		return n.Obj().Name()
	}
	return n.Obj().Pkg().Name() + "." + n.Obj().Name()
}

// enumOf lists the constants declared for a named basic type in its package.
func (a *analyser) enumOf(n *types.Named) []any {
	if _, ok := n.Underlying().(*types.Basic); !ok || n.Obj().Pkg() == nil {
		return nil
	}
	scope := n.Obj().Pkg().Scope()
	var out []any
	for _, name := range scope.Names() {
		c, ok := scope.Lookup(name).(*types.Const)
		if !ok || !c.Exported() || !types.Identical(c.Type(), n) {
			continue
		}
		switch c.Val().Kind() {
		case constant.String:
			out = append(out, constant.StringVal(c.Val()))
		case constant.Int:
			if v, ok := constant.Int64Val(c.Val()); ok {
				out = append(out, v)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) })
	// Duplicate values (aliases) are listed once.
	dedup := out[:0]
	for i, v := range out {
		if i == 0 || fmt.Sprint(v) != fmt.Sprint(out[i-1]) {
			dedup = append(dedup, v)
		}
	}
	return dedup
}

func (a *analyser) structSchema(st *types.Struct) map[string]any {
	props := map[string]any{}
	a.addFields(st, props, 0)
	s := map[string]any{"type": "object", "properties": props}
	return s
}

func (a *analyser) addFields(st *types.Struct, props map[string]any, depth int) {
	if depth > 8 {
		return
	}
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		tag := reflect.StructTag(st.Tag(i)).Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if f.Embedded() && name == "" {
			ft := f.Type()
			if p, ok := ft.(*types.Pointer); ok {
				ft = p.Elem()
			}
			if est, ok := ft.Underlying().(*types.Struct); ok {
				if n, ok := types.Unalias(ft).(*types.Named); !ok || !a.implements(n, a.marshaler) {
					a.addFields(est, props, depth+1)
					continue
				}
			}
			if !f.Exported() {
				continue
			}
		}
		if !f.Exported() {
			continue
		}
		switch f.Type().Underlying().(type) {
		case *types.Chan, *types.Signature:
			continue
		}
		if name == "" {
			name = f.Name()
		}
		if _, dup := props[name]; dup {
			continue
		}
		var fs any
		if hasOpt(opts, "string") {
			fs = map[string]any{"type": "string"}
		} else {
			fs = a.schema(f.Type())
			if _, isPtr := types.Unalias(f.Type()).(*types.Pointer); isPtr && !hasOpt(opts, "omitempty") {
				fs = nullable(fs)
			}
		}
		props[name] = fs
	}
}

// nullable allows null as well: a nil pointer field encodes as null.
func nullable(s any) any {
	m, ok := s.(map[string]any)
	if !ok {
		return s
	}
	if _, ref := m["$ref"]; ref {
		return map[string]any{"anyOf": []any{m, map[string]any{"type": "null"}}}
	}
	if t, ok := m["type"].(string); ok {
		m["type"] = []any{t, "null"}
	}
	return m
}

func hasOpt(opts, want string) bool {
	for _, o := range strings.Split(opts, ",") {
		if o == want {
			return true
		}
	}
	return false
}
