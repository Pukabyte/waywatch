package sessions

import (
	"context"
	"database/sql"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// SyncInventory refreshes users and libraries from a provider. Rows for
// users or libraries no longer on the server are kept (history references
// them); libraries that disappeared get their item count cleared.
//
// The first successful user sync of a server sets its inventory baseline.
// Users inserted by that sync are existing accounts, not new ones, so
// user.new events are only published by later syncs.
func (s *Store) SyncInventory(ctx context.Context, serverID int64, prov providers.Provider, caps providers.Capabilities) error {
	now := database.NowMS()
	baseline, err := hasBaseline(ctx, s.db.R, serverID)
	if err != nil {
		return err
	}
	var found *discoveries
	if baseline {
		found = &discoveries{}
	}
	if ul, ok := prov.(providers.UserLister); ok && caps.Has(providers.CapUsers) {
		users, err := ul.Users(ctx)
		if err != nil {
			return err
		}
		err = s.db.Tx(ctx, func(tx *sql.Tx) error {
			var batch []NewUser
			for _, u := range users {
				if u.ID == "" {
					continue
				}
				known, err := exists(ctx, tx, "media_users", serverID, u.ID)
				if err != nil {
					return err
				}
				if !known {
					batch = append(batch, NewUser{ServerID: serverID, UserID: u.ID, UserName: u.Name, Source: "inventory"})
				}
				var last any
				if !u.LastActivity.IsZero() {
					last = u.LastActivity.UnixMilli()
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO media_users(server_id,remote_id,name,is_admin,is_disabled,first_seen_at,last_seen_at,last_activity_at)
					VALUES(?,?,?,?,?,?,?,?)
					ON CONFLICT(server_id,remote_id) DO UPDATE SET name=excluded.name, is_admin=excluded.is_admin,
						is_disabled=excluded.is_disabled, last_seen_at=excluded.last_seen_at,
						last_activity_at=MAX(COALESCE(media_users.last_activity_at,0), COALESCE(excluded.last_activity_at,0))`,
					serverID, u.ID, u.Name, u.IsAdmin, u.IsDisabled, now, now, last); err != nil {
					return err
				}
			}
			if found != nil {
				found.users = batch
			}
			return nil
		})
		if err != nil {
			return err
		}
		if s.AfterUserSync != nil {
			s.AfterUserSync(ctx)
		}
	}
	if s.SyncEmails != nil { // also for servers that cannot list their users
		s.SyncEmails(ctx, serverID, prov)
	}
	if found == nil {
		if _, err := s.db.W.ExecContext(ctx, `UPDATE servers SET inventory_baseline_at=? WHERE id=? AND inventory_baseline_at IS NULL`, now, serverID); err != nil {
			return err
		}
	}
	s.publish(serverID, found)
	if ll, ok := prov.(providers.LibraryLister); ok && caps.Has(providers.CapLibraries) {
		libs, err := ll.Libraries(ctx)
		if err != nil {
			return err
		}
		day := time.Now().UTC().Format("2006-01-02")
		return s.db.Tx(ctx, func(tx *sql.Tx) error {
			seen := map[string]bool{}
			for _, l := range libs {
				if l.ID == "" {
					continue
				}
				seen[l.ID] = true
				var count any
				if l.ItemCount != nil {
					count = *l.ItemCount
				}
				var id int64
				if err := tx.QueryRowContext(ctx, `INSERT INTO libraries(server_id,remote_id,name,kind,item_count,updated_at) VALUES(?,?,?,?,?,?)
					ON CONFLICT(server_id,remote_id) DO UPDATE SET name=excluded.name, kind=excluded.kind, item_count=excluded.item_count, updated_at=excluded.updated_at
					RETURNING id`, serverID, l.ID, l.Name, l.Kind, count, now).Scan(&id); err != nil {
					return err
				}
				if l.ItemCount != nil {
					if _, err := tx.ExecContext(ctx, `INSERT INTO library_snapshots(library_id,day,item_count) VALUES(?,?,?)
						ON CONFLICT(library_id,day) DO UPDATE SET item_count=excluded.item_count`, id, day, *l.ItemCount); err != nil {
						return err
					}
				}
			}
			rows, err := tx.QueryContext(ctx, `SELECT remote_id FROM libraries WHERE server_id=?`, serverID)
			if err != nil {
				return err
			}
			var gone []string
			for rows.Next() {
				var rid string
				if err := rows.Scan(&rid); err != nil {
					rows.Close()
					return err
				}
				if !seen[rid] {
					gone = append(gone, rid)
				}
			}
			rows.Close()
			for _, rid := range gone {
				if _, err := tx.ExecContext(ctx, `UPDATE libraries SET item_count=NULL, updated_at=? WHERE server_id=? AND remote_id=?`, now, serverID, rid); err != nil {
					return err
				}
			}
			return nil
		})
	}
	return nil
}
