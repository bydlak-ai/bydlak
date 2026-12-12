package codingspec

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Characterization tests: they pin how grep behaves today, on both the
// ripgrep and the native Go backend, so later changes to the walker and the
// ignore engine are measured against it. Where the two backends differ the
// test records each one's own behaviour.

// writeFixture creates files under root from a path -> content map, making
// parent directories as needed.
func writeFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// newSearchFixture builds a small repo exercising every rule the walker
// knows: a .git dir, root and nested .gitignore files, hidden files and
// directories, a binary file, and symlinks to a file and to a directory.
// withGit controls whether the root is marked as a git repo (.git dir).
func newSearchFixture(t *testing.T, withGit bool) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		".gitignore":       "*.log\nbuild/\n/top-only.txt\n",
		"a.txt":            "alpha\nneedle one\n",
		"debug.log":        "needle in log\n",
		"build/out.txt":    "needle built\n",
		"top-only.txt":     "needle top\n",
		".hidden":          "needle hidden\n",
		".hdir/x.txt":      "needle hidden dir\n",
		"sub/.gitignore":   "local.txt\n",
		"sub/local.txt":    "needle local\n",
		"sub/keep.txt":     "needle keep\n",
		"sub/top-only.txt": "needle sub top\n",
		"sub/deep.log":     "needle deep log\n",
		"other/local.txt":  "needle other local\n",
		"bin.dat":          "needle\x00binary\n",
	}
	if withGit {
		files[".git/HEAD"] = "needle in git metadata\n"
	}
	writeFixture(t, root, files)
	if err := os.Symlink("sub", filepath.Join(root, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.txt", filepath.Join(root, "linkfile.txt")); err != nil {
		t.Fatal(err)
	}
	return root
}

func runGrep(t *testing.T, root string, nativeOnly bool, a GrepArgs) (string, error) {
	t.Helper()
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	res, err := grepSpec(root, nativeOnly).Invoke(context.Background(), raw)
	return res.Content, err
}

// grepPanics runs grep and returns the recovered panic message, or "" if it
// did not panic.
func grepPanics(t *testing.T, root string, nativeOnly bool, a GrepArgs) (msg string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	_, _ = runGrep(t, root, nativeOnly, a)
	return ""
}

func mustGrep(t *testing.T, root string, nativeOnly bool, a GrepArgs) string {
	t.Helper()
	out, err := runGrep(t, root, nativeOnly, a)
	if err != nil {
		t.Fatalf("grep %+v: %v", a, err)
	}
	return out
}

// grepBackends runs fn once per backend. The rg backend is selected by
// grepSpec(root, false) when rg is on PATH; when it is not, that subtest is
// skipped. The native backend uses the existing nativeOnly seam.
func grepBackends(t *testing.T, fn func(t *testing.T, nativeOnly bool)) {
	t.Run("rg", func(t *testing.T) {
		if _, err := exec.LookPath("rg"); err != nil {
			t.Skip("ripgrep (rg) not on PATH; rg backend not exercised")
		}
		fn(t, false)
	})
	t.Run("native", func(t *testing.T) {
		fn(t, true)
	})
}

// sortedLines returns the result's lines sorted, for order-insensitive
// comparison (rg searches in parallel, so its order is not deterministic).
func sortedLines(s string) []string {
	lines := strings.Split(s, "\n")
	sort.Strings(lines)
	return lines
}

func TestGrepNativeLiteralFullOutput(t *testing.T) {
	root := newSearchFixture(t, true)
	got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Literal: true})
	// Native output is in walk order: a sorted DFS. Gitignored files
	// (debug.log, build/, /top-only.txt, sub/local.txt, sub/deep.log), .git/
	// and the binary bin.dat are absent; hidden files are present. The
	// symlinked file linkfile.txt IS searched (os.ReadFile follows it), while
	// the symlinked directory linkdir is neither descended nor searched.
	want := strings.Join([]string{
		".hdir/x.txt:1: needle hidden dir",
		".hidden:1: needle hidden",
		"a.txt:2: needle one",
		"linkfile.txt:2: needle one",
		"other/local.txt:1: needle other local",
		"sub/keep.txt:1: needle keep",
		"sub/top-only.txt:1: needle sub top",
	}, "\n")
	if got != want {
		t.Fatalf("native grep output:\n%s\nwant:\n%s", got, want)
	}
}

