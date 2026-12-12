// Package ignorefile parses and matches gitignore-syntax ignore files.
//
// It is the one implementation behind the coding tools' .gitignore-aware walk
// (internal/tool/codingspec) and the code-intelligence ignore policy
// (internal/codeintel). It sits below both so either can import it without a
// cycle. The file names it reads are always supplied by the caller.
package ignorefile

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Rule is one parsed ignore-file line.
type Rule struct {
	Pattern  string
	Negate   bool
	DirOnly  bool // trailing '/': only matches directories
	Anchored bool // non-trailing '/': matched relative to the ignore file's dir
	Text     string
	// File is the absolute path of the ignore file the rule came from. It is
	// empty for rules parsed with Parse.
	File string
}

// Matches reports whether the rule applies to rel, a slash-separated path
// relative to the directory holding the rule's ignore file.
func (r Rule) Matches(rel string, isDir bool) bool {
	if r.DirOnly && !isDir {
		return false
	}
	p := r.Pattern
	if !r.Anchored {
		p = "**/" + p
	}
	return MatchGlob(p, rel)
}

// Parse parses gitignore-syntax content. Unsupported edge: backslash-escaped
// trailing spaces (escaped leading '#' and '!' are handled). Text holds each
// rule's line with trailing whitespace trimmed.
func Parse(data []byte) []Rule {
	var rules []Rule
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(strings.TrimSuffix(raw, "\r"), " ")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		r := Rule{Text: line}
		if strings.HasPrefix(line, "!") {
			r.Negate = true
			line = line[1:]
		}
		line = strings.TrimPrefix(line, `\`)
		if strings.HasSuffix(line, "/") {
			r.DirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.Contains(line, "/") {
			r.Anchored = true
			line = strings.TrimPrefix(line, "/")
		}
		if line == "" {
			continue
		}
		r.Pattern = line
		rules = append(rules, r)
	}
	return rules
}

// Load reads each named ignore file in dir, in order, and returns their rules
// concatenated with File set. Under last-match-wins, a later name therefore
// takes precedence over an earlier one in the same directory. Missing or
// unreadable files contribute nothing.
func Load(dir string, names []string) []Rule {
	var rules []Rule
	for _, name := range names {
		file := filepath.Join(dir, name)
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, r := range Parse(data) {
			r.File = file
			rules = append(rules, r)
		}
	}
	return rules
}

// LastMatch returns the last of rules, loaded from dir, that matches abs, and
// whether any did. A negated rule is returned like any other: the caller
// decides that abs is excluded when the last match is not negated. dir itself
// and paths outside dir never match.
func LastMatch(dir string, rules []Rule, abs string, isDir bool) (Rule, bool) {
	rel, err := filepath.Rel(dir, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return Rule{}, false
	}
	rel = filepath.ToSlash(rel)
	var last Rule
	found := false
	for _, r := range rules {
		if r.Matches(rel, isDir) {
			last, found = r, true
		}
	}
	return last, found
}

// MatchGlob reports whether the slash-separated path p matches pattern.
// Within a segment, '*', '?', and '[...]' have path.Match semantics and never
// cross '/'. A segment that is exactly "**" matches zero or more whole
// segments.
func MatchGlob(pattern, p string) bool {
	return matchSegs(strings.Split(pattern, "/"), strings.Split(p, "/"))
}

func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 0 && pat[0] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat, segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], segs[0]); err != nil || !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}
