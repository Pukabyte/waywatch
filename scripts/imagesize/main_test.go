package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// ociArchive builds a minimal OCI layout like buildx's type=oci exporter: an
// index.json pointing to an image index with one manifest per platform plus
// an attestation manifest.
func ociArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(name string, b []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	blob := func(v any) descriptor {
		b, _ := json.Marshal(v)
		sum := sha256.Sum256(b)
		d := descriptor{Digest: "sha256:" + hex.EncodeToString(sum[:]), Size: int64(len(b))}
		add("blobs/sha256/"+hex.EncodeToString(sum[:]), b)
		return d
	}
	amd := blob(manifest{MediaType: "application/vnd.oci.image.manifest.v1+json", Config: descriptor{Size: 1000},
		Layers: []descriptor{{Size: 2_000_000}, {Size: 500}}})
	amd.Platform = &platform{OS: "linux", Architecture: "amd64"}
	arm := blob(manifest{Config: descriptor{Size: 1000}, Layers: []descriptor{{Size: 1_900_000}}})
	arm.Platform = &platform{OS: "linux", Architecture: "arm64"}
	att := blob(manifest{Config: descriptor{Size: 10}, Layers: []descriptor{{Size: 99}}})
	att.Platform = &platform{OS: "unknown", Architecture: "unknown"}
	att.Annotations = map[string]string{"vnd.docker.reference.type": "attestation-manifest"}
	inner := blob(index{MediaType: "application/vnd.oci.image.index.v1+json", Manifests: []descriptor{arm, amd, att}})
	idx, _ := json.Marshal(index{Manifests: []descriptor{inner}})
	add("oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`))
	add("index.json", idx)
	add("blobs/sha256/layerdata", bytes.Repeat([]byte{0}, 4096)) // a layer body, not JSON
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSizes(t *testing.T) {
	sizes, err := Sizes(bytes.NewReader(ociArchive(t)))
	if err != nil {
		t.Fatal(err)
	}
	want := []Size{{"linux/amd64", 2_001_500, 2}, {"linux/arm64", 1_901_000, 1}}
	if len(sizes) != len(want) {
		t.Fatalf("sizes = %+v", sizes)
	}
	for i := range want {
		if sizes[i] != want[i] {
			t.Errorf("size %d = %+v, want %+v", i, sizes[i], want[i])
		}
	}
}

func TestNotAnArchive(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.Close()
	if _, err := Sizes(&buf); err == nil {
		t.Fatal("empty tar accepted")
	}
}
