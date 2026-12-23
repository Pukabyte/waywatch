package database

import (
	"strings"
	"unicode/utf8"
)

// TrigramMatch returns an FTS5 query for a trigram index that every text
// containing v matches: all of its Trigrams. It returns "" when the index
// cannot serve v and every text has to be read.
func TrigramMatch(v string) string { return strings.Join(Trigrams(v), " AND ") }

// Trigrams returns the distinct three-character pieces of v, each an FTS5
// query for a trigram index that every text containing v matches. The index
// folds case, so it matches at least what LIKE does; callers check the
// candidates with LIKE. There are none when v is shorter than three
// characters, or holds a NUL or invalid UTF-8, which LIKE and the index read
// differently.
func Trigrams(v string) []string {
	r := []rune(v)
	if len(r) < 3 || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
		return nil
	}
	seen := map[string]bool{}
	var parts []string
	for i := 0; i+3 <= len(r); i++ {
		t := string(r[i : i+3])
		if seen[t] {
			continue
		}
		seen[t] = true
		parts = append(parts, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`)
	}
	return parts
}
