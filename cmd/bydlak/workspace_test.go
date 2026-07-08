package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWebWorkspaceRoot(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "nested")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	check := func(path, want string) {
		t.Helper()
		if got := webWorkspaceRoot(path); got != want {
			t.Fatalf("root(%q) = %q; want %q", path, got, want)
		}
	}
	check(sub, sub)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	git("init")
	git("-c", "user.name=Test Fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "fixture")
	check(sub, dir)
	git("switch", "-c", "second")
	check(sub, dir)
	// A linked worktree has a .git file rather than a .git directory.
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree = filepath.Join(tree, "linked")
	git("worktree", "add", "--detach", tree)
	check(tree, tree)
}
