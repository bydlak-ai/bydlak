package codeintel

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/michalbe/bydlak/internal/ignorefile"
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
	return &Policy{root: canonical(root), cache: map[string]*dirRules{}}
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

func (p *Policy) classify(abs string, isDir bool) Decision {
	top := p.topFor(abs)
	rel, err := filepath.Rel(top, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return Decision{Class: Allowed}
	}
	segs := strings.Split(filepath.ToSlash(rel), "/")

	// One chain of scopes per ignore file name: each file is judged on its
	// own, so a negation in one file cannot re-include what another excludes.
	chains := make([][]scope, len(allFiles))
	var indexHit *Decision
	dir := top
	for i, seg := range segs {
		dr := p.rulesFor(dir)
		for n, rules := range dr.rules {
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
		if indexHit == nil {
			for n := len(BlockFiles); n < len(allFiles); n++ {
				if r, ok := excludedBy(chains[n], entry, entryIsDir); ok {
					indexHit = &Decision{Class: IndexOnly, File: r.File, Rule: r.Text, Matched: entry}
					break
				}
			}
		}
		dir = entry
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
	if abs == p.root || strings.HasPrefix(abs, p.root+string(filepath.Separator)) ||
		(strings.HasSuffix(p.root, string(filepath.Separator)) && strings.HasPrefix(abs, p.root)) {
		return p.root
	}
	start := filepath.Dir(abs)
	for dir := start; ; {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return start
		}
		dir = parent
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

func stampsFor(dir string) []fileStamp {
	stamps := make([]fileStamp, len(allFiles))
	for n, name := range allFiles {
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
// along its longest existing prefix, so a path that does not exist yet still
// resolves through a symlinked parent.
func canonical(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	rest := ""
	for cur := abs; ; {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}
