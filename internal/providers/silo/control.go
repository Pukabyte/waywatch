package silo

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

const (
	maxSequence     = 1<<53 - 1
	maxMessageRunes = 2048
	maxTitleRunes   = 256
	controlNeed     = "Stop and message require the admin:sessions:control scope (or an unscoped admin key)"
)

// StopPlayback asks the client playing sessionID to stop
// (POST /api/v2/admin/sessions/{id}/stop). Silo also has a terminate command
// that revokes playback authority durably; stop is the gentler request and
// matches the interface's meaning.
func (p *Provider) StopPlayback(ctx context.Context, sessionID string) error {
	return p.command(ctx, sessionID, "stop", commandBody{})
}

// SendMessage shows text on the player (POST .../message). Silo's message
// command has no display duration, so timeout is not used.
func (p *Provider) SendMessage(ctx context.Context, sessionID, header, text string, _ time.Duration) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: "POST " + apiPrefix + "/admin/sessions/{id}/message", Err: errors.New("message text is empty")}
	}
	return p.command(ctx, sessionID, "message", commandBody{
		Message: truncateRunes(text, maxMessageRunes),
		Title:   truncateRunes(strings.TrimSpace(header), maxTitleRunes),
	})
}

func (p *Provider) command(ctx context.Context, sessionID, action string, body commandBody) error {
	if strings.TrimSpace(sessionID) == "" {
		return &providers.Error{Kind: providers.ErrProtocol, Op: "POST " + apiPrefix + "/admin/sessions/{id}/" + action, Err: errors.New("session id is empty")}
	}
	id, err := newUUID()
	if err != nil {
		return err
	}
	seq, err := p.nextSequence(sessionID)
	if err != nil {
		return err
	}
	body.CommandID = id
	body.Sequence = seq
	path := apiPrefix + "/admin/sessions/" + url.PathEscape(sessionID) + "/" + action
	if err := p.c.Do(ctx, http.MethodPost, path, nil, body, nil); err != nil {
		return forbidden(err, controlNeed)
	}
	return nil
}

// nextSequence allocates the per-session command sequence Silo requires to
// rise. It follows the wall clock in milliseconds, so a restarted Waywatch
// (which has lost its counters) still allocates above what it sent before,
// and never repeats within this process.
func (p *Provider) nextSequence(sessionID string) (int64, error) {
	p.seqM.Lock()
	defer p.seqM.Unlock()
	seq := max(p.seq[sessionID]+1, p.now().UnixMilli())
	if seq > maxSequence {
		return 0, &providers.Error{Kind: providers.ErrProtocol, Op: "silo command", Err: errors.New("command sequence exhausted")}
	}
	p.seq[sessionID] = seq
	// Drop counters for long-gone sessions so the map stays small.
	if len(p.seq) > 1024 {
		for k := range p.seq {
			if k != sessionID {
				delete(p.seq, k)
			}
		}
	}
	return seq, nil
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("silo: command id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
