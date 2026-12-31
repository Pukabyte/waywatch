package backup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"filippo.io/age"
)

const encryptedSuffix = ".age"

// MinPassphrase is the least length of a backup passphrase. Nobody types it,
// so it can be long; scryptLogN stays low because of that, which keeps the
// memory for one backup at 64 MiB.
const (
	MinPassphrase = 16
	scryptLogN    = 16
)

// Encrypted reports whether a file name is that of an encrypted backup.
func Encrypted(name string) bool { return strings.HasSuffix(name, encryptedSuffix) }

// encryptFile writes src to dst in the age format (age-encryption.org), then
// reads dst back, so a backup that cannot be opened is never reported as good.
func encryptFile(src, dst, passphrase string) error {
	to, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	to.SetWorkFactor(scryptLogN)
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	w, err := age.Encrypt(out, to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, in); err != nil {
		return err
	}
	if err := errors.Join(w.Close(), out.Sync(), out.Close()); err != nil {
		return err
	}
	return decryptFile(dst, io.Discard, passphrase)
}

func decryptFile(src string, dst io.Writer, passphrase string) error {
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	r, err := age.Decrypt(in, id)
	if err != nil {
		return fmt.Errorf("decrypt backup (is the passphrase right?): %w", err)
	}
	if _, err := io.Copy(dst, r); err != nil {
		return fmt.Errorf("decrypt backup: %w", err)
	}
	return nil
}
