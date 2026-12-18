package rules

import (
	"context"
	"time"
)

// Persistent rule state (package alertstate): cooldowns (last firing per
// rule and subject) and open episodes (hold start, fired, cooldown logged).
// The tracker records changes in e.batch during an evaluation; they are
// written in one transaction afterwards. See docs/rules.md#restarts.
const (
	kindCooldown = "cooldown"
	kindEpisode  = "episode"
)

var stateMaxAge = map[string]time.Duration{
	kindCooldown: maxCooldown * time.Second,
	kindEpisode:  24 * time.Hour, // open episodes are checkpointed every 10 minutes
}

func (e *Engine) flushState(ctx context.Context) {
	if e.state == nil || e.batch.Len() == 0 {
		return
	}
	if err := e.state.Flush(dbctx(ctx), &e.batch); err != nil {
		e.log.Warn("rules: store alert state", "err", err)
	}
}

// restoreState loads the stored cooldowns and episodes of the current rule
// versions. Rows of deleted rules and old rule versions are removed.
func (e *Engine) restoreState(ctx context.Context) error {
	if e.state == nil {
		return nil
	}
	now := e.now()
	if _, err := e.state.Prune(ctx, "rules", stateMaxAge, now); err != nil {
		return err
	}
	rows, err := e.state.Load(ctx)
	if err != nil {
		return err
	}
	for _, k := range e.eps.restore(*e.rules.Load(), rows, now) {
		e.batch.Delete(k)
	}
	e.flushState(ctx)
	return nil
}

// checkpointState stores the last match of open episodes (at shutdown).
func (e *Engine) checkpointState(ctx context.Context) {
	e.eps.checkpoint(*e.rules.Load(), e.now())
	e.flushState(ctx)
}

func (e *Engine) pruneState(ctx context.Context) {
	if e.state == nil {
		return
	}
	if _, err := e.state.Prune(ctx, "rules", stateMaxAge, e.now()); err != nil && ctx.Err() == nil {
		e.log.Warn("rules: prune alert state", "err", err)
	}
}
