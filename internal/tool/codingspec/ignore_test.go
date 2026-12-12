package codingspec

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Characterization tests for the .gitignore parser, ignoreMatcher and
// walkTree: they pin today's semantics, including the gaps, so a later
// replacement can be checked against them.

func TestParseIgnoreRules(t *testing.T) {
	data := "# comment\n\n*.log  \r\n!keep.log\nbuild/\n/root-only\ndoc/frotz\n\\#hash\n\\!bang\n/\n!\nlogs/**/debug\n"
	got := parseIgnoreRules([]byte(data))
	want := []ignoreRule{
		{pattern: "*.log"}, // trailing spaces and CR trimmed
		{pattern: "keep.log", negate: true},
		{pattern: "build", dirOnly: true},
		{pattern: "root-only", anchored: true},
		{pattern: "doc/frotz", anchored: true},
		{pattern: "#hash"},
		{pattern: "!bang"},
		// "/" and "!" reduce to empty patterns and are dropped.
		{pattern: "logs/**/debug", anchored: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseIgnoreRules:\n got %+v\nwant %+v", got, want)
	}
}

func TestIgnoreMatcherScopes(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		".gitignore":       "*.log\n!keep.log\nbuild/\n/root-only\ndoc/frotz\nlogs/**/debug\n",
		"sub/.gitignore":   "keep.log\n!*.tmp\nlocal\n",
		"empty/.gitignore": "# only a comment\n",
	})
	m := &ignoreMatcher{}
	if !m.push(root) {
		t.Fatal("root scope not pushed")
	}
	if m.push(filepath.Join(root, "nothing-here")) {
		t.Fatal("pushed a scope for a dir without .gitignore")
	}
	if m.push(filepath.Join(root, "empty")) {
		t.Fatal("pushed a scope for a .gitignore with no rules")
	}

	abs := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	cases := []struct {
		rel   string
		isDir bool
		want  bool
	}{
		{"a.log", false, true},
		{"deep/x/a.log", false, true}, // unanchored rules float
		{"keep.log", false, false},    // later negation wins
		{"build", true, true},
		{"build", false, false},         // dirOnly does not match files
		{"build/out.txt", false, false}, // matcher alone does not ignore children; walkTree prunes the dir
		{"x/build", true, true},
		{"root-only", false, true},
		{"x/root-only", false, false}, // anchored to the .gitignore's dir
		{"doc/frotz", false, true},
		{"x/doc/frotz", false, false}, // a middle '/' anchors too
		{"logs/debug", false, true},   // ** matches zero segments
		{"logs/a/b/debug", false, true},
		{"", true, false}, // the scope's own directory is never matched
	}
	for _, c := range cases {
		if got := m.ignored(abs(c.rel), c.isDir); got != c.want {
			t.Errorf("root scope ignored(%q, dir=%v) = %v, want %v", c.rel, c.isDir, got, c.want)
		}
	}

	// A nested scope is evaluated after its ancestors, last match wins.
	if !m.push(abs("sub")) {
		t.Fatal("sub scope not pushed")
	}
	nested := []struct {
		rel   string
		isDir bool
		want  bool
	}{
		{"sub/keep.log", false, true}, // re-ignored by sub/.gitignore
		{"keep.log", false, false},    // sub rules do not reach above sub/
		{"sub/a.tmp", false, false},
		{"sub/a.log", false, true},
		{"sub/local", false, true},
		{"local", false, false},
	}
	for _, c := range nested {
		if got := m.ignored(abs(c.rel), c.isDir); got != c.want {
			t.Errorf("nested ignored(%q, dir=%v) = %v, want %v", c.rel, c.isDir, got, c.want)
		}
	}
	m.pop()
	if got := m.ignored(abs("sub/keep.log"), false); got {
		t.Error("sub scope still applied after pop")
	}
}

