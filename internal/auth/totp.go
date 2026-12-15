package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/database"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// ErrInvalidCode is returned for a wrong one-time or recovery code.
var ErrInvalidCode = errors.New("invalid code")

// BeginTOTP stores a new pending secret for the account and returns it with
// its otpauth URL. Two-factor stays off until ConfirmTOTP succeeds.
func (s *Service) BeginTOTP(ctx context.Context, p *Principal) (secret, otpURL string, err error) {
	secret = security.NewTOTPSecret()
	enc, err := s.box.Seal([]byte(secret))
	if err != nil {
		return "", "", err
	}
	res, err := s.db.W.ExecContext(ctx, `UPDATE accounts SET totp_secret_enc=?, totp_last_step=0, updated_at=? WHERE id=? AND totp_enabled=0`,
		enc, database.NowMS(), p.AccountID)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", "", errors.New("two-factor authentication is already enabled; disable it first")
	}
	return secret, security.TOTPURL("Waywatch", p.Username, secret), nil
}

func (s *Service) totpSecret(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, accountID int64) (string, int64, bool, error) {
	var enc []byte
	var last int64
	var enabled bool
	if err := q.QueryRowContext(ctx, `SELECT totp_secret_enc, totp_last_step, totp_enabled FROM accounts WHERE id=?`, accountID).
		Scan(&enc, &last, &enabled); err != nil {
		return "", 0, false, err
	}
	if len(enc) == 0 {
		return "", 0, false, errors.New("two-factor setup has not been started")
	}
	pt, err := s.box.Open(enc)
	if err != nil {
		return "", 0, false, err
	}
	return string(pt), last, enabled, nil
}

// checkCode verifies a TOTP code inside tx, recording the step to block replay.
func (s *Service) checkCode(ctx context.Context, tx *sql.Tx, accountID int64, code string) error {
	secret, last, _, err := s.totpSecret(ctx, tx, accountID)
	if err != nil {
		return err
	}
	step, ok := security.VerifyTOTP(secret, code, time.Now(), last)
	if !ok {
		return ErrInvalidCode
	}
	_, err = tx.ExecContext(ctx, `UPDATE accounts SET totp_last_step=? WHERE id=?`, step, accountID)
	return err
}

// ConfirmTOTP enables two-factor after verifying a code from the app, and
// returns ten single-use recovery codes (shown once, stored hashed).
func (s *Service) ConfirmTOTP(ctx context.Context, p *Principal, code string) ([]string, error) {
	codes := make([]string, 10)
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.checkCode(ctx, tx, p.AccountID, code); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET totp_enabled=1, updated_at=? WHERE id=?`, database.NowMS(), p.AccountID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE account_id=?`, p.AccountID); err != nil {
			return err
		}
		for i := range codes {
			codes[i] = security.NewRecoveryCode()
			if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes(account_id,code_hash) VALUES(?,?)`,
				p.AccountID, security.HashToken(codes[i])); err != nil {
				return err
			}
		}
		// Sign out other sessions: they were authenticated without the second factor.
		_, err := tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE account_id=? AND id<>?`, p.AccountID, p.SessionID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// DisableTOTP turns two-factor off after checking the password and a code.
func (s *Service) DisableTOTP(ctx context.Context, p *Principal, password, code string) error {
	var hash string
	if err := s.db.R.QueryRowContext(ctx, `SELECT password_hash FROM accounts WHERE id=?`, p.AccountID).Scan(&hash); err != nil {
		return err
	}
	if ok, err := security.VerifyPassword(ctx, password, hash); err != nil || !ok {
		return ErrInvalidCredentials
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.checkCode(ctx, tx, p.AccountID, code); err != nil {
			if !errors.Is(err, ErrInvalidCode) || !s.useRecovery(ctx, tx, p.AccountID, code) {
				return ErrInvalidCode
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET totp_enabled=0, totp_secret_enc=NULL, totp_last_step=0, updated_at=? WHERE id=?`,
			database.NowMS(), p.AccountID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE account_id=?`, p.AccountID)
		return err
	})
}

func (s *Service) useRecovery(ctx context.Context, tx *sql.Tx, accountID int64, code string) bool {
	res, err := tx.ExecContext(ctx, `UPDATE recovery_codes SET used_at=? WHERE account_id=? AND code_hash=? AND used_at IS NULL`,
		database.NowMS(), accountID, security.HashToken(strings.ToLower(strings.TrimSpace(code))))
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// CompleteMFA marks an MFA-pending session as fully authenticated when the
// code (TOTP or an unused recovery code) is valid. Failed attempts count
// toward the account lockout.
func (s *Service) CompleteMFA(ctx context.Context, sessionToken, code string) (*Principal, error) {
	id := security.HashToken(sessionToken)
	var accountID int64
	var passed bool
	if err := s.db.R.QueryRowContext(ctx, `SELECT account_id, mfa_passed FROM auth_sessions WHERE id=? AND expires_at>?`, id, database.NowMS()).
		Scan(&accountID, &passed); err != nil {
		return nil, ErrNoSession
	}
	if !passed {
		var lockedUntil sql.NullInt64
		_ = s.db.R.QueryRowContext(ctx, `SELECT locked_until FROM accounts WHERE id=?`, accountID).Scan(&lockedUntil)
		if lockedUntil.Valid && lockedUntil.Int64 > database.NowMS() {
			return nil, ErrLocked
		}
		err := s.db.Tx(ctx, func(tx *sql.Tx) error {
			if err := s.checkCode(ctx, tx, accountID, code); err != nil {
				if !errors.Is(err, ErrInvalidCode) || !s.useRecovery(ctx, tx, accountID, code) {
					return ErrInvalidCode
				}
			}
			_, err := tx.ExecContext(ctx, `UPDATE auth_sessions SET mfa_passed=1 WHERE id=?`, id)
			return err
		})
		if errors.Is(err, ErrInvalidCode) {
			s.recordFailure(ctx, accountID)
			return nil, ErrInvalidCode
		}
		if err != nil {
			return nil, err
		}
	}
	return s.SessionPrincipal(ctx, sessionToken)
}

// recordFailure counts a failed password or second-factor attempt and locks
// the account once LockAfter failures accumulate. The count is incremented
// and checked in one statement, so concurrent attempts cannot all read the
// same count and slip past the threshold.
func (s *Service) recordFailure(ctx context.Context, accountID int64) {
	now := database.NowMS()
	_, _ = s.db.W.ExecContext(ctx, `UPDATE accounts SET
		locked_until = CASE WHEN failed_logins+1 >= ? THEN ? ELSE locked_until END,
		failed_logins = CASE WHEN failed_logins+1 >= ? THEN 0 ELSE failed_logins+1 END
		WHERE id=?`, s.LockAfter, now+s.LockFor.Milliseconds(), s.LockAfter, accountID)
}
