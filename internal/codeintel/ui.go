package codeintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/michalbe/bydlak/internal/core"
	"github.com/michalbe/bydlak/internal/settings"
	"github.com/michalbe/bydlak/internal/tool"
)

// uiStatusTimeout bounds the engine's detailed status for one UI poll, so a
// busy engine never holds the status chip.
const uiStatusTimeout = 2 * time.Second

// UIStatus is the web UI's view of a workspace's index (KTD20): the
// supervisor's state plus, while the engine answers, its detailed status.
type UIStatus struct {
	State
	// Folder is the folder the per-folder switch is keyed by, and FolderKey
	// its key in settings.CodeIntel.Folders.
	Folder    string `json:"folder,omitempty"`
	FolderKey string `json:"folder_key,omitempty"`
	// FolderGit says the folder is a git work tree, where indexing defaults
	// to on; elsewhere it follows settings.CodeIntel.AllFolders.
	FolderGit bool `json:"folder_git,omitempty"`
	// Engine is the engine's bydlak/status answer: coverage, languages, last
	// refresh and skipped-secret counts. Absent while the engine is down.
	Engine *EngineStatus `json:"engine,omitempty"`
}

// UIStatus snapshots the index for the web UI opened at dir.
func (s *Supervisor) UIStatus(ctx context.Context, dir string) UIStatus {
	out := UIStatus{State: s.State()}
	if folder, err := WorkspaceFolder(dir); err == nil && folder != "" {
		out.Folder, out.FolderKey = folder, settings.FolderKey(folder)
		_, out.FolderGit = gitToplevel(folder)
	}
	if out.Usable() {
		cctx, cancel := context.WithTimeout(ctx, uiStatusTimeout)
		defer cancel()
		if es, err := s.Status(cctx); err == nil {
			out.Engine = &es
		}
	}
	return out
}

// RestartNow is Restart for the UI's button: it clears the crash counter,
// starts a fresh engine and reports the state the button leaves. The state
// shows as starting at once instead of on the next poll, so the UI starts
// polling the new engine's progress.
func (s *Supervisor) RestartNow() State {
	s.Restart()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.off && !s.closed {
		s.state.Phase = PhaseStarting
		s.state.Reason = ""
		s.state.Since = time.Now()
	}
	return s.state
}

// ErrIndexOff is returned by Purge for a workspace that has no index.
var ErrIndexOff = errors.New("indexing is off for this workspace")

// Purge deletes the workspace's index cache and restarts the engine, which
// rebuilds it from scratch. The running engine holds the cache's writer lock,
// so the lock is not waited for; anything the old engine writes before it
// stops is content-hash keyed and stays valid.
func (s *Supervisor) Purge() (State, error) {
	if s == nil || s.off {
		return s.State(), ErrIndexOff
	}
	dir := s.opts.CacheDir
	if dir == "" {
		var err error
		if dir, err = CacheDir(s.opts.Root); err != nil {
			return s.State(), err
		}
	}
	if _, err := PurgeCache(dir, true); err != nil {
		return s.State(), fmt.Errorf("purge %s: %w", dir, err)
	}
	return s.RestartNow(), nil
}

// UIHit is one search hit for the web UI: the hit as the agent sees it plus
// the engine's "why this hit" breakdown (KTD13), when it gave one.
type UIHit struct {
	SearchHit
	Why map[string]any `json:"why,omitempty"`
}

// UISearch is GET /api/index/search's body.
type UISearch struct {
	Query string `json:"query"`
	State Phase  `json:"state"`
	// Coverage is the indexed share in percent while indexing.
	Coverage  *float64 `json:"coverage,omitempty"`
	Abstained bool     `json:"abstained,omitempty"`
	// Excluded counts hits agent-ignore files removed.
	Excluded int     `json:"excluded,omitempty"`
	Hits     []UIHit `json:"hits"`
	// Text is search_code's result exactly as the agent gets it.
	Text string `json:"text"`
}

// Search runs search_code for the web UI through the agent's own tool, so the
// ranking, the agent-ignore filtering (check) and the display paths (relative
// to root) are the ones the agent and `bydlak search` get (R26).
func Search(ctx context.Context, b Backend, root string, check PathCheck, args SearchArgs) (UISearch, error) {
	reg := tool.New()
	if err := RegisterTools(reg, b, ToolOptions{Root: root, Check: check}); err != nil {
		return UISearch{}, err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return UISearch{}, err
	}
	res := reg.Dispatch(ctx, core.ToolCall{ID: "ui", Name: "search_code", Args: raw})
	if res.IsError {
		return UISearch{}, errors.New(res.Content)
	}
	out := UISearch{Query: args.Query, State: b.State().Phase, Text: res.Content}
	hits := ParseSearchHits(res.Content)
	var meta struct {
		Search struct {
			State     string           `json:"state"`
			Coverage  *float64         `json:"coverage"`
			Abstained bool             `json:"abstained"`
			Excluded  int              `json:"excluded"`
			Hits      []map[string]any `json:"hits"`
		} `json:"bydlak/search"`
	}
	if len(res.Details) > 0 && json.Unmarshal(res.Details, &meta) == nil {
		if meta.Search.State != "" {
			out.State = Phase(meta.Search.State)
		}
		out.Coverage = meta.Search.Coverage
		out.Abstained = meta.Search.Abstained
		out.Excluded = meta.Search.Excluded
	}
	out.Hits = make([]UIHit, len(hits))
	for i, h := range hits {
		out.Hits[i] = UIHit{SearchHit: h, Why: whyFor(h, i, len(hits), meta.Search.Hits)}
	}
	return out, nil
}

// whyFor finds hit i's breakdown. The breakdown lists the shown hits in the
// same order, so equal lengths pair by index; otherwise by line range and
// reason.
func whyFor(h SearchHit, i, n int, why []map[string]any) map[string]any {
	if len(why) == n {
		return why[i]
	}
	for _, w := range why {
		if num(w["start_line"]) == h.Start && num(w["end_line"]) == h.End && w["reason"] == h.Reason {
			return w
		}
	}
	return nil
}

func num(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case json.Number:
		i, _ := strconv.Atoi(string(n))
		return i
	}
	return -1
}
