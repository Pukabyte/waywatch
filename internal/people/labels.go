package people

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Label kinds. A user can carry any number of labels but belongs to at most
// one group.
const (
	KindLabel = "label"
	KindGroup = "group"
)

// Limits on labels.
const (
	MaxLabels         = 200
	MaxLabelsPerUser  = 50
	maxDescriptionLen = 300
)

// colorPattern accepts an empty color or a #rrggbb value; the UI picks from
// a fixed palette, and nothing else is ever put into a style attribute.
var colorPattern = regexp.MustCompile(`^(#[0-9a-fA-F]{6})?$`)

// Label is a label or group with its number of members in scope.
type Label struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Color       string `json:"color"`
	Description string `json:"description"`
	Members     int64  `json:"members"`
}

// LabelRef is a label as attached to a user.
type LabelRef struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Color string `json:"color"`
}

// LabelInput creates or changes a label. Nil fields are left unchanged on
// update.
type LabelInput struct {
	Name        *string `json:"name"`
	Kind        *string `json:"kind"`
	Color       *string `json:"color"`
	Description *string `json:"description"`
}

// Labels lists labels and groups. Members counts only accounts in scope.
func (s *Store) Labels(ctx context.Context, scope []int64) ([]Label, error) {
	cond, args := scopeCond(scope, "u.server_id")
	rows, err := s.db.R.QueryContext(ctx, `SELECT l.id, l.name, l.kind, l.color, l.description,
			(SELECT COUNT(*) FROM media_user_labels m JOIN media_users u ON u.id=m.media_user_id WHERE m.label_id=l.id AND `+cond+`)
		FROM labels l ORDER BY l.kind, l.name COLLATE NOCASE, l.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Label{}
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.ID, &l.Name, &l.Kind, &l.Color, &l.Description, &l.Members); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// GetLabel returns one label (members counted in scope).
func (s *Store) GetLabel(ctx context.Context, id int64, scope []int64) (*Label, error) {
	all, err := s.Labels(ctx, scope)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, ErrNotFound
}

func (in LabelInput) validate(create bool) error {
	if create && in.Name == nil {
		return invalid("a name is required")
	}
	if in.Name != nil {
		n, err := cleanName(*in.Name)
		if err != nil {
			return err
		}
		*in.Name = n
	}
	if in.Kind != nil && *in.Kind != KindLabel && *in.Kind != KindGroup {
		return invalid(`kind must be "label" or "group"`)
	}
	if in.Color != nil && !colorPattern.MatchString(*in.Color) {
		return invalid("color must be empty or #rrggbb")
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if len([]rune(d)) > maxDescriptionLen {
			return invalid(fmt.Sprintf("the description is longer than %d characters", maxDescriptionLen))
		}
		*in.Description = d
	}
	return nil
}

func nameTaken(ctx context.Context, tx *sql.Tx, name string, except int64) error {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM labels WHERE lower(name)=lower(?) AND id<>?`, name, except).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return invalid(fmt.Sprintf("a label or group named %q already exists", name))
}

// CreateLabel adds a label or group.
func (s *Store) CreateLabel(ctx context.Context, in LabelInput) (int64, error) {
	if err := in.validate(true); err != nil {
		return 0, err
	}
	kind, color, desc := KindLabel, "", ""
	if in.Kind != nil {
		kind = *in.Kind
	}
	if in.Color != nil {
		color = *in.Color
	}
	if in.Description != nil {
		desc = *in.Description
	}
	var id int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM labels`).Scan(&n); err != nil {
			return err
		}
		if n >= MaxLabels {
			return invalid(fmt.Sprintf("there can be at most %d labels and groups", MaxLabels))
		}
		if err := nameTaken(ctx, tx, *in.Name, 0); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO labels(name, kind, color, description, created_at) VALUES(?,?,?,?,?)`,
			*in.Name, kind, color, desc, database.NowMS())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// UpdateLabel changes a label. Turning a label into a group is refused while
