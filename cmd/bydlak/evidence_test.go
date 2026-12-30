package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/gateway"
)

func TestEvidenceTerminalAndJSON(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		if _, e := evidenceGit(context.Background(), dir, args...); e != nil {
			t.Fatal(e)
		}
	}
	check := func(want string, args ...string) checkEvidence {
		t.Helper()
		var buf bytes.Buffer
		e := runEvidence(dir, append([]string{"--json"}, args...), &buf, io.Discard)
		if (e == nil) != (want == "passed") {
			t.Fatal(e)
		}
		var r checkEvidence
		if e = json.Unmarshal(buf.Bytes(), &r); e != nil || r.Status != want {
			t.Fatalf("%s: %v", buf.String(), e)
		}
		buf.Reset()
		e = runEvidence(dir, nil, &buf, io.Discard)
		expected := fmt.Sprintf("Check: %s\nTree: %s\nCommand: %q\nReason: %s\n", want, r.Tree, r.Command, r.Reason)
		if buf.String() != expected || (e == nil) != (want == "passed") {
			t.Fatalf("terminal: %s; expected %s", buf.String(), expected)
		}
		return r
	}
	write := func(s string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(dir, "source"), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	check("not checked")
	write("abc")
	first := check("passed", "--", "sh", "-c", "test \"$(cat source)\" = abc")
	write("abd")
	if r := check("not checked"); r.Tree == first.Tree || !strings.Contains(r.Reason, "changed") {
		t.Fatal(r)
	}
	check("failed", "--", "sh", "-c", "exit 2")
	check("blocked", "--", "bydlak-nonexistent-fixture-cmd")
	check("not checked", "--", "sh", "-c", "echo different >source")
	if _, e := evidenceGit(context.Background(), dir, "add", "source"); e != nil {
		t.Fatal(e)
	}
	check("passed", "--", "true")
	write("changed again")
	check("not checked")
}

type checkTools struct{ fake.Tools }

func (checkTools) Schemas() []core.ToolSchema {
	return append(fake.Tools{}.Schemas(), core.ToolSchema{Name: "bash"})
}

func TestAnsweredTurnCapturesCheck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		if _, err := evidenceGit(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	capture := completionCapture(`["test","-f","source"]`, dir)
	eng := engine.New(fake.Provider{}, checkTools{}, fake.NewStore(), fake.NewClock(), engine.Config{CompletionEvidence: func(ctx context.Context, s core.CompletionScope) *core.CheckEvidence { return capture(ctx, dir, s) }})
	conv, err := eng.StartSession(ctx, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"failed", "passed"} {
		if want == "passed" {
			if err := os.WriteFile(filepath.Join(dir, "source"), []byte("ok"), 0600); err != nil {
				t.Fatal(err)
			}
			if r := readCheckEvidence(ctx, dir); r.Status != "not checked" {
				t.Fatal(r)
			}
		}
		conv.Send(core.PromptIntent{Text: "hello"})
		done, err := engine.Drive(ctx, conv, nil)
		if err != nil || done.Check == nil || done.Check.Status != want || done.Check.Tree == "" || readCheckEvidence(ctx, dir).Tree != done.Check.Tree {
			t.Fatalf("completion: %+v %v", done, err)
		}
	}
}

func TestWebCheckEvidenceCurrentWorktree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	main := filepath.Join(dir, "main")
	worktree := filepath.Join(dir, "linked")
	if err := os.Mkdir(main, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := evidenceGit(context.Background(), dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(string(out), "\n")
	}
	git(main, "init", "-q")
	git(main, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base")
	git(main, "worktree", "add", "--detach", worktree)
	if _, err := recordCheckEvidence(context.Background(), main, []string{"true"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	s := &gateway.Server{Root: worktree, CheckEvidence: webCheckEvidence(worktree)}
	h := s.Handler()
	get := func(h http.Handler) checkEvidence {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/evidence?path="+main, nil))
		var r checkEvidence
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != 200 {
			t.Fatalf("evidence: status=%d body=%s err=%v", w.Code, w.Body, err)
		}
		return r
	}
	loc := filepath.Join(git(worktree, "rev-parse", "--absolute-git-dir"), "bydlak-check-v1.json")
	if r := get(h); r.Status != "not checked" || r.Tree == "" || r.Reason != "" {
		t.Fatalf("linked worktree borrowed main's evidence: %+v", r)
	}
	if _, err := os.Stat(loc); !os.IsNotExist(err) {
		t.Fatalf("read created evidence record or stat failed: %v", err)
	}
	for _, fixture := range []struct{ status, command string }{
		{"failed", "false"}, {"blocked", "bydlak-nonexistent-fixture-cmd"}, {"passed", "true"},
	} {
		r, err := recordCheckEvidence(context.Background(), worktree, []string{fixture.command}, io.Discard)
		if err != nil || r.Status != fixture.status {
			t.Fatalf("record: %+v %v", r, err)
		}
		current := get(h)
		if current.Status != r.Status || current.Tree != r.Tree || current.Reason != r.Reason || len(current.Command) != 1 || current.Command[0] != fixture.command {
			t.Fatalf("browser result %+v differs from CLI %+v", current, r)
		}
	}
	// If GET reruns the recorded argv this sentinel appears even on an unchanged tree.
	sentinel := filepath.Join(dir, "ran")
	r, err := recordCheckEvidence(context.Background(), worktree, []string{"sh", "-c", "touch \"$1\"", "sh", sentinel}, io.Discard)
	if err != nil || r.Status != "passed" {
		t.Fatalf("record: %+v %v", r, err)
	}
	if err := os.Remove(sentinel); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(loc)
	if err != nil {
		t.Fatal(err)
	}
	if current := get(h); current.Status != "passed" || current.Tree != r.Tree {
		t.Fatalf("unexpected current evidence: %+v", current)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("read reran recorded command or stat failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(worktree, "edit"), []byte("new patch"), 0600); err != nil {
		t.Fatal(err)
	}
	if stale := get(h); stale.Status != "not checked" || stale.Tree == r.Tree || stale.Reason != "tree changed since check" || len(stale.Command) != 0 {
		t.Fatalf("stale evidence: %+v", stale)
	}
	if after, err := os.ReadFile(loc); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("read changed stored evidence: %v", err)
	}
	nonGit := (&gateway.Server{CheckEvidence: webCheckEvidence(dir)}).Handler()
	if r := get(nonGit); r.Status != "blocked" || r.Reason == "" {
		t.Fatalf("non-Git workspace: %+v", r)
	}
}
