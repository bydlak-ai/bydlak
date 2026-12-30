package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/managedskills"
)

func TestSkillsCLI(t *testing.T) {
	home, source, checkout := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{source, checkout} {
		git(dir, "init", "-qb", "chosen")
	}
	git(checkout, "commit", "--allow-empty", "-qm", "fixture")
	linked := filepath.Join(t.TempDir(), "linked")
	git(checkout, "worktree", "add", "--detach", linked)
	workspace := filepath.Join(checkout, "nested")
	must(os.Mkdir(workspace, 0o700))
	doc := filepath.Join(source, "SKILL.md")
	must(os.WriteFile(doc, []byte("first"), 0o600))
	git(source, "add", "SKILL.md")
	git(source, "commit", "-qm", "first")
	first := git(source, "rev-parse", "HEAD")
	git(source, "switch", "-qc", "other")
	must(os.WriteFile(doc, []byte("other"), 0o600))
	git(source, "commit", "-qam", "other")
	other := git(source, "rev-parse", "HEAD")
	must(dispatch([]string{"skills", "install", "--global", "--branch", "other", "demo", source}))
	must(dispatch([]string{"--workspace", workspace, "skills", "install", "--branch", "chosen", "demo", source}))
	agentDir := filepath.Join(home, ".config", "bydlak")
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runSkills(t.Context(), workspace, agentDir, args, &out)
		return out.String(), err
	}
	out, err := run("list")
	must(err)
	for _, token := range []string{"effective", "shadowed", "checkout:", "global", first, other, "LAST CHECK", "LAST UPDATE"} {
		if !strings.Contains(out, token) {
			t.Fatalf("missing %q in %s", token, out)
		}
	}
	var linkedList bytes.Buffer
	must(runSkills(t.Context(), linked, agentDir, []string{"list"}, &linkedList))
	if got := linkedList.String(); !strings.Contains(got, other) || strings.Contains(got, first) || strings.Contains(got, "shadowed") {
		t.Fatalf("linked worktree inherited another checkout's install: %s", got)
	}
	if _, err := run("install", "--global", "--branch", "chosen", "remote", "https://example.invalid/repo"); err == nil {
		t.Fatal("accepted remote source")
	}
	if _, err := run("install", "--branch", "chosen", "demo", source); err == nil {
		t.Fatal("overwrote the existing install")
	}
	store, err := managedskills.OpenPrivate(agentDir, false)
	must(err)
	defer func() { _ = store.Close() }()
	entries, err := store.List(t.Context(), checkoutRootForTest(t, workspace))
	must(err)
	if len(entries) != 2 || entries[0].Revision != first || entries[1].Revision != other {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	_, err = run("pin", "--global", "demo")
	must(err)
	git(source, "switch", "-q", "chosen")
	must(os.WriteFile(doc, []byte("second"), 0o600))
	git(source, "commit", "-qam", "second")
	out, err = run("list")
	must(err)
	if !strings.Contains(out, first) || strings.Contains(out, git(source, "rev-parse", "HEAD")) {
		t.Fatalf("list advanced the checkout revision: %s", out)
	}
	must(store.Startup(t.Context(), entries[0].Scope))
	_, err = run("rollback", "demo")
	must(err)
	entries, err = store.List(t.Context(), entries[0].Scope)
	must(err)
	if entries[0].Revision != first || !entries[0].Pinned || !entries[1].Pinned {
		t.Fatalf("rollback did not restore and pin the checkout: %+v", entries)
	}
	_, err = run("unpin", "demo")
	must(err)
	entries, err = store.List(t.Context(), entries[0].Scope)
	must(err)
	if entries[0].Pinned || !entries[1].Pinned {
		t.Fatalf("unpin affected the wrong scope: %+v", entries)
	}
}

func checkoutRootForTest(t *testing.T, path string) string {
	t.Helper()
	root, err := managedskills.CheckoutRoot(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	return root
}
