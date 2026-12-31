package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/database"
)

// Role is a named set of permissions. Built-in roles cannot be changed.
type Role struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Builtin     bool         `json:"builtin"`
	Permissions []Permission `json:"permissions"`
	Accounts    int          `json:"accounts"` // accounts that have the role
}

// RoleInput is what a custom role is created or replaced with.
type RoleInput struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Permissions []Permission `json:"permissions"`
}

// AccountChange changes an account; nil fields stay as they are.
type AccountChange struct {
	RoleID *int64
	// Scope replaces the server scope when SetScope is true; nil means all servers.
	SetScope bool
	Scope    []int64
	Disabled *bool
}

// Errors of role and account administration.
var (
	ErrRoleNotFound    = errors.New("role not found")
	ErrAccountNotFound = errors.New("account not found")
	ErrBuiltinRole     = errors.New("built-in roles cannot be changed or deleted")
	ErrRoleName        = errors.New("a role with this name already exists")
	ErrOwnAccount      = errors.New("you cannot change the role, servers or status of your own account")
	// ErrNotGrantable stops an account manager from giving out, or taking
	// from someone, more than they are allowed to do themselves.
	ErrNotGrantable = errors.New("this needs permissions you do not have yourself")
)

// InputError says what is wrong with the given values.
type InputError string

func (e InputError) Error() string { return string(e) }

// RoleInUseError is returned when a role with accounts is deleted.
type RoleInUseError struct{ Accounts int }

func (e *RoleInUseError) Error() string {
	return fmt.Sprintf("this role is still used by %d account(s)", e.Accounts)
}

func (p *Principal) canGrant(perms []Permission) bool {
	return !slices.ContainsFunc(perms, func(x Permission) bool { return !p.Can(x) })
}

func (in *RoleInput) normalize() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if n := utf8.RuneCountInString(in.Name); n < 2 || n > 40 {
		return InputError("the name must be 2 to 40 characters")
	}
	if utf8.RuneCountInString(in.Description) > 200 {
		return InputError("the description can be at most 200 characters")
	}
	if len(in.Permissions) == 0 {
		return InputError("choose at least one permission")
	}
	for _, x := range in.Permissions {
		if x == PermAll || !ValidPermission(x) {
			return InputError(fmt.Sprintf("unknown permission %q", x))
		}
	}
	slices.Sort(in.Permissions)
	in.Permissions = slices.Compact(in.Permissions)
	return nil
}

// Roles lists all roles.
func (s *Service) Roles(ctx context.Context) ([]Role, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT id,name,description,builtin,permissions,
		(SELECT COUNT(*) FROM accounts WHERE role_id=roles.id) FROM roles ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Role{}
	for rows.Next() {
		var x Role
		var perms string
		if err := rows.Scan(&x.ID, &x.Name, &x.Description, &x.Builtin, &perms, &x.Accounts); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(perms), &x.Permissions); err != nil {
			return nil, fmt.Errorf("permissions of role %d corrupt: %w", x.ID, err)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func rolePermissions(ctx context.Context, tx *sql.Tx, id int64) (perms []Permission, builtin bool, err error) {
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT permissions,builtin FROM roles WHERE id=?`, id).Scan(&raw, &builtin)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrRoleNotFound
	}
	if err != nil {
		return nil, false, err
	}
	return perms, builtin, json.Unmarshal([]byte(raw), &perms)
}

// roleNameFree compares without case, so nobody can add an "Admin" next to "admin".
func roleNameFree(ctx context.Context, tx *sql.Tx, name string, except int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM roles WHERE name=? COLLATE NOCASE AND id<>?`, name, except).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrRoleName
	}
	return nil
}

// CreateRole adds a custom role.
func (s *Service) CreateRole(ctx context.Context, p *Principal, in RoleInput) (id int64, err error) {
	if err := in.normalize(); err != nil {
		return 0, err
	}
	if !p.canGrant(in.Permissions) {
		return 0, ErrNotGrantable
	}
	perms, _ := json.Marshal(in.Permissions)
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := roleNameFree(ctx, tx, in.Name, 0); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO roles(name,description,permissions) VALUES(?,?,?)`, in.Name, in.Description, string(perms))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// customRole returns ErrBuiltinRole or ErrNotGrantable unless p may change the role.
func customRole(ctx context.Context, tx *sql.Tx, p *Principal, id int64) error {
	old, builtin, err := rolePermissions(ctx, tx, id)
	switch {
	case err != nil:
		return err
	case builtin:
		return ErrBuiltinRole
	case !p.canGrant(old):
		return ErrNotGrantable
	}
	return nil
}

// UpdateRole replaces a custom role. It applies to its accounts at once.
func (s *Service) UpdateRole(ctx context.Context, p *Principal, id int64, in RoleInput) error {
	if err := in.normalize(); err != nil {
		return err
	}
	if !p.canGrant(in.Permissions) {
		return ErrNotGrantable
	}
	perms, _ := json.Marshal(in.Permissions)
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := customRole(ctx, tx, p, id); err != nil {
			return err
		}
		if err := roleNameFree(ctx, tx, in.Name, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE roles SET name=?,description=?,permissions=? WHERE id=?`, in.Name, in.Description, string(perms), id)
		return err
	})
}

// DeleteRole removes a custom role that no account has.
func (s *Service) DeleteRole(ctx context.Context, p *Principal, id int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := customRole(ctx, tx, p, id); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE role_id=?`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return &RoleInUseError{n}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM roles WHERE id=?`, id)
		return err
	})
}

// CheckGrant reports whether p may give the role to an account.
func (s *Service) CheckGrant(ctx context.Context, p *Principal, roleID int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error { return grantable(ctx, tx, p, roleID) })
}

func grantable(ctx context.Context, tx *sql.Tx, p *Principal, roleID int64) error {
	perms, _, err := rolePermissions(ctx, tx, roleID)
	if err == nil && !p.canGrant(perms) {
		err = ErrNotGrantable
	}
	return err
}

// UpdateAccount changes another account. Nobody can change their own, so the
// administrator who makes a change always remains one.
func (s *Service) UpdateAccount(ctx context.Context, p *Principal, id int64, c AccountChange) error {
	if id == p.AccountID {
		return ErrOwnAccount
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var role int64
		err := tx.QueryRowContext(ctx, `SELECT role_id FROM accounts WHERE id=?`, id).Scan(&role)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAccountNotFound
		}
		if err != nil {
			return err
		}
		if err := grantable(ctx, tx, p, role); err != nil {
			return err
		}
		now := database.NowMS()
		if c.RoleID != nil {
			if err := grantable(ctx, tx, p, *c.RoleID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET role_id=?,updated_at=? WHERE id=?`, *c.RoleID, now, id); err != nil {
				return err
			}
		}
		if c.SetScope {
			var scope any
			if c.Scope != nil {
				b, _ := json.Marshal(c.Scope)
				scope = string(b)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET server_scope=?,updated_at=? WHERE id=?`, scope, now, id); err != nil {
				return err
			}
		}
		if c.Disabled != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET disabled=?,updated_at=? WHERE id=?`, *c.Disabled, now, id); err != nil {
				return err
			}
			if *c.Disabled { // enabling it again must not bring old sign-ins back
				if _, err := tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE account_id=?`, id); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
