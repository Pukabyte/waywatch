// Command openapigen regenerates internal/api/openapi_gen.json, the part of
// the OpenAPI document derived from the handlers' source (parameters,
// request and response schemas). Run it through go generate:
//
//	go generate ./internal/api
//
// or directly: go run ./scripts/openapigen -dir internal/api.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/TaakoOfficial/waywatch/internal/api/openapigen"
)

func main() {
	dir := flag.String("dir", ".", "directory of package api")
	out := flag.String("out", "openapi_gen.json", "output file (relative paths are relative to -dir)")
	flag.Parse()
	b, err := openapigen.Generate(*dir)
	if err != nil {
		log.Fatal(err)
	}
	path := *out
	if !filepath.IsAbs(path) {
		path = filepath.Join(*dir, path)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		log.Fatal(err)
	}
}
