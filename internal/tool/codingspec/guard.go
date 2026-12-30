package codingspec

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/ignorefile"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

// pathGuard enforces agent-ignore files (.cursorignore, .agentignore, ...)
// for the coding tools, per ADR-0043 and KTD9: a path the workspace's
// codeintel.Policy classifies as Blocked cannot be read, listed, searched or
// written through them. Direct access is refused with a uniform "excluded by"
// error; listings and walks skip blocked entries silently. IndexOnly paths
// (.gitignore and friends) are not affected here. bash is not confined.
//
// A nil *pathGuard allows everything.
type pathGuard struct {
	policy *codeintel.Policy
}

// guards holds one pathGuard per canonical workspace root, so every toolset
// assembled for a root (the session's, each delegated child's, bydlak mcp's)
// shares one Policy and its parsed-rule cache.
var guards sync.Map

// guardFor returns the shared guard for the workspace rooted at root.
func guardFor(root string) *pathGuard {
	abs, err := tool.Resolve(root, ".")
	if err != nil {
		abs = root
	}
	key := canonPath(abs)
	if g, ok := guards.Load(key); ok {
		return g.(*pathGuard)
	}
	g, _ := guards.LoadOrStore(key, &pathGuard{policy: codeintel.NewPolicy(key)})
	return g.(*pathGuard)
}

// check refuses abs when an agent-ignore file blocks it. display is the path
// as the caller spelled it, used in the error.
func (g *pathGuard) check(display, abs string) error {
	if g == nil {
		return nil
	}
	d := g.blockDecision(abs)
	if d.Class != codeintel.Blocked {
		return nil
	}
	return excludedError(display, d)
}

// blockDecision is the Policy's Blocked verdict on abs, resolved through
// symlinks: what Classify(canonPath(abs)) decides about Blocked, without
// canonicalising twice or walking the index-only files.
func (g *pathGuard) blockDecision(abs string) codeintel.Decision {
	c := canonPath(abs)
	info, err := os.Stat(c)
	return g.policy.ClassifyBlocked(c, err == nil && info.IsDir())
}

// canonPath is the spelling the guard classifies: tool.ResourceKey's
// symlink-resolved path, with its letter case as stored on disk (trueCase).
func canonPath(abs string) string {
	return trueCase(tool.ResourceKey(abs))
}

func excludedError(display string, d codeintel.Decision) error {
	return fmt.Errorf("%s is excluded by %s (rule %q): agent-ignore files keep it out of bydlak's tools", display, d.Source(), d.Rule)
}

// blocked reports whether abs (resolved through symlinks) is blocked.
func (g *pathGuard) blocked(abs string) bool {
	return g != nil && g.blockDecision(abs).Class == codeintel.Blocked
}

// checkURL refuses a file:// URL whose file is blocked. Other schemes pass.
func (g *pathGuard) checkURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return nil
	}
	p := u.Path
	if p == "" {
		p = u.Opaque
	}
	if p == "" {
		return nil
	}
	return g.check(raw, filepath.FromSlash(p))
}

// blockFrame is one directory's agent-ignore rules, one slice per
// codeintel.BlockFiles name.
type blockFrame struct {
	dir   string
	rules [][]ignorefile.Rule
}

// blockMatcher is the walk-time mirror of the Policy's Blocked decision: a
// stack of agent-ignore scopes, outermost first. Each file name is judged on
// its own (a negation in one file cannot re-include what another excludes),
// last match wins, and callers prune blocked directories, so a path under a
// blocked directory is never reached. With no frames it does no work, which
// keeps walks in repos without agent-ignore files at zero extra cost.
type blockMatcher struct {
	frames []blockFrame
}

// matcherAbove returns a matcher seeded with the agent-ignore files of every
// directory from the policy's top down to dir's parent. dir is canonical.
func (g *pathGuard) matcherAbove(dir string) *blockMatcher {
	m := &blockMatcher{}
	if g == nil {
		return m
	}
	top := g.policy.TopDir(dir)
	var chain []string
	if dir != top {
		for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
			chain = append(chain, d)
			if d == top || filepath.Dir(d) == d {
				break
			}
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		m.pushDir(chain[i], nil)
	}
	return m
}