func TestGrepLiteralRespectsIgnoreHiddenAndBinary(t *testing.T) {
	grepBackends(t, func(t *testing.T, nativeOnly bool) {
		root := newSearchFixture(t, true)
		got := mustGrep(t, root, nativeOnly, GrepArgs{Pattern: "needle", Literal: true})
		for _, want := range []string{
			"a.txt:2: needle one",
			".hidden:1: needle hidden",
			".hdir/x.txt:1: needle hidden dir",
			"other/local.txt:1: needle other local", // nested rule only applies below sub/
			"sub/keep.txt:1: needle keep",
			"sub/top-only.txt:1: needle sub top", // anchored /top-only.txt applies only at root
		} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in:\n%s", want, got)
			}
		}
		for _, absent := range []string{
			"debug.log", "build/out.txt", "\ntop-only.txt", "sub/local.txt", "sub/deep.log", "bin.dat",
		} {
			if strings.Contains("\n"+got, absent) {
				t.Errorf("unexpected %q in:\n%s", absent, got)
			}
		}
		if strings.HasPrefix(got, "top-only.txt") {
			t.Errorf("root top-only.txt should be ignored:\n%s", got)
		}
		gitMeta := strings.Contains(got, "needle in git metadata")
		if nativeOnly {
			if gitMeta {
				t.Errorf("native grep searched .git/:\n%s", got)
			}
		} else {
			// rg is run with --hidden and no .git exclusion glob; record
			// whatever it does with .git/ rather than asserting it.
			t.Logf("rg backend searched .git/: %v", gitMeta)
		}
	})
}

func TestGrepAncestorIgnoreInsideRepo(t *testing.T) {
	grepBackends(t, func(t *testing.T, nativeOnly bool) {
		root := newSearchFixture(t, true)
		got := mustGrep(t, root, nativeOnly, GrepArgs{Pattern: "needle", Literal: true, Path: "sub"})
		// Paths are relative to the search directory. The root .gitignore's
		// *.log excludes sub/deep.log; sub/.gitignore excludes local.txt.
		want := []string{"keep.txt:1: needle keep", "top-only.txt:1: needle sub top"}
		if got := sortedLines(got); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("grep in sub:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}

func TestGrepNativeAncestorIgnoreNeedsGitRepo(t *testing.T) {
	// Without a .git directory above the search path, loadAncestorIgnores
	// applies no ancestor scopes: the root's *.log no longer hides sub/deep.log
	// when grep starts in sub/.
	root := newSearchFixture(t, false)
	got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Literal: true, Path: "sub"})
	want := "deep.log:1: needle deep log\nkeep.txt:1: needle keep\ntop-only.txt:1: needle sub top"
	if got != want {
		t.Fatalf("grep in sub without repo:\n%s\nwant:\n%s", got, want)
	}
	// From the root itself, the root .gitignore applies with or without .git.
	if top := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Literal: true}); strings.Contains(top, "deep.log") || strings.Contains(top, "debug.log") {
		t.Fatalf("root .gitignore not applied without .git:\n%s", top)
	}
}

func TestGrepNativeSingleFileUsesBasename(t *testing.T) {
	root := newSearchFixture(t, true)
	got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Path: "sub/keep.txt"})
	if got != "keep.txt:1: needle keep" {
		t.Fatalf("single file grep = %q", got)
	}
	// A file named explicitly is searched even when gitignored.
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Path: "debug.log"}); got != "debug.log:1: needle in log" {
		t.Fatalf("explicit ignored file grep = %q", got)
	}
	// An explicitly named binary file is still skipped.
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Path: "bin.dat"}); got != "No matches found" {
		t.Fatalf("explicit binary grep = %q", got)
	}
}

func TestGrepNativeBinaryDetectionWindow(t *testing.T) {
	// Binary detection only probes the first 1024 bytes: a NUL after that
	// does not mark the file binary.
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"early.bin": "\x00" + strings.Repeat("x", 10) + "\nneedle\n",
		"late.bin":  strings.Repeat("x", 1100) + "\x00\nneedle\n",
	})
	got := mustGrep(t, root, true, GrepArgs{Pattern: "needle"})
	if got != "late.bin:2: needle" {
		t.Fatalf("binary window grep = %q", got)
	}
}

func TestGrepMatchLimitNotice(t *testing.T) {
	grepBackends(t, func(t *testing.T, nativeOnly bool) {
		root := t.TempDir()
		var b strings.Builder
		for i := 0; i < 150; i++ {
			fmt.Fprintf(&b, "needle %d\n", i)
		}
		writeFixture(t, root, map[string]string{"many.txt": b.String()})

		got := mustGrep(t, root, nativeOnly, GrepArgs{Pattern: "needle"})
		const notice = "\n\n[100 matches limit reached. Use limit=200 for more, or refine pattern]"
		if !strings.HasSuffix(got, notice) {
			t.Fatalf("default limit notice missing:\n%s", got)
		}
		if n := strings.Count(strings.TrimSuffix(got, notice), "\n") + 1; n != 100 {
			t.Fatalf("got %d match lines, want 100", n)
		}

		// A result count exactly equal to the limit also reports the limit
		// as reached (len(matches) >= limit), even though nothing was cut.
		got = mustGrep(t, root, nativeOnly, GrepArgs{Pattern: "needle 14[0-9]", Limit: 10})
		if !strings.HasSuffix(got, "[10 matches limit reached. Use limit=20 for more, or refine pattern]") {
			t.Fatalf("exact-limit notice missing:\n%s", got)
		}
		got = mustGrep(t, root, nativeOnly, GrepArgs{Pattern: "needle 14[0-9]", Limit: 11})
		if strings.Contains(got, "limit reached") {
			t.Fatalf("unexpected notice below limit:\n%s", got)
		}
	})
}

