package main

import (
	"context"
	"github.com/bydlak-ai/bydlak/internal/core"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTargetedCompletion(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	ctx := context.Background()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		if _, err := evidenceGit(ctx, root, args...); err != nil {
			t.Fatal(err)
		}
	}
	for name, src := range map[string]string{"go.mod": "module example.test/target\n\ngo 1.22\n", "x.go": "package target\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := core.CompletionScope{Paths: []string{"x.go", "x.go"}, AllowCommand: func(string) bool { return false }}
	capture := completionCapture("", root)
	if r := capture(ctx, root, s); r.Status != "blocked" || !strings.Contains(r.Reason, "permission") && !strings.Contains(r.Reason, "allowed") {
		t.Fatal(r)
	}
	s.AllowCommand = func(string) bool { return true }
	if r := completionCapture("", t.TempDir())(ctx, root, s); r.Status != "blocked" {
		t.Fatal(r)
	}
	for _, path := range []string{"../outside.go", "go.mod", "missing.go"} {
		if cmd := targetedGoCheck(root, []string{path}); cmd != nil {
			t.Fatal(cmd)
		}
	}
	r := capture(ctx, root, s)
	if r.Status != "passed" || strings.Join(r.Command, " ") != "go test -count=1 -timeout=60s ." || r.Tree == "" {
		t.Fatal(r)
	}
	if err := os.WriteFile(filepath.Join(root, "x.go"), []byte("bad syntax"), 0600); err != nil {
		t.Fatal(err)
	}
	if stale := readCheckEvidence(ctx, root); stale.Status != "not checked" || stale.Tree == r.Tree {
		t.Fatal(stale)
	}
	if bad := capture(ctx, root, s); bad.Status != "failed" {
		t.Fatal(bad)
	}
	timed, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if r := completionCapture(`["sleep","10"]`, root)(timed, root, s); r.Status != "blocked" || !strings.Contains(r.Reason, "deadline") {
		t.Fatal(r)
	}
}