func TestLoadAncestorIgnores(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"repo/.git/HEAD":         "",
		"repo/.gitignore":        "*.log\n",
		"repo/a/.gitignore":      "*.tmp\n",
		"repo/a/b/.gitignore":    "*.bak\n",
		"repo/a/b/c/placeholder": "",
		"norepo/.gitignore":      "*.log\n",
		"norepo/a/placeholder":   "",
	})

	// Inside a repo: scopes from the repo root down to the search path's
	// parent, outermost first. The search path's own .gitignore is left for
	// the walk to push.
	m := &ignoreMatcher{}
	loadAncestorIgnores(m, filepath.Join(root, "repo/a/b"))
	var dirs []string
	for _, s := range m.scopes {
		dirs = append(dirs, s.dir)
	}
	if want := []string{filepath.Join(root, "repo"), filepath.Join(root, "repo/a")}; !reflect.DeepEqual(dirs, want) {
		t.Fatalf("ancestor scopes = %v, want %v", dirs, want)
	}

	// Outside a repo: no ancestor scopes at all.
	m = &ignoreMatcher{}
	loadAncestorIgnores(m, filepath.Join(root, "norepo/a"))
	if len(m.scopes) != 0 {
		t.Fatalf("scopes outside a repo = %+v", m.scopes)
	}

	// A .git *file* (as in a worktree or submodule) also marks the repo root.
	writeFixture(t, root, map[string]string{
		"wt/.git":          "gitdir: elsewhere\n",
		"wt/.gitignore":    "*.log\n",
		"wt/x/placeholder": "",
	})
	m = &ignoreMatcher{}
	loadAncestorIgnores(m, filepath.Join(root, "wt/x"))
	if len(m.scopes) != 1 || m.scopes[0].dir != filepath.Join(root, "wt") {
		t.Fatalf("scopes with .git file = %+v", m.scopes)
	}
}

type walkEntry struct {
	rel   string
	isDir bool
}

func collectWalk(t *testing.T, root string) []walkEntry {
	t.Helper()
	var got []walkEntry
	err := walkTree(context.Background(), guardFor(root), root, func(abs, rel string, isDir bool) error {
		if want := filepath.Join(root, filepath.FromSlash(rel)); abs != want {
			t.Errorf("abs %q does not match rel %q", abs, rel)
		}
		got = append(got, walkEntry{rel, isDir})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestWalkTreeFixture(t *testing.T) {
	root := newSearchFixture(t, true)
	got := collectWalk(t, root)
	want := []walkEntry{
		{".gitignore", false},
		{".hdir", true},
		{".hdir/x.txt", false},
		{".hidden", false},
		{"a.txt", false},
		{"bin.dat", false}, // binaries are walked; grep skips them itself
		{"linkdir", false}, // symlinked dir: reported as a non-dir, not followed
		{"linkfile.txt", false},
		{"other", true},
		{"other/local.txt", false},
		{"sub", true},
		{"sub/.gitignore", false},
		{"sub/keep.txt", false},
		{"sub/top-only.txt", false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("walkTree:\n got %+v\nwant %+v", got, want)
	}
}

func TestWalkTreeEdgeCases(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		".gitignore":              "build/\n!build/keep.txt\n",
		"build/keep.txt":          "",
		"nested/.git":             "gitdir: x\n", // a .git file is not skipped
		"nested/deeper/.git/HEAD": "",            // a nested .git dir is
		"nested/deeper/f":         "",
	})
	got := collectWalk(t, root)
	// No re-include inside an excluded directory: build/ is pruned whole.
	want := []walkEntry{
		{".gitignore", false},
		{"nested", true},
		{"nested/.git", false},
		{"nested/deeper", true},
		{"nested/deeper/f", false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("walkTree edge cases:\n got %+v\nwant %+v", got, want)
	}
}

func TestWalkTreeStopAndCancel(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"a": "", "b": "", "c": ""})

	var seen []string
	err := walkTree(context.Background(), guardFor(root), root, func(_, rel string, _ bool) error {
		seen = append(seen, rel)
		if len(seen) == 2 {
			return errWalkStop
		}
		return nil
	})
	if err != nil || strings.Join(seen, ",") != "a,b" {
		t.Fatalf("errWalkStop: err=%v seen=%v", err, seen)
	}

	sentinel := errors.New("boom")
	if err := walkTree(context.Background(), guardFor(root), root, func(string, string, bool) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("callback error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := walkTree(ctx, guardFor(root), root, func(string, string, bool) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled walk = %v", err)
	}

	// A missing root is not an error: unreadable directories are skipped.
	if err := walkTree(context.Background(), guardFor(root), filepath.Join(root, "missing"), func(string, string, bool) error {
		t.Fatal("callback called for missing root")
		return nil
	}); err != nil {
		t.Fatalf("missing root = %v", err)
	}
}