// a user carries it together with another group, so the at-most-one-group
// rule always holds.
func (s *Store) UpdateLabel(ctx context.Context, id int64, in LabelInput) error {
	if err := in.validate(false); err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var kind string
		if err := tx.QueryRowContext(ctx, `SELECT kind FROM labels WHERE id=?`, id).Scan(&kind); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		sets, args := []string{}, []any{}
		if in.Name != nil {
			if err := nameTaken(ctx, tx, *in.Name, id); err != nil {
				return err
			}
			sets, args = append(sets, "name=?"), append(args, *in.Name)
		}
		if in.Kind != nil && *in.Kind != kind {
			if *in.Kind == KindGroup {
				var clash int
				if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_user_labels m
					JOIN media_user_labels o ON o.media_user_id=m.media_user_id AND o.label_id<>m.label_id
					JOIN labels ol ON ol.id=o.label_id AND ol.kind='group'
					WHERE m.label_id=?`, id).Scan(&clash); err != nil {
					return err
				}
				if clash > 0 {
					return invalid("some users with this label are already in a group; a user can be in only one group")
				}
			}
			sets, args = append(sets, "kind=?"), append(args, *in.Kind)
		}
		if in.Color != nil {
			sets, args = append(sets, "color=?"), append(args, *in.Color)
		}
		if in.Description != nil {
			sets, args = append(sets, "description=?"), append(args, *in.Description)
		}
		if len(sets) == 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE labels SET `+strings.Join(sets, ",")+` WHERE id=?`, append(args, id)...)
		return err
	})
}

// DeleteLabel removes a label and its assignments. It returns how many
// accounts carried it. Accounts and history are not touched.
func (s *Store) DeleteLabel(ctx context.Context, id int64) (*Label, int64, error) {
	var l Label
	var members int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT id, name, kind FROM labels WHERE id=?`, id).Scan(&l.ID, &l.Name, &l.Kind)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_user_labels WHERE label_id=?`, id).Scan(&members); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_user_labels WHERE label_id=?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM labels WHERE id=?`, id)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return &l, members, nil
}

// SetUserLabels replaces the labels and group of one account. At most one
// group may be among labelIDs. It returns the labels before and after.
func (s *Store) SetUserLabels(ctx context.Context, userID int64, labelIDs []int64) (before, after []LabelRef, err error) {
	labelIDs = dedupe(labelIDs)
	if len(labelIDs) > MaxLabelsPerUser {
		return nil, nil, invalid(fmt.Sprintf("a user can have at most %d labels", MaxLabelsPerUser))
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM media_users WHERE id=?`, userID).Scan(&one); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if before, err = userLabels(ctx, tx, userID); err != nil {
			return err
		}
		groups := 0
		for _, lid := range labelIDs {
			var kind string
			if err := tx.QueryRowContext(ctx, `SELECT kind FROM labels WHERE id=?`, lid).Scan(&kind); errors.Is(err, sql.ErrNoRows) {
				return invalid(fmt.Sprintf("label %d does not exist", lid))
			} else if err != nil {
				return err
			}
			if kind == KindGroup {
				groups++
			}
		}
		if groups > 1 {
			return invalid("a user can be in only one group")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_user_labels WHERE media_user_id=?`, userID); err != nil {
			return err
		}
		for _, lid := range labelIDs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO media_user_labels(media_user_id, label_id) VALUES(?,?)`, userID, lid); err != nil {
				return err
			}
		}
		after, err = userLabels(ctx, tx, userID)
		return err
	})
	return before, after, err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func userLabels(ctx context.Context, q querier, userID int64) ([]LabelRef, error) {
	m, err := labelsOf(ctx, q, []int64{userID})
	if err != nil {
		return nil, err
	}
	if m[userID] == nil {
		return []LabelRef{}, nil
	}
	return m[userID], nil
}

// UserLabels returns the labels of each account in userIDs (at most a page).
func (s *Store) UserLabels(ctx context.Context, userIDs []int64) (map[int64][]LabelRef, error) {
	return labelsOf(ctx, s.db.R, userIDs)
}

func labelsOf(ctx context.Context, q querier, userIDs []int64) (map[int64][]LabelRef, error) {
	out := map[int64][]LabelRef{}
	if len(userIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(userIDs))
	for i, id := range userIDs {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT m.media_user_id, l.id, l.name, l.kind, l.color FROM media_user_labels m JOIN labels l ON l.id=m.label_id
		WHERE m.media_user_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(userIDs)), ",")+`)
		ORDER BY l.kind, l.name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid int64
		var l LabelRef
		if err := rows.Scan(&uid, &l.ID, &l.Name, &l.Kind, &l.Color); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], l)
	}
	return out, rows.Err()
}
