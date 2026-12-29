package rules

import (
	"context"
	"fmt"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// CondManyPlays matches accounts that start far more plays than a person
// could watch, such as a script opening every title to index a library. It
// counts the stored plays, short attempts and scheduled imports included:
// attempts can begin and end between two polls of the live sessions.
const CondManyPlays ConditionKind = "many_plays"

// attemptsRefresh is how often the counts are read again.
const attemptsRefresh = time.Minute

// Attempts is how many plays one user started with one combination of the
// attributes that filters and exceptions look at.
type Attempts struct {
	Session
	Count, Short int
}

func init() {
	Register(ConditionDef{
		Kind: CondManyPlays, Name: "Unusually many plays", Category: "playback", Available: true, Subject: "user",
		Description: "One account started more plays within the window than the given number, including attempts too short to count as a play. Nobody watches hundreds of titles a day, so this usually means a script or tool is opening items to index or download the library.",
		Params: []ParamDef{
			{Key: "max_plays", Label: "Maximum plays", Type: ParamInt, Min: 5, Max: 100000, Default: 200.0, Unit: "plays",
				Description: "The rule fires when an account started more plays than this within the window. 200 in 24 hours is one every 7 minutes, day and night."},
			{Key: "window_minutes", Label: "Window", Type: ParamInt, Min: 5, Max: 10080, Default: 1440.0, Unit: "minutes",
				Description: "How far back plays are counted (at most 7 days)."},
			{Key: "across_linked", Label: "Combine linked accounts", Type: ParamBool, Default: false,
				Description: "Count the plays of accounts linked to the same person together, across servers."},
		},
		Filters:    []string{FilterServers, FilterUsers, FilterClients, FilterDevices, FilterLibraries, FilterItemTypes},
		Exceptions: allExceptions, Actions: []ActionKind{ActNotify}, Replay: ReplayNone, DefaultCooldownSeconds: 24 * 3600,
		Note:     "Attempts that begin and end between two updates of a server are only known from its own history: turn on the scheduled history import for that server to count them.",
		Evaluate: evalManyPlays,
	})
}

func evalManyPlays(r *Rule, w *World) []Match {
	limit := r.Params.Int("max_plays")
	type total struct {
		Match
		plays, short int
	}
	totals := map[string]*total{}
	var order []string
	for _, a := range w.Attempts[r.Params.Int("window_minutes")] {
		if !r.counts(a.Session) {
			continue
		}
		key, label, _ := subjectOf(a.Session, r.Params.Bool("across_linked"), w)
		t := totals[key]
		if t == nil {
			t = &total{Match: Match{SubjectKey: key, Subject: label, ServerID: a.ServerID}}
			totals[key] = t
			order = append(order, key)
		}
		if t.ServerID != a.ServerID {
			t.ServerID = 0
		}
		t.plays += a.Count
		t.short += a.Short
	}
	var out []Match
	for _, key := range order {
		t := totals[key]
		if t.plays <= limit {
			continue
		}
		t.Value, t.Threshold, t.Unit = float64(t.plays), float64(limit), "plays"
		t.Summary = fmt.Sprintf("%s started %d plays in the last %s (more than %d). %d of them were too short to count as a play.",
			t.Subject, t.plays, windowText(r), limit, t.short)
		t.Sessions, t.Targets = []Session{}, []Session{}
		out = append(out, t.Match)
	}
	return out
}

// loadAttempts counts the plays started since the given time.
func loadAttempts(ctx context.Context, db *database.DB, since time.Time) ([]Attempts, error) {
	rows, err := db.R.QueryContext(ctx, `SELECT p.server_id,s.name,COALESCE(u.remote_id,''),COALESCE(u.name,p.user_name),COALESCE(d.remote_id,''),p.device_name,
		p.client,p.ip_address,p.item_type,p.library_remote_id,COUNT(*),SUM(p.state='short')`+playFrom+`
		WHERE p.started_at>=? AND (p.media_user_id IS NOT NULL OR p.user_name<>'')
		GROUP BY 1,2,3,4,5,6,7,8,9,10 ORDER BY 1,4,3`, since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attempts{}
	for rows.Next() {
		var a Attempts
		if err := rows.Scan(&a.ServerID, &a.ServerName, &a.UserID, &a.UserName, &a.DeviceID, &a.DeviceName,
			&a.Client, &a.Address, &a.ItemType, &a.LibraryID, &a.Count, &a.Short); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// refreshAttempts reads the counts for the window of every enabled rule that
// needs them, at most once a minute unless a new window appears.
func (e *Engine) refreshAttempts(ctx context.Context, now time.Time, rules []*Rule) {
	fresh := now.Sub(e.attemptsAt) < attemptsRefresh
	next := map[int][]Attempts{}
	for _, r := range rules {
		if !r.Enabled || r.Condition != CondManyPlays {
			continue
		}
		window := r.Params.Int("window_minutes")
		if next[window] != nil {
			continue
		}
		if have := e.attempts[window]; fresh && have != nil {
			next[window] = have
			continue
		}
		list, err := loadAttempts(ctx, e.db, now.Add(-time.Duration(window)*time.Minute))
		if err != nil {
			if ctx.Err() == nil {
				e.log.Warn("rules: count recent plays", "err", err)
			}
			return
		}
		next[window] = list
	}
	e.attempts = next
	if !fresh {
		e.attemptsAt = now
	}
}
