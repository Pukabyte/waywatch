package rollups

import (
	"context"
	"database/sql"
	"strconv"
)

// writer recomputes days inside one write transaction.
type writer struct {
	ctx                   context.Context
	tx                    *sql.Tx
	delHours, delDim      *sql.Stmt
	read, insHour, insDim *sql.Stmt
}

func newWriter(ctx context.Context, tx *sql.Tx) (*writer, error) {
	w := &writer{ctx: ctx, tx: tx}
	var err error
	prep := func(q string) *sql.Stmt {
		if err != nil {
			return nil
		}
		var st *sql.Stmt
		st, err = tx.PrepareContext(ctx, q)
		return st
	}
	w.delHours = prep(`DELETE FROM play_rollup_hours WHERE hour>=? AND hour<?`)
	w.delDim = prep(`DELETE FROM play_rollups WHERE dim=? AND grain=? AND start=?`)
	w.read = prep(`SELECT server_id, started_at, COALESCE(media_user_id,0), user_name, client, COALESCE(device_id,0), device_name,
		play_method, item_type, source_video_codec, outcome, watched_ms, paused_ms, est_bytes, item_remote_id, title, series_title,
		source_width, source_height, stream_width, stream_height, transcode_reasons
		FROM plays WHERE state='ended' AND started_at>=? AND started_at<?`)
	w.insHour = prep(`INSERT INTO play_rollup_hours(hour,server_id,plays,watched_ms,paused_ms,est_bytes,direct_play,direct_stream,transcode,unknown_method,completed,abandoned)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
	w.insDim = prep(`INSERT INTO play_rollups(dim,grain,start,server_id,key,label,extra,plays,watched_ms) VALUES(?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

func (w *writer) close() {
	for _, st := range []*sql.Stmt{w.delHours, w.delDim, w.read, w.insHour, w.insDim} {
		if st != nil {
			st.Close()
		}
	}
}

type hourKey struct{ hour, server int64 }

type hourAgg struct {
	plays, watched, paused, bytes                int64
	directPlay, directStream, transcode, unknown int64
	completed, abandoned                         int64
}

type dimKey struct {
	dim    string
	server int64
	key    string
}

type dimAgg struct {
	label, extra   string
	plays, watched int64
}

// recomputeDay replaces the hour rows and the day rows (day dimensions)
// of the UTC day starting at d with fresh aggregates of its finished plays.
func (w *writer) recomputeDay(d int64) error {
	if _, err := w.delHours.ExecContext(w.ctx, d, d+Day); err != nil {
		return err
	}
	return w.recompute(d, d+Day, GrainDay, true)
}

// recompute aggregates the finished plays that started in [from, to) into
// rows of the given grain for the dimensions kept at that grain (and hour
// rows when hours is set), replacing the existing ones.
func (w *writer) recompute(from, to int64, grain int, withHours bool) error {
	keep := map[string]bool{}
	for _, dim := range Dims {
		if MonthOnly(dim) == (grain == GrainMonth) {
			keep[dim] = true
			if _, err := w.delDim.ExecContext(w.ctx, dim, grain, from); err != nil {
				return err
			}
		}
	}
	rows, err := w.read.QueryContext(w.ctx, from, to)
	if err != nil {
		return err
	}
	hours := map[hourKey]*hourAgg{}
	var hourOrder []hourKey
	dims := map[dimKey]*dimAgg{}
	var dimOrder []dimKey
	add := func(dim string, server int64, key, label, extra string, watched int64) {
		if !keep[dim] {
			return
		}
		k := dimKey{dim, server, key}
		a := dims[k]
		if a == nil {
			a = &dimAgg{label: label, extra: extra}
			dims[k] = a
			dimOrder = append(dimOrder, k)
		}
		a.label = max(a.label, label)
		a.extra = max(a.extra, extra)
		a.plays++
		a.watched += watched
	}
	for rows.Next() {
		var server, started, user, device, watched, paused int64
		var userName, client, deviceName, method, itemType, codec, itemID, title, series, reasons string
		var outcome sql.NullString
		var bytes, sw, sh, ow, oh sql.NullInt64
		if err := rows.Scan(&server, &started, &user, &userName, &client, &device, &deviceName, &method, &itemType, &codec, &outcome,
			&watched, &paused, &bytes, &itemID, &title, &series, &sw, &sh, &ow, &oh, &reasons); err != nil {
			rows.Close()
			return err
		}
		if withHours {
			hk := hourKey{started - started%Hour, server}
			h := hours[hk]
			if h == nil {
				h = &hourAgg{}
				hours[hk] = h
				hourOrder = append(hourOrder, hk)
			}
			h.plays++
			h.watched += watched
			h.paused += paused
			h.bytes += bytes.Int64
			switch method {
			case "direct_play":
				h.directPlay++
			case "direct_stream":
				h.directStream++
			case "transcode":
				h.transcode++
			case "unknown":
				h.unknown++
			}
			switch outcome.String {
			case "completed":
				h.completed++
			case "abandoned":
				h.abandoned++
			}
		}

		add(DimUser, server, strconv.FormatInt(user, 10), orDefault(userName, "Unknown user"), "", watched)
		add(DimClient, server, client, orDefault(client, "Unknown"), "", watched)
		add(DimDevice, server, strconv.FormatInt(device, 10), orDefault(deviceName, "Unknown"), "", watched)
		add(DimMethod, server, method, method, "", watched)
		add(DimItemType, server, itemType, itemType, "", watched)
		add(DimVideoCodec, server, codec, orDefault(codec, "Unknown"), "", watched)
		outcomeLabel := "unknown"
		if outcome.Valid {
			outcomeLabel = outcome.String
		}
		add(DimOutcome, server, outcome.String, outcomeLabel, "", watched)
		src := orDefault(ResolutionLabel(sw, sh), "Unknown")
		add(DimSourceRes, server, src, src, "", watched)
		str := orDefault(StreamResolution(method, sw, sh, ow, oh), "Unknown")
		add(DimStreamRes, server, str, str, "", watched)
		if method == "transcode" {
			rs := TranscodeReasons(reasons)
			if len(rs) == 0 {
				add(DimReason, server, "unreported", "Not reported", "", watched)
			}
			for _, r := range rs {
				add(DimReason, server, r, r, "", watched)
			}
		}
		switch itemType {
		case "movie", "episode", "track":
			add(DimItemPrefix+itemType, server, itemID, title, series, watched)
		}
		if itemType == "episode" && series != "" {
			add(DimShow, server, series, itemID, "", watched)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, k := range hourOrder {
		h := hours[k]
		if _, err := w.insHour.ExecContext(w.ctx, k.hour, k.server, h.plays, h.watched, h.paused, h.bytes,
			h.directPlay, h.directStream, h.transcode, h.unknown, h.completed, h.abandoned); err != nil {
			return err
		}
	}
	for _, k := range dimOrder {
		a := dims[k]
		if _, err := w.insDim.ExecContext(w.ctx, k.dim, grain, from, k.server, k.key, a.label, a.extra, a.plays, a.watched); err != nil {
			return err
		}
	}
	return nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
