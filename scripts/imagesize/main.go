// Command imagesize reports the size of container images exported as OCI
// archives (docker buildx build --output type=oci,dest=image.tar), per
// platform, as a Markdown table for a CI job summary.
//
//	imagesize waywatch=waywatch.oci.tar waywatch-agent=agent.oci.tar
//
// The compressed size is the sum of the layer and config blobs of a
// platform's manifest: what a registry stores and a pull downloads. The
// uncompressed size of a loaded image (docker image inspect) is larger; the
// agent smoke test job reports that one for linux/amd64. Attestation
// manifests are skipped.
package main

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

type descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Platform    *platform         `json:"platform,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type platform struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Variant      string `json:"variant,omitempty"`
}

func (p *platform) String() string {
	if p == nil {
		return "unknown"
	}
	s := p.OS + "/" + p.Architecture
	if p.Variant != "" {
		s += "/" + p.Variant
	}
	return s
}

type index struct {
	MediaType string       `json:"mediaType"`
	Manifests []descriptor `json:"manifests"`
}

type manifest struct {
	MediaType string       `json:"mediaType"`
	Config    descriptor   `json:"config"`
	Layers    []descriptor `json:"layers"`
}

// Size is the compressed size of one platform's image.
type Size struct {
	Platform string
	Bytes    int64
	Layers   int
}

// readArchive returns index.json and the JSON blobs of an OCI archive,
// keyed by digest. Layer blobs are skipped; their sizes come from the
// manifests.
func readArchive(r io.Reader) ([]byte, map[string][]byte, error) {
	tr := tar.NewReader(r)
	var idx []byte
	blobs := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		name := strings.TrimPrefix(h.Name, "./")
		switch {
		case name == "index.json":
			if idx, err = io.ReadAll(io.LimitReader(tr, 1<<20)); err != nil {
				return nil, nil, err
			}
		case strings.HasPrefix(name, "blobs/") && h.Size <= 1<<20:
			// Manifests and indexes are small; read them all and let the walk
			// pick what it needs.
			parts := strings.Split(name, "/")
			if len(parts) != 3 {
				continue
			}
			b, err := io.ReadAll(tr)
			if err != nil {
				return nil, nil, err
			}
			if len(b) > 0 && b[0] == '{' {
				blobs[parts[1]+":"+parts[2]] = b
			}
		}
	}
	if idx == nil {
		return nil, nil, errors.New("no index.json: not an OCI archive")
	}
	return idx, blobs, nil
}

// Sizes walks the archive's index (and nested indexes) to every image
// manifest and adds up its blobs.
func Sizes(r io.Reader) ([]Size, error) {
	idx, blobs, err := readArchive(r)
	if err != nil {
		return nil, err
	}
	var out []Size
	var walk func(raw []byte, plat *platform, depth int) error
	walk = func(raw []byte, plat *platform, depth int) error {
		if depth > 4 {
			return errors.New("indexes nested too deeply")
		}
		var ix index
		if err := json.Unmarshal(raw, &ix); err != nil {
			return err
		}
		if len(ix.Manifests) > 0 {
			for _, d := range ix.Manifests {
				if d.Annotations["vnd.docker.reference.type"] == "attestation-manifest" {
					continue
				}
				b, ok := blobs[d.Digest]
				if !ok {
					return fmt.Errorf("blob %s missing from the archive", d.Digest)
				}
				p := plat
				if d.Platform != nil {
					p = d.Platform
				}
				if err := walk(b, p, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		var m manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		if len(m.Layers) == 0 {
			return nil
		}
		s := Size{Platform: plat.String(), Bytes: m.Config.Size, Layers: len(m.Layers)}
		for _, l := range m.Layers {
			s.Bytes += l.Size
		}
		out = append(out, s)
		return nil
	}
	if err := walk(idx, nil, 0); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Platform < out[j].Platform })
	return out, nil
}

func mib(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: imagesize name=archive.tar ...")
		os.Exit(2)
	}
	fmt.Println("| Image | Platform | Compressed size | Layers |")
	fmt.Println("|---|---|---:|---:|")
	failed := false
	for _, arg := range os.Args[1:] {
		name, path, ok := strings.Cut(arg, "=")
		if !ok {
			name, path = arg, arg
		}
		f, err := os.Open(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
			continue
		}
		sizes, err := Sizes(f)
		f.Close()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			failed = true
			continue
		}
		for _, s := range sizes {
			fmt.Printf("| %s | %s | %s (%d bytes) | %d |\n", name, s.Platform, mib(s.Bytes), s.Bytes, s.Layers)
		}
	}
	if failed {
		os.Exit(1)
	}
}
