package codingspec

import (
	"os"
	"path/filepath"

	"github.com/michalbe/bydlak/internal/ignorefile"
)

// gitignoreNames is the ignore file list the walk uses when an ignoreMatcher
// names none: grep and find honour .gitignore only.
var gitignoreNames = []string{".gitignore"}

// ignoreRule is one parsed .gitignore line, as the shared ignorefile parser
// produces it, reduced to the fields that decide matching.
type ignoreRule struct {
	pattern  string
	negate   bool
	dirOnly  bool // trailing '/': only matches directories
	anchored bool // non-trailing '/': matched relative to the .gitignore's dir
}

// parseIgnoreRules parses .gitignore content with ignorefile.Parse.
func parseIgnoreRules(data []byte) []ignoreRule {
	var rules []ignoreRule
	for _, r := range ignorefile.Parse(data) {
		rules = append(rules, ignoreRule{pattern: r.Pattern, negate: r.Negate, dirOnly: r.DirOnly, anchored: r.Anchored})
	}
	return rules
}

type ignoreScope struct {
	dir   string // absolute directory containing the ignore files
	rules []ignorefile.Rule
}

// ignoreMatcher is a stack of ignore-file scopes maintained during a DFS,
// outermost first. Pruning ignored directories at walk time gives git's
// "cannot re-include inside an excluded directory" semantics for free.
type ignoreMatcher struct {
	// names lists the ignore files read in each directory, in increasing
	// precedence. Nil means .gitignore only.
	names  []string
	scopes []ignoreScope
}

// push loads dir's ignore files if present and returns whether a scope was
// pushed (callers pop only when it was).
func (m *ignoreMatcher) push(dir string) bool {
	names := m.names
	if names == nil {
		names = gitignoreNames
	}
	rules := ignorefile.Load(dir, names)
	if len(rules) == 0 {
		return false
	}
	m.scopes = append(m.scopes, ignoreScope{dir: dir, rules: rules})
	return true
}

func (m *ignoreMatcher) pop() {
	m.scopes = m.scopes[:len(m.scopes)-1]
}

// ignored reports whether abs is excluded. Scopes are evaluated outermost
// first and rules in file order, with the last match winning, per gitignore
// precedence.
func (m *ignoreMatcher) ignored(abs string, isDir bool) bool {
	excluded := false
	for _, s := range m.scopes {
		if r, ok := ignorefile.LastMatch(s.dir, s.rules, abs, isDir); ok {
			excluded = !r.Negate
		}
	}
	return excluded
}

// loadAncestorIgnores pushes ignore-file scopes from the enclosing git repo
// root down to searchPath's parent, so searching a subtree still honors rules
// defined above it. Outside a git repo no ancestor scopes apply.
func loadAncestorIgnores(m *ignoreMatcher, searchPath string) {
	var chain []string
	dir := searchPath
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return // hit the filesystem root without finding a repo
		}
		dir = parent
		chain = append(chain, dir)
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		m.push(chain[i])
	}
}