// pushDir loads dir's agent-ignore files and pushes them as a frame,
// reporting whether one was pushed. names, when non-nil, is dir's listing:
// only files it contains are read, so a directory without agent-ignore files
// costs no syscalls.
func (m *blockMatcher) pushDir(dir string, names []string) bool {
	var f *blockFrame
	for n, name := range codeintel.BlockFiles {
		if names != nil && !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) }) {
			continue
		}
		rules := ignorefile.Load(dir, []string{name})
		if len(rules) == 0 {
			continue
		}
		if f == nil {
			f = &blockFrame{dir: dir, rules: make([][]ignorefile.Rule, len(codeintel.BlockFiles))}
		}
		f.rules[n] = rules
	}
	if f == nil {
		return false
	}
	m.frames = append(m.frames, *f)
	return true
}

func (m *blockMatcher) pop() { m.frames = m.frames[:len(m.frames)-1] }

// active reports whether any agent-ignore file is in scope.
func (m *blockMatcher) active() bool { return len(m.frames) > 0 }

// blocked reports whether the canonical path abs is excluded by an
// agent-ignore file in scope. Excluded ancestors are the caller's to prune.
func (m *blockMatcher) blocked(abs string, isDir bool) bool {
	for n := range codeintel.BlockFiles {
		var last ignorefile.Rule
		matched := false
		for _, f := range m.frames {
			if r, ok := ignorefile.LastMatch(f.dir, f.rules[n], abs, isDir); ok {
				last, matched = r, true
			}
		}
		if matched && !last.Negate {
			return true
		}
	}
	return false
}

// resultFilter returns a predicate keeping a searched file's absolute path
// unless it is blocked. It is for results produced outside the walker (rg),
// which cannot load nested custom ignore files. Paths whose directory chain
// holds no agent-ignore file are kept after a memoized per-directory check,
// so the Policy is consulted only where an agent-ignore file could apply.
func (g *pathGuard) resultFilter() func(path string) bool {
	if g == nil {
		return func(string) bool { return true }
	}
	memo := map[string]bool{}    // canonical dir -> some agent-ignore file applies
	canon := map[string]string{} // filepath.Dir of a result -> its canonPath
	var chainHas func(dir, top string) bool
	chainHas = func(dir, top string) bool {
		if v, ok := memo[dir]; ok {
			return v
		}
		v := false
		for _, name := range codeintel.BlockFiles {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				v = true
				break
			}
		}
		if parent := filepath.Dir(dir); !v && dir != top && parent != dir {
			v = chainHas(parent, top)
		}
		memo[dir] = v
		return v
	}
	return func(path string) bool {
		abs, err := filepath.Abs(path)
		if err != nil {
			return true
		}
		raw := filepath.Dir(abs)
		dir, ok := canon[raw]
		if !ok {
			dir = canonPath(raw)
			canon[raw] = dir
		}
		if !chainHas(dir, g.policy.TopDir(dir)) {
			return true
		}
		// dir is canonical already, so this is ClassifyEntry's verdict.
		return g.policy.ClassifyBlocked(filepath.Join(dir, filepath.Base(abs)), false).Class != codeintel.Blocked
	}
}

// visibleEntries drops dir's entries that are blocked, and symlinks whose
// target is blocked. Without an agent-ignore file in scope only symlinks are
// checked.
func (g *pathGuard) visibleEntries(dir string, ents []os.DirEntry) []os.DirEntry {
	if g == nil {
		return ents
	}
	cdir := canonPath(dir)
	bm := g.matcherAbove(cdir)
	if hasBlockFile(ents) {
		bm.pushDir(cdir, entryNames(ents))
	}
	kept := ents[:0:0]
	for _, e := range ents {
		if bm.active() && bm.blocked(filepath.Join(cdir, e.Name()), e.IsDir()) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 && g.blocked(filepath.Join(dir, e.Name())) {
			continue
		}
		kept = append(kept, e)
	}
	return kept
}
