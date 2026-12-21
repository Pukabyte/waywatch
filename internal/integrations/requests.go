package integrations

import (
	"context"
	"errors"
)

// ErrNoRequestFeed is returned by RequestFeed for kinds that cannot list
// requests.
var ErrNoRequestFeed = errors.New("integration does not list requests")

// RequestFeed returns the integration and its request feed. It shares the
// checker (and so the title cache) with the periodic checks.
func (m *Manager) RequestFeed(ctx context.Context, id int64) (*Integration, RequestFeed, error) {
	it, err := m.store.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	c := m.checkers[id]
	m.mu.Unlock()
	if c == nil {
		if _, c, err = m.store.checker(ctx, id); err != nil {
			return nil, nil, err
		}
		m.mu.Lock()
		if cur := m.checkers[id]; cur != nil {
			c = cur
		} else {
			m.checkers[id] = c
		}
		m.mu.Unlock()
	}
	f, ok := c.(RequestFeed)
	if !ok {
		return it, nil, ErrNoRequestFeed
	}
	return it, f, nil
}
