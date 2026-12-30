package codeintel

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// IssueURL is where users report a failed code index.
const IssueURL = "https://github.com/bydlak-ai/bydlak/issues/new"

// IssueHint asks the user to report a failure, with its report attached.
const IssueHint = "Please open an issue at " + IssueURL + " and paste the report below. " +
	"Paths and names are removed from it; check it before sending."

// reportLines caps how many lines of engine output a report carries.
const reportLines = 20

// failureReport is the text a user pastes into a bug report when the index
// failed: what happened, the engine version and platform, and the engine's
// last output, with paths and names removed (see anonymize).
func failureReport(root, engineVersion, what string, details ...string) string {
	var b strings.Builder
	b.WriteString("Bydlak code index failure\n")
	v := engineVersion
	if v == "" {
		v = "unknown"
	}
	fmt.Fprintf(&b, "Engine: %s (%s/%s)\n", v, runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&b, "What happened: %s\n", anonymize(what, root))
	for _, d := range details {
		if d = strings.TrimSpace(anonymize(d, root)); d != "" {
			b.WriteString(d)
			b.WriteByte('\n')
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// lastLines returns the last n non-empty lines of s.
func lastLines(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

var (
	// pathToken is a path-like word: it starts at the beginning of the text
	// or after a space, quote, bracket or '=' and contains a slash.
	pathToken = regexp.MustCompile(`(^|[\s'"(\[=])([^\s'"()\[\]<>,;:]*[/\\][^\s'"()\[\]<>,;:]*)`)
	// Engine and Rust library source locations name no user data and say
	// where a panic happened, so they are kept.
	engineSource = regexp.MustCompile(`^(?:crates/engine/src|library/(?:std|core|alloc))/`)
	registryPath = regexp.MustCompile(`/registry/src/[^/]+/(.+)$`)
	rustcPath    = regexp.MustCompile(`^/rustc/[0-9a-f]+/(.+)$`)
	safeExt      = regexp.MustCompile(`^\.[A-Za-z0-9]{1,8}$`)
)

// anonymize removes what could identify the user or their code from text:
// every path becomes <path> plus its extension (engine and dependency source
// locations excepted), and the user, host and home directory names are
// replaced.
func anonymize(text, root string) string {
	out := pathToken.ReplaceAllStringFunc(text, func(m string) string {
		sub := pathToken.FindStringSubmatch(m)
		return sub[1] + anonymizePath(sub[2])
	})
	for _, name := range identity(root) {
		out = strings.ReplaceAll(out, name, "<redacted>")
	}
	return out
}

func anonymizePath(p string) string {
	if engineSource.MatchString(p) {
		return p
	}
	if m := registryPath.FindStringSubmatch(p); m != nil {
		return m[1]
	}
	if m := rustcPath.FindStringSubmatch(p); m != nil {
		return m[1]
	}
	if ext := filepath.Ext(p); safeExt.MatchString(ext) {
		return "<path>" + ext
	}
	return "<path>"
}

// identity lists the names that could identify the user outside a path:
// user name, host name, and the workspace and home directory names.
func identity(root string) []string {
	var names []string
	add := func(n string) {
		if len(n) >= 3 {
			names = append(names, n)
		}
	}
	if u, err := user.Current(); err == nil {
		add(u.Username)
	}
	if h, err := os.Hostname(); err == nil {
		add(strings.SplitN(h, ".", 2)[0])
	}
	if root != "" {
		add(filepath.Base(root))
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Base(home))
	}
	return names
}
