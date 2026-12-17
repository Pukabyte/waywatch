package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// ErrNoSuchAccount is returned when a username does not exist.
var ErrNoSuchAccount = errors.New("no account with that username")

// recoveryAlphabet avoids characters that are easy to misread (0/O, 1/l/I).
const recoveryAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// RecoverAccount is the offline recovery path for an account that can no
// longer sign in. It sets a new random password, clears any lockout, re-enables
// the account and signs it out everywhere. With removeTwoFactor it also turns
// two-factor off and deletes the recovery codes. The new password is returned
// once and is not stored anywhere in clear text.
//
// It is only reachable from the command line of the host that holds the data
// directory, never over HTTP.
func (s *Service) RecoverAccount(ctx context.Context, username string, removeTwoFactor bool) (password string, err error) {
	var id int64
	err = s.db.R.QueryRowContext(ctx, `SELECT id FROM accounts WHERE username=? COLLATE NOCASE`, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoSuchAccount
	}
	if err != nil {
		return "", err
	}
	if password, err = randomPassword(24); err != nil {
		return "", err
	}
	hash, err := security.HashPassword(ctx, password)
	if err != nil {
		return "", err
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET password_hash=?, failed_logins=0, locked_until=NULL, disabled=0, updated_at=? WHERE id=?`,
			hash, database.NowMS(), id); err != nil {
			return err
		}
		if removeTwoFactor {
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET totp_enabled=0, totp_secret_enc=NULL, totp_last_step=0 WHERE id=?`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE account_id=?`, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE account_id=?`, id)
		return err
	})
	if err != nil {
		return "", err
	}
	Audit(ctx, s.db, nil, "", "account.recovered", username, map[string]any{"via": "command line", "two_factor_removed": removeTwoFactor})
	return password, nil
}

func randomPassword(n int) (string, error) {
	b := make([]byte, n)
	max := big.NewInt(int64(len(recoveryAlphabet)))
	for i := range b {
		k, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = recoveryAlphabet[k.Int64()]
	}
	return string(b), nil
}
