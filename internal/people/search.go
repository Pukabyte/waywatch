package people

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// How closely a name matches a search, closest first.
const (
	matchExact = iota
	matchPrefix
	matchWord
	matchInside
	matchTypo
	matchNone
)

// nameMatch says how closely name matches q; both are lower case. A search of
// four letters or more may have one wrong, missing, extra or swapped letter,
// and of eight or more two.
func nameMatch(name, q string) int {
	name = strings.TrimSpace(name)
	if name == q {
		return matchExact
	}
	if strings.HasPrefix(name, q) {
		return matchPrefix
	}
	notWord := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	if strings.Contains(name, q) {
		for i := range name {
			if i > 0 && notWord(rune(name[i-1])) && strings.HasPrefix(name[i:], q) {
				return matchWord
			}
		}
		return matchInside
	}
	want := []rune(q)
	allowed := 0
	switch {
	case len(want) >= 8:
		allowed = 2
	case len(want) >= 4:
		allowed = 1
	}
	if allowed > 0 {
		for _, start := range append([]string{name}, strings.FieldsFunc(name, notWord)...) {
			if typos([]rune(start), want) <= allowed {
				return matchTypo
			}
		}
	}
	return matchNone
}

// typos is the fewest single-letter edits (a swap of neighbours counts as one)
// that turn q into the beginning of name.
func typos(name, q []rune) int {
	name = name[:min(len(name), len(q)+2)]
	var before []int
	row := make([]int, len(name)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(q); i++ {
		next := make([]int, len(name)+1)
		next[0] = i
		for j := 1; j <= len(name); j++ {
			cost := 1
			if q[i-1] == name[j-1] {
				cost = 0
			}
			next[j] = min(row[j]+1, next[j-1]+1, row[j-1]+cost)
			if i > 1 && j > 1 && q[i-1] == name[j-2] && q[i-2] == name[j-1] {
				next[j] = min(next[j], before[j-2]+1)
			}
		}
		before, row = row, next
	}
	return slices.Min(row)
}

// Search returns one page of the people visible in scope and how many match.
// q is compared with the person's name, the names of the accounts in scope,
// their WHMCS client IDs and, with byEmail, their addresses. The closest match
// comes first; names with a typo are returned only when nothing else matches.
// An empty q matches everyone, by name.
func (s *Store) Search(ctx context.Context, scope []int64, q string, byEmail bool, limit, offset int) ([]Person, int, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	client, _ := strconv.ParseInt(q, 10, 64)
	cond, args := scopeCond(scope, "u.server_id")
	// Play totals are left out here and read for the returned page only.
	rows, err := s.db.R.QueryContext(ctx, `SELECT p.id, p.display_name, u.id IS NOT NULL, COALESCE(u.name,''), COALESCE(u.whmcs_client_id,0), COALESCE(u.email,'')
		FROM people p LEFT JOIN media_users u ON u.person_id=p.id AND `+cond+`
		ORDER BY p.display_name COLLATE NOCASE, p.id`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	type hit struct {
		id   int64
		rank int
	}
	var hits []hit
	for rows.Next() {
		var id, whmcs int64
		var person, account, email string
		var visible bool
		if err := rows.Scan(&id, &person, &visible, &account, &whmcs, &email); err != nil {
			return nil, 0, err
		}
		if scope != nil && !visible {
			continue
		}
		rank := min(nameMatch(strings.ToLower(person), q), nameMatch(strings.ToLower(account), q))
		switch {
		case q == "":
			rank = matchExact
		case client > 0 && whmcs == client:
			rank = matchExact
		case byEmail && strings.Contains(strings.ToLower(email), q):
			rank = min(rank, matchInside)
		}
		if n := len(hits); n > 0 && hits[n-1].id == id {
			hits[n-1].rank = min(hits[n-1].rank, rank)
		} else {
			hits = append(hits, hit{id, rank})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return cmp.Compare(a.rank, b.rank) })
	worst := matchInside
	if len(hits) > 0 && hits[0].rank == matchTypo {
		worst = matchTypo
	}
	hits = slices.DeleteFunc(hits, func(h hit) bool { return h.rank > worst })
	total := len(hits)
	offset = min(offset, total)
	page := hits[offset:min(offset+limit, total)]
	ids := make([]int64, len(page))
	for i, h := range page {
		ids[i] = h.id
	}
	list, err := s.list(ctx, scope, ids)
	if err != nil {
		return nil, 0, err
	}
	slices.SortFunc(list, func(a, b Person) int { return cmp.Compare(slices.Index(ids, a.ID), slices.Index(ids, b.ID)) })
	return list, total, nil
}
