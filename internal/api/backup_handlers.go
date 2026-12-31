package api

import (
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/TaakoOfficial/waywatch/internal/auth"
	"github.com/TaakoOfficial/waywatch/internal/backup"
)

func (s *Server) listBackups(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Backups.List()
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list, "encrypted": s.Backups.Passphrase != "", "offsite": s.Backups.OffsiteStatus(),
		"note": "Backups contain the database only. Keep data/secret.key (or WAYWATCH_SECRET_KEY) separately; it is needed to decrypt stored media server API keys."})
}

func (s *Server) createBackup(w http.ResponseWriter, r *http.Request) error {
	info, err := s.Backups.Create(r.Context(), "manual")
	if err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "backup.created", info.Name, nil)
	writeJSON(w, http.StatusCreated, info)
	return nil
}

func (s *Server) downloadBackup(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	f, err := s.Backups.Open(name)
	if errors.Is(err, os.ErrNotExist) || !backup.ValidName(name) {
		return notFound("Backup not found.")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "backup.downloaded", name, nil)
	kind := "application/vnd.sqlite3"
	if backup.Encrypted(name) {
		kind = "application/octet-stream"
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, f)
	return nil
}

func (s *Server) deleteBackup(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("name")
	if err := s.Backups.Delete(name); errors.Is(err, os.ErrNotExist) {
		return notFound("Backup not found.")
	} else if err != nil {
		return err
	}
	auth.Audit(r.Context(), s.DB, principal(r), s.clientIP(r), "backup.deleted", name, nil)
	return ok(w, map[string]bool{"ok": true})
}
