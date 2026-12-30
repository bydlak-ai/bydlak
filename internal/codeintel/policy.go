package codeintel

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bydlak-ai/bydlak/internal/ignorefile"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

// Class is the ignore policy's verdict on a path.
type Class uint8

const (
	// Allowed paths are indexed and reachable through every tool.
	Allowed Class = iota
	// IndexOnly paths stay out of the index and search results but can still
	// be read directly (R15, R16).
	IndexOnly
	// Blocked paths are excluded from the index and from Bydlak's tools (R14).
	Blocked
)

// String returns the class as spelled in the conformance fixture's
// expected.json: "allowed", "index_only" or "blocked".
func (c Class) String() string {
	switch c {
	case Allowed:
		return "allowed"
	case IndexOnly:
		return "index_only"
	case Blocked:
		return "blocked"
	default:
		return "unknown"
	}
}

// BlockFiles are the agent-ignore files (R13). A path any of them excludes is
// blocked. Each file is evaluated on its own: a negation in one cannot
// re-include a path another excludes.
var BlockFiles = []string{
	".agentignore",
	".bydlakignore",
	".cursorignore",
	".geminiignore",
	".codeiumignore",
	".aiignore",
	".sembleignore",
}

// IndexFiles are the index-only ignore files (R15), evaluated like BlockFiles.
var IndexFiles = []string{
	".gitignore",
	".bydlakindexignore",
	".cursorindexingignore",
}

// DefaultIndexOnly are the secret-file patterns kept out of the index by
// default (R12, R16), in gitignore syntax. They are matched against the path
// relative to the policy's top directory and cannot be re-included by a
// negation in an ignore file.
var DefaultIndexOnly = []string{
	".env",
	".env.*",
	"*.pem",
	"*.key",
	"*.p12",
	"*.pfx",
	"id_rsa",
	"id_dsa",
	"id_ecdsa",
	"id_ed25519",
	"credentials.json",
	".aws/credentials",
	".netrc",
	"*.tfvars",
	"*.tfstate",
	"*.tfstate.backup",
}

var defaultRules = func() []ignorefile.Rule {
	var rules []ignorefile.Rule
	for _, p := range DefaultIndexOnly {
		r := ignorefile.Parse([]byte(p))[0]
		if r.Anchored {
			// ".aws/credentials" must float like the bare names do.
			r.Pattern = "**/" + r.Pattern
		}
		rules = append(rules, r)
	}
	return rules
}()

// Decision is the policy's verdict on one path and the rule behind it.
type Decision struct {
	Class Class
	// File is the absolute path of the ignore file whose rule decided the
	// class. It is empty for Allowed and for built-in defaults.
	File string
	// Rule is the deciding rule as written, e.g. "secrets/" or "*.tfvars".
	Rule string
	// Matched is the path the rule matched: the checked path itself or one
	// of its ancestor directories.
	Matched string
	// Default reports that a built-in secret-file pattern decided the class.
	Default bool
}

// Source names what decided the class: the ignore file's base name, or
// "default secret-file rules". It is empty for Allowed.
func (d Decision) Source() string {
	switch {
	case d.Default:
		return "default secret-file rules"
	case d.File != "":
		return filepath.Base(d.File)
	default:
		return ""
	}
}

// Policy classifies paths as Blocked, IndexOnly or Allowed (KTD8). For each
// ignore file name, the files of that name in a path's directory and every
// ancestor up to the workspace root apply, outermost first, last match wins,
// as in git. A path
// whose ancestor directory is excluded is excluded too, so a single path is
// classified correctly without a walk. For a path outside the workspace the
// ancestors up to its own git root apply, or only its own directory when it
// is in no git repo. Blocked wins over IndexOnly.
//
// Parsed rules are cached per directory and reloaded when any ignore file in
// that directory appears, disappears or changes mtime or size. A Policy is
// safe for concurrent use.
type Policy struct {
	root string
	// top is the outermost directory whose ignore files apply inside the
	// workspace: the enclosing git work tree's root, or root outside git.
	top string

	mu    sync.Mutex
	cache map[string]*dirRules
}

