package codingspec

import (
	"context"
	"encoding/json"
	"time"

	"github.com/bydlak-ai/bydlak/internal/tool"
)

// ChangeNotifier hears about workspace changes the coding tools make, so the
// code index reflects them before the next search (R7, KTD15).
// *codeintel.Supervisor implements it.
type ChangeNotifier interface {
	Changed(ctx context.Context, paths []string, rescan bool) error
}

// notifyTimeout bounds one notification in the background; notifyWait is
// how long the tool waits for it before returning. The engine re-indexes
// named paths in milliseconds, so waiting briefly lets the change land before
// the agent's next search (F3) without slowing the tool noticeably; a slow or
// busy engine finishes in the background instead.
const (
	notifyTimeout = 2 * time.Second
	notifyWait    = 250 * time.Millisecond
)

// notify sends one notification and drops its error: the index re-checks on
// its own (KTD15), so a lost signal only costs freshness.
func notify(n ChangeNotifier, paths []string, rescan bool) {
	if n == nil || (len(paths) == 0 && !rescan) {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
		defer cancel()
		_ = n.Changed(ctx, paths, rescan)
	}()
	t := time.NewTimer(notifyWait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

// withChangeNotice wraps a mutating spec so that, after a successful call,
// n hears the paths it changed (or a rescan hint). changed reads the call's
// raw arguments before the call runs, since a call can consume state that
// names its paths (an undo token). A nil n leaves the spec unchanged.
func withChangeNotice(s tool.Spec, n ChangeNotifier, changed func(raw json.RawMessage) (paths []string, rescan bool)) tool.Spec {
	if n == nil {
		return s
	}
	invoke := s.Invoke
	s.Invoke = func(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
		paths, rescan := changed(raw)
		res, err := invoke(ctx, raw)
		if err == nil {
			notify(n, paths, rescan)
		}
		return res, err
	}
	return s
}

// pathArg reads a call's "path" argument resolved against root.
func pathArg(root string) func(json.RawMessage) ([]string, bool) {
	return func(raw json.RawMessage) ([]string, bool) {
		var a struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(raw, &a) != nil || a.Path == "" {
			return nil, false
		}
		abs, err := tool.Resolve(root, a.Path)
		if err != nil {
			return nil, false
		}
		return []string{abs}, false
	}
}

// undoPaths reads the files an undo apply will restore; a preview changes
// nothing.
func undoPaths(cp *checkpointer) func(json.RawMessage) ([]string, bool) {
	return func(raw json.RawMessage) ([]string, bool) {
		var a UndoArgs
		if json.Unmarshal(raw, &a) != nil || a.Apply == "" {
			return nil, false
		}
		return cp.planPaths(a.Apply), false
	}
}

// rescanHint is bash's notice: a shell command can change anything.
func rescanHint(json.RawMessage) ([]string, bool) { return nil, true }

// AgentIgnoreCheck returns the agent-ignore guard shared by root's coding
// tools as a check: nil for an allowed path, the uniform "excluded by" error
// for a blocked one. display is the path as the caller spelled it. The code
// search tools re-filter their hits through it (ADR-0043).
func AgentIgnoreCheck(root string) func(display, abs string) error {
	return guardFor(root).check
}
