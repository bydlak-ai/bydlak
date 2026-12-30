package codingspec

import (
	"path"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/ignorefile"
)

// matchGlob reports whether the slash-separated path p matches pattern.
// Within a segment, '*', '?', and '[...]' have path.Match semantics and never
// cross '/'. A segment that is exactly "**" matches zero or more whole
// segments. This is the one glob engine behind both find's pattern matching
// and gitignore rule matching (it lives in ignorefile, shared with the
// code-intelligence ignore policy).
func matchGlob(pattern, p string) bool {
	return ignorefile.MatchGlob(pattern, p)
}

// validGlob reports whether every segment of pattern is a well-formed
// path.Match pattern, so malformed globs fail loudly instead of silently
// matching nothing.
func validGlob(pattern string) bool {
	for _, seg := range strings.Split(pattern, "/") {
		if _, err := path.Match(seg, "x"); err != nil {
			return false
		}
	}
	return true
}