type fileStamp struct {
	exists  bool
	modTime time.Time
	size    int64
}

// allFiles is BlockFiles followed by IndexFiles: the order of dirRules'
// per-name slices.
var allFiles = append(append([]string{}, BlockFiles...), IndexFiles...)

// dirRules holds one directory's parsed ignore files, one entry per allFiles
// name.
type dirRules struct {
	stamps []fileStamp
	rules  [][]ignorefile.Rule
}

type scope struct {
	dir   string
	rules []ignorefile.Rule
}

// excludedBy evaluates one ignore file name's scopes, outermost first with the
// last match winning, and returns the deciding rule when abs is excluded.
func excludedBy(scopes []scope, abs string, isDir bool) (ignorefile.Rule, bool) {
	var last ignorefile.Rule
	matched := false
	for _, s := range scopes {
		if r, ok := ignorefile.LastMatch(s.dir, s.rules, abs, isDir); ok {
			last, matched = r, true
		}
	}
	return last, matched && !last.Negate
}

// NewPolicy returns a policy for the workspace rooted at root.
func NewPolicy(root string) *Policy {
	root = canonical(root)
	top := root
	if t, ok := gitToplevel(root); ok {
		top = t
	}
	return &Policy{root: root, top: top, cache: map[string]*dirRules{}}
}

// Root returns the canonical workspace root.
func (p *Policy) Root() string { return p.root }

// Classify classifies path, which may be relative to the process working
// directory, absolute, or contain symlinks: it is resolved to its canonical
// form first, so every route to a file reaches the same decision. A path
// that does not exist is classified as a file.
func (p *Policy) Classify(path string) Decision {
	abs := canonical(path)
	info, err := os.Stat(abs)
	return p.classify(abs, err == nil && info.IsDir())
}

// ClassifyEntry classifies a walked entry whose type is already known. Only
// its parent directory is canonicalized, so a symlink entry is judged by its
// own name rather than its target's.
func (p *Policy) ClassifyEntry(path string, isDir bool) Decision {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	return p.classify(filepath.Join(canonical(filepath.Dir(abs)), filepath.Base(abs)), isDir)
}

// ClassifyBlocked is the fast path for callers that only ask whether a path
// is Blocked. abs must already be canonical (as Classify would make it) and
// isDir says whether it is a directory. It walks only the BlockFiles chains:
// Blocked wins over IndexOnly, so the IndexFiles and the built-in defaults
// never change a Blocked verdict or its File, Rule and Matched. A path that
// is not Blocked is reported as Allowed, whatever Classify would say.
func (p *Policy) ClassifyBlocked(abs string, isDir bool) Decision {
	return p.walk(abs, isDir, true)
}

func (p *Policy) classify(abs string, isDir bool) Decision {
	return p.walk(abs, isDir, false)
}

// walk classifies the canonical path abs. With blockOnly it consults only
// the BlockFiles and stops at the Blocked verdict, reporting anything else
// as Allowed.
func (p *Policy) walk(abs string, isDir, blockOnly bool) Decision {
	top := p.topFor(abs)
	rel, err := filepath.Rel(top, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return Decision{Class: Allowed}
	}
	segs := strings.Split(filepath.ToSlash(rel), "/")

	// One chain of scopes per ignore file name: each file is judged on its
	// own, so a negation in one file cannot re-include what another excludes.
	names := len(allFiles)
	if blockOnly {
		names = len(BlockFiles)
	}
	chains := make([][]scope, names)
	var indexHit *Decision
	dir := top
	for i, seg := range segs {
		var dr *dirRules
		if blockOnly {
			dr = p.blockRulesFor(dir)
		} else {
			dr = p.rulesFor(dir)
		}
		for n, rules := range dr.rules[:names] {
			if len(rules) > 0 {
				chains[n] = append(chains[n], scope{dir, rules})
			}
		}
		entry := filepath.Join(dir, seg)
		entryIsDir := isDir || i < len(segs)-1
		for n := range BlockFiles {
			if r, ok := excludedBy(chains[n], entry, entryIsDir); ok {
				return Decision{Class: Blocked, File: r.File, Rule: r.Text, Matched: entry}
			}
		}
		if !blockOnly && indexHit == nil {
			for n := len(BlockFiles); n < len(allFiles); n++ {
				if r, ok := excludedBy(chains[n], entry, entryIsDir); ok {
					indexHit = &Decision{Class: IndexOnly, File: r.File, Rule: r.Text, Matched: entry}
					break
				}
			}
		}
		dir = entry
	}
	if blockOnly {
		return Decision{Class: Allowed}
	}
	if indexHit != nil {
		return *indexHit
	}
	if r, ok := ignorefile.LastMatch(top, defaultRules, abs, isDir); ok {
		return Decision{Class: IndexOnly, Rule: r.Text, Matched: abs, Default: true}
	}
	return Decision{Class: Allowed}
}

