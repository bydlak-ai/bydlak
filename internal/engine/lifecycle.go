package engine

import (
	"context"
	"strings"
	"sync"

	"github.com/michalbe/bydlak/internal/core"
)

// OwnsRun identifies rows written by this engine incarnation, not just a
// session actor (a reconnect may create another actor for the same session).
func (e *Engine) OwnsRun(run string) bool { return e != nil && strings.HasPrefix(run, e.instance+"/") }

type lifecycleKey struct{}
type turnLifecycle struct {
	engine       *Engine
	conv         *Conversation
	run          string
	mu           sync.Mutex
	inputs, jobs int
	state        core.TurnState
}

func lifecycleFrom(ctx context.Context, c *Conversation) *turnLifecycle {
	l, _ := ctx.Value(lifecycleKey{}).(*turnLifecycle)
	if l != nil && l.conv == c {
		return l
	}
	return nil
}
func (l *turnLifecycle) terminal() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state == core.TurnCompleteState || l.state == core.TurnError
}
func (l *turnLifecycle) record(ctx context.Context, state core.TurnState, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.write(ctx, state, reason)
}
func (l *turnLifecycle) write(ctx context.Context, state core.TurnState, reason string) {
	if l.state == state {
		return
	}
	l.state = state
	l.engine.persistBestEffort(ctx, l.conv, core.NewTurnStateEvent(l.conv.id, core.TurnStatePayload{Run: l.run, State: state, Reason: reason}, l.engine.clock.Now()))
}
func waitState(ctx context.Context, c *Conversation, state core.TurnState) func() {
	l := lifecycleFrom(ctx, c)
	if l == nil {
		return func() {}
	}
	change := func(delta int) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if state == core.TurnWaitingInput {
			l.inputs += delta
		} else {
			l.jobs += delta
		}
		if ctx.Err() != nil {
			return
		}
		next := core.TurnRunning
		if l.inputs > 0 {
			next = core.TurnWaitingInput
		} else if l.jobs > 0 {
			next = core.TurnWaitingJob
		}
		l.write(ctx, next, "")
	}
	change(1)
	return func() { change(-1) }
}
func (e *Engine) dispatchCall(ctx context.Context, c *Conversation, call core.ToolCall) core.ToolResult {
	if call.Name == "await" {
		defer waitState(ctx, c, core.TurnWaitingJob)()
	}
	return e.tools.Dispatch(e.withToolDetails(ctx, c, call.ID), call)
}