func TestGrepByteAndLineTruncationNotices(t *testing.T) {
	grepBackends(t, func(t *testing.T, nativeOnly bool) {
		root := t.TempDir()
		var b strings.Builder
		for i := 0; i < 200; i++ {
			fmt.Fprintf(&b, "needle %03d %s\n", i, strings.Repeat("y", 400))
		}
		writeFixture(t, root, map[string]string{
			"wide.txt": b.String(),
			"long.txt": "needle " + strings.Repeat("z", 600) + "\n",
		})

		// BUG (recorded, not fixed): output above DefaultMaxBytes never
		// reaches the "[50.0KB limit reached]" notice. grep calls
		// TruncateHead(out, maxInt, DefaultMaxBytes), and TruncateHead's
		// make([]string, 0, maxLines) panics with "makeslice: cap out of
		// range" for maxLines == maxInt. find and ls share the call shape.
		// When this is fixed, assert the byte-limit notice here instead.
		if msg := grepPanics(t, root, nativeOnly, GrepArgs{Pattern: "needle", Path: "wide.txt", Limit: 1000}); !strings.Contains(msg, "makeslice: cap out of range") {
			t.Fatalf("expected the current byte-limit panic, got %q", msg)
		}

		var got string
		got = mustGrep(t, root, nativeOnly, GrepArgs{Pattern: "needle", Path: "long.txt"})
		want := "long.txt:1: needle " + strings.Repeat("z", GrepMaxLineLength-len("needle ")) +
			"... [truncated]\n\n[Some lines truncated to 500 chars. Use read tool to see full lines]"
		if got != want {
			t.Fatalf("long line grep = %q", got)
		}
	})
}

func TestGrepNativeContextAndOptions(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"c.txt":        "one\ntwo NEEDLE\nthree\nfour\n",
		"d/e.go":       "needle.x\n",
		"d/f/g.go":     "needleAx\n",
		"crlf.txt":     "needle\r\nnext\r\n",
		"unmatched.md": "nothing\n",
	})
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Path: "c.txt", IgnoreCase: true, Context: 1}); got != "c.txt-1- one\nc.txt:2: two NEEDLE\nc.txt-3- three" {
		t.Fatalf("context output = %q", got)
	}
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Path: "c.txt"}); got != "No matches found" {
		t.Fatalf("case-sensitive by default = %q", got)
	}
	// Regex vs literal: "." is a wildcard unless literal.
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle.x", Path: "d"}); got != "e.go:1: needle.x\nf/g.go:1: needleAx" {
		t.Fatalf("regex grep = %q", got)
	}
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle.x", Path: "d", Literal: true}); got != "e.go:1: needle.x" {
		t.Fatalf("literal grep = %q", got)
	}
	// A bare glob matches basenames anywhere; one with '/' matches the
	// relative path, floating unless anchored.
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Glob: "*.go"}); got != "d/e.go:1: needle.x\nd/f/g.go:1: needleAx" {
		t.Fatalf("basename glob = %q", got)
	}
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Glob: "f/*.go"}); got != "d/f/g.go:1: needleAx" {
		t.Fatalf("floating path glob = %q", got)
	}
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Glob: "/f/*.go"}); got != "No matches found" {
		t.Fatalf("anchored path glob = %q", got)
	}
	// CR is stripped from CRLF lines.
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle$", Path: "crlf.txt"}); got != "crlf.txt:1: needle" {
		t.Fatalf("crlf grep = %q", got)
	}
}

func TestGrepNativeErrors(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"a.txt": "x\n"})
	if _, err := runGrep(t, root, true, GrepArgs{Pattern: "x", Path: "missing"}); err == nil || err.Error() != "Path not found: missing" {
		t.Fatalf("missing path err = %v", err)
	}
	if _, err := runGrep(t, root, true, GrepArgs{Pattern: "("}); err == nil || !strings.HasPrefix(err.Error(), "regex parse error: ") {
		t.Fatalf("bad regex err = %v", err)
	}
	// An invalid glob is not rejected by grep: it simply matches nothing.
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "x", Glob: "["}); got != "No matches found" {
		t.Fatalf("invalid glob grep = %q", got)
	}
}

func TestGrepNativeTimingBaseline(t *testing.T) {
	root := t.TempDir()
	const dirs, perDir = 40, 50
	body := strings.Repeat("lorem ipsum dolor sit amet\n", 40)
	for d := 0; d < dirs; d++ {
		dir := filepath.Join(root, fmt.Sprintf("pkg%02d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < perDir; f++ {
			content := body
			if f%10 == 0 {
				content += "needle marker\n"
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d.txt", f)), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Limit above the match count (200) so the walk covers every file.
	start := time.Now()
	got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Limit: 1000})
	elapsed := time.Since(start)
	if n := strings.Count(got, "\n") + 1; n != dirs*perDir/10 {
		t.Fatalf("got %d matches, want %d", n, dirs*perDir/10)
	}
	t.Logf("baseline: native grep over %d files took %s", dirs*perDir, elapsed)
}