// topFor returns the outermost directory whose ignore files apply to abs.
func (p *Policy) topFor(abs string) string {
	if abs == p.root {
		return p.top
	}
	return p.TopDir(filepath.Dir(abs))
}

// TopDir returns the outermost directory whose ignore files apply to entries
// of the canonical directory dir: the root of the git work tree enclosing the
// workspace (or the workspace root outside git) when dir is the workspace
// root or lies under it, otherwise the nearest enclosing directory (dir
// included) holding a .git entry, otherwise dir itself.
func (p *Policy) TopDir(dir string) string {
	if dir == p.root || strings.HasPrefix(dir, strings.TrimSuffix(p.root, string(filepath.Separator))+string(filepath.Separator)) {
		return p.top
	}
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir
		}
		d = parent
	}
}

// rulesFor returns dir's parsed ignore rules, reloading them when any ignore
// file changed since they were cached.
func (p *Policy) rulesFor(dir string) *dirRules {
	stamps := stampsFor(dir)
	p.mu.Lock()
	defer p.mu.Unlock()
	if dr, ok := p.cache[dir]; ok && sameStamps(dr.stamps, stamps) {
		return dr
	}
	dr := &dirRules{stamps: stamps, rules: make([][]ignorefile.Rule, len(allFiles))}
	for n, name := range allFiles {
		if stamps[n].exists {
			dr.rules[n] = ignorefile.Load(dir, []string{name})
		}
	}
	p.cache[dir] = dr
	return dr
}

// blockRulesFor returns a dirRules whose BlockFiles rules are current for
// dir. It stats only the BlockFiles: when they match the cached entry's
// stamps that entry's block rules are what rulesFor would load, so it is
// returned even if an IndexFiles file changed since (its index rules may then
// be stale and must not be used). Otherwise it reloads through rulesFor.
func (p *Policy) blockRulesFor(dir string) *dirRules {
	stamps := stampFiles(dir, BlockFiles)
	p.mu.Lock()
	dr, ok := p.cache[dir]
	p.mu.Unlock()
	if ok && sameStamps(dr.stamps[:len(BlockFiles)], stamps) {
		return dr
	}
	return p.rulesFor(dir)
}

func stampsFor(dir string) []fileStamp { return stampFiles(dir, allFiles) }

func stampFiles(dir string, names []string) []fileStamp {
	stamps := make([]fileStamp, len(names))
	for n, name := range names {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
			stamps[n] = fileStamp{exists: true, modTime: info.ModTime(), size: info.Size()}
		}
	}
	return stamps
}

func sameStamps(a, b []fileStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].exists != b[i].exists || a[i].size != b[i].size || !a[i].modTime.Equal(b[i].modTime) {
			return false
		}
	}
	return true
}

// canonical returns path made absolute, cleaned and with symlinks resolved
// along its longest existing prefix (tool.ResourceKey), so a path that does
// not exist yet still resolves through a symlinked parent.
func canonical(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return tool.ResourceKey(abs)
}
