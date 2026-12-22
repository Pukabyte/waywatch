package plex

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// localLibCursor is deliberately separate from libCursor.  The latter is an
// API offset and is safe to resume through the API; this cursor is an ordered
// SQLite id position and must stay on the local source that produced it.
//
// The filter and library are part of the cursor so a saved job cannot quietly
// resume a different listing after its configuration changes.
type localLibCursor struct {
	libraryID string
	types     []string
	phase     int
	lastID    int64
	filtered  bool
	since     int64
}

func (c localLibCursor) encode() string {
	since := "-"
	if c.filtered {
		since = strconv.FormatInt(c.since, 10)
	}
	return "v2l:" + c.libraryID + ":" + strings.Join(c.types, ",") + ":" +
		strconv.Itoa(c.phase) + ":" + strconv.FormatInt(c.lastID, 10) + ":" + since
}

func isLocalLibCursor(s string) bool { return strings.HasPrefix(s, "v2l:") }

func decodeLocalLibCursor(s, libraryID string, changedSince time.Time) (localLibCursor, error) {
	if len(s) > 256 {
		return localLibCursor{}, errors.New("cursor too long")
	}
	parts := strings.Split(s, ":")
	if len(parts) != 6 || parts[0] != "v2l" {
		return localLibCursor{}, errors.New("unknown local cursor format")
	}
	if parts[1] != libraryID {
		return localLibCursor{}, errors.New("cursor belongs to a different library")
	}
	types := strings.Split(parts[2], ",")
	if len(types) == 0 || len(types) > 2 {
		return localLibCursor{}, errors.New("invalid cursor types")
	}
	for _, typ := range types {
		if !validPhaseType[typ] {
			return localLibCursor{}, fmt.Errorf("invalid cursor type %q", typ)
		}
	}
	phase, err := strconv.Atoi(parts[3])
	if err != nil || phase < 0 || phase >= len(types) {
		return localLibCursor{}, errors.New("invalid cursor phase")
	}
	lastID, err := strconv.ParseInt(parts[4], 10, 64)
	if err != nil || lastID < 0 {
		return localLibCursor{}, errors.New("invalid cursor id")
	}
	filtered := !changedSince.IsZero()
	wantSince := int64(0)
	if filtered {
		wantSince = changedSince.Unix()
	}
	if parts[5] == "-" {
		if filtered {
			return localLibCursor{}, errors.New("cursor filter does not match request")
		}
	} else {
		since, err := strconv.ParseInt(parts[5], 10, 64)
		if err != nil || !filtered || since != wantSince {
			return localLibCursor{}, errors.New("cursor filter does not match request")
		}
	}
	return localLibCursor{libraryID: libraryID, types: types, phase: phase, lastID: lastID, filtered: filtered, since: wantSince}, nil
}
