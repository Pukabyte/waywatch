// Package geotest writes tiny MaxMind DB files for tests. It is never linked
// into the Waywatch binary.
package geotest

import (
	"bytes"
	"encoding/binary"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// A tiny MaxMind DB writer for tests (format: maxmind.github.io/MaxMind-DB).
// It writes an IPv4 tree with 24-bit records, which is all the tests need.

// Rec is the data of one network.
type Rec struct {
	Country, ISO, City, Region string
	Lat, Lon                   float64
}

func ctrl(typ, size int) []byte {
	if typ <= 7 {
		return []byte{byte(typ<<5 | size)}
	}
	return []byte{byte(size), byte(typ - 7)}
}

func encStr(s string) []byte { return append(ctrl(2, len(s)), s...) }
func encU16(v int) []byte {
	if v == 0 {
		return ctrl(5, 0)
	}
	return append(ctrl(5, 2), byte(v>>8), byte(v))
}
func encU32(v uint32) []byte {
	return append(ctrl(6, 4), byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}
func encF64(v float64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, math.Float64bits(v))
	return append(ctrl(3, 8), b...)
}
func encMap(kv ...[]byte) []byte { // alternating key, value
	out := ctrl(7, len(kv)/2)
	for _, b := range kv {
		out = append(out, b...)
	}
	return out
}
func names(en string) []byte { return encMap(encStr("names"), encMap(encStr("en"), encStr(en))) }

func (r Rec) encode() []byte {
	kv := [][]byte{
		encStr("country"), encMap(encStr("iso_code"), encStr(r.ISO), encStr("names"), encMap(encStr("en"), encStr(r.Country))),
	}
	if r.City != "" {
		kv = append(kv, encStr("city"), names(r.City))
		kv = append(kv, encStr("location"), encMap(encStr("latitude"), encF64(r.Lat), encStr("longitude"), encF64(r.Lon)))
	}
	if r.Region != "" {
		kv = append(kv, encStr("subdivisions"), append([]byte{1, 4}, encMap(encStr("names"), encMap(encStr("en"), encStr(r.Region)))...))
	}
	return encMap(kv...)
}

type node struct {
	child [2]*node
	data  int // data offset+1, 0 = none
}

// WriteDB writes an IPv4 database mapping CIDR prefixes to records and returns
// its path.
func WriteDB(t testing.TB, dbType string, recs map[string]Rec) string {
	t.Helper()
	root := &node{}
	var data bytes.Buffer
	prefixes := make([]string, 0, len(recs))
	for p := range recs {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, ps := range prefixes {
		pfx := netip.MustParsePrefix(ps)
		off := data.Len()
		data.Write(recs[ps].encode())
		a := pfx.Addr().As4()
		n := root
		for i := 0; i < pfx.Bits(); i++ {
			bit := (a[i/8] >> (7 - i%8)) & 1
			if n.child[bit] == nil {
				n.child[bit] = &node{}
			}
			n = n.child[bit]
		}
		n.data = off + 1
	}
	var nodes []*node
	var walk func(n *node)
	idx := map[*node]int{}
	walk = func(n *node) {
		idx[n] = len(nodes)
		nodes = append(nodes, n)
		for _, c := range n.child {
			if c != nil && c.data == 0 {
				walk(c)
			}
		}
	}
	walk(root)
	count := len(nodes)
	rec := func(c *node) uint32 {
		switch {
		case c == nil:
			return uint32(count)
		case c.data != 0:
			return uint32(count + 16 + c.data - 1)
		default:
			return uint32(idx[c])
		}
	}
	var out bytes.Buffer
	for _, n := range nodes {
		l, r := rec(n.child[0]), rec(n.child[1])
		out.Write([]byte{byte(l >> 16), byte(l >> 8), byte(l), byte(r >> 16), byte(r >> 8), byte(r)})
	}
	out.Write(make([]byte, 16))
	out.Write(data.Bytes())
	out.WriteString("\xAB\xCD\xEFMaxMind.com")
	out.Write(encMap(
		encStr("node_count"), encU32(uint32(count)),
		encStr("record_size"), encU16(24),
		encStr("ip_version"), encU16(4),
		encStr("database_type"), encStr(dbType),
		encStr("binary_format_major_version"), encU16(2),
		encStr("binary_format_minor_version"), encU16(0),
		encStr("build_epoch"), encU32(1700000000),
	))
	path := filepath.Join(t.TempDir(), "test.mmdb")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
