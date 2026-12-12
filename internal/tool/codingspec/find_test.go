package codingspec

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Characterization tests for find: pin today's glob semantics, ignore
// handling, ordering and limits.

func runFind(t *testing.T, root string, a FindArgs) (string, error) {
	t.Helper()
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	res, err := findSpec(root).Invoke(context.Background(), raw)
	return res.Content, err
}

func mustFind(t *testing.T, root string, a FindArgs) string {
	t.Helper()
	out, err := runFind(t, root, a)
	if err != nil {
		t.Fatalf("find %+v: %v", a, err)
	}
	return out
}

func TestFindGlobHonoursIgnoreAndSorts(t *testing.T) {
	root := newSearchFixture(t, true)
	got := mustFind(t, root, FindArgs{Pattern: "*.txt"})
	// Gitignored files are absent, hidden ones present, .git/ skipped, and
	// the symlink to a file is listed like a regular file.
	want := strings.Join([]string{
		".hdir/x.txt",
		"a.txt",
		"linkfile.txt",
		"other/local.txt",
		"sub/keep.txt",
		"sub/top-only.txt",
	}, "\n")
	if got != want {
		t.Fatalf("find *.txt:\n%s\nwant:\n%s", got, want)
	}
}

func TestFindSymlinkedDirectoryNotFollowed(t *testing.T) {
	root := newSearchFixture(t, true)
	// The symlinked directory is reported as a plain entry (no trailing
	// "/") and is never descended into, so nothing appears under linkdir/.
	if got := mustFind(t, root, FindArgs{Pattern: "link*"}); got != "linkdir\nlinkfile.txt" {
		t.Fatalf("find link* = %q", got)
	}
	// "linkdir/**" matches only the link entry itself (a trailing ** matches
	// zero segments); there are no entries beneath it.
	if got := mustFind(t, root, FindArgs{Pattern: "linkdir/**"}); got != "linkdir" {
		t.Fatalf("find linkdir/** = %q", got)
	}
	// Searching through the symlink as the path does descend: os.ReadDir
	// follows the root symlink itself.
	if got := mustFind(t, root, FindArgs{Pattern: "*.txt", Path: "linkdir"}); got != "keep.txt\ntop-only.txt" {
		t.Fatalf("find in linkdir = %q", got)
	}
}

func TestFindDirectoriesAndPathPatterns(t *testing.T) {
	root := newSearchFixture(t, true)
	// Directories match too and carry a trailing "/".
	if got := mustFind(t, root, FindArgs{Pattern: "sub"}); got != "sub/" {
		t.Fatalf("find sub = %q", got)
	}
	// Ignored directories are pruned, so nothing under build/ appears.
	if got := mustFind(t, root, FindArgs{Pattern: "build"}); got != "No files found matching pattern" {
		t.Fatalf("find build = %q", got)
	}
	// A pattern with '/' floats unless anchored with a leading '/'.
	if got := mustFind(t, root, FindArgs{Pattern: "sub/*.txt"}); got != "sub/keep.txt\nsub/top-only.txt" {
		t.Fatalf("find sub/*.txt = %q", got)
	}
	if got := mustFind(t, root, FindArgs{Pattern: "/keep.txt"}); got != "No files found matching pattern" {
		t.Fatalf("find /keep.txt = %q", got)
	}
	// Ancestor .gitignore rules apply when find starts in a subdirectory of
	// a repo: the root *.log hides sub/deep.log.
	if got := mustFind(t, root, FindArgs{Pattern: "*", Path: "sub"}); got != ".gitignore\nkeep.txt\ntop-only.txt" {
		t.Fatalf("find * in sub = %q", got)
	}
}

func TestFindOrderIsSortedDFSNotLexicographic(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"a/z.go": "",
		"a-b.go": "",
		"B.go":   "",
		"c/d.go": "",
		"c.go":   "",
	})
	// Each directory is listed in byte order and descended immediately, so
	// "a/z.go" precedes "a-b.go" although '-' sorts before '/'.
	if got := mustFind(t, root, FindArgs{Pattern: "*.go"}); got != "B.go\na/z.go\na-b.go\nc/d.go\nc.go" {
		t.Fatalf("find order = %q", got)
	}
}

func TestFindSmartCase(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"UP.TXT": "", "low.txt": ""})
	if got := mustFind(t, root, FindArgs{Pattern: "*.txt"}); got != "UP.TXT\nlow.txt" {
		t.Fatalf("lowercase pattern = %q", got)
	}
	if got := mustFind(t, root, FindArgs{Pattern: "*.TXT"}); got != "UP.TXT" {
		t.Fatalf("mixed-case pattern = %q", got)
	}
}

func TestFindLimitNotice(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	for i := 0; i < 5; i++ {
		files[fmt.Sprintf("f%d.txt", i)] = ""
	}
	writeFixture(t, root, files)
	if got := mustFind(t, root, FindArgs{Pattern: "*.txt", Limit: 3}); got != "f0.txt\nf1.txt\nf2.txt\n\n[3 results limit reached. Use limit=6 for more, or refine pattern]" {
		t.Fatalf("limited find = %q", got)
	}
	// Exactly limit results also reports the limit as reached.
	if got := mustFind(t, root, FindArgs{Pattern: "*.txt", Limit: 5}); !strings.HasSuffix(got, "[5 results limit reached. Use limit=10 for more, or refine pattern]") {
		t.Fatalf("exact-limit find = %q", got)
	}
	if got := mustFind(t, root, FindArgs{Pattern: "*.txt", Limit: 6}); strings.Contains(got, "limit reached") {
		t.Fatalf("below-limit find = %q", got)
	}
}

func TestFindByteLimitPanics(t *testing.T) {
	// BUG (recorded, not fixed): like grep, find output above DefaultMaxBytes
	// panics in TruncateHead(..., maxInt, DefaultMaxBytes) instead of
	// reporting "[50.0KB limit reached]".
	root := t.TempDir()
	files := map[string]string{}
	name := strings.Repeat("n", 200)
	for i := 0; i < 300; i++ {
		files[fmt.Sprintf("%s%03d.txt", name, i)] = ""
	}
	writeFixture(t, root, files)
	var msg string
	func() {
		defer func() {
			if r := recover(); r != nil {
				msg = fmt.Sprint(r)
			}
		}()
		_, _ = runFind(t, root, FindArgs{Pattern: "*.txt"})
	}()
	if !strings.Contains(msg, "makeslice: cap out of range") {
		t.Fatalf("expected the current byte-limit panic, got %q", msg)
	}
}

func TestFindErrors(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"a.txt": ""})
	if _, err := runFind(t, root, FindArgs{Pattern: "*", Path: "missing"}); err == nil || err.Error() != "Path not found: missing" {
		t.Fatalf("missing path err = %v", err)
	}
	if _, err := runFind(t, root, FindArgs{Pattern: "*", Path: "a.txt"}); err == nil || err.Error() != "Not a directory: a.txt" {
		t.Fatalf("file path err = %v", err)
	}
	if _, err := runFind(t, root, FindArgs{Pattern: "["}); err == nil || err.Error() != "Invalid glob pattern: [" {
		t.Fatalf("bad glob err = %v", err)
	}
}
