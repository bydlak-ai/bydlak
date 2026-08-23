package managedskills

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalLifecycle(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	checkout := t.TempDir()
	other := t.TempDir()
	db := filepath.Join(t.TempDir(), "state.db")
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "-C", src}, args...)...)
		out, e := c.CombinedOutput()
		if e != nil {
			t.Fatalf("git %s: %v", out, e)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(path, text string) { must(os.WriteFile(path, []byte(text), 0700)) }
	doc := filepath.Join(src, "SKILL.md")
	commit := func(body string) string {
		write(doc, body)
		git("add", "SKILL.md")
		git("commit", "-qm", "fixture")
		return git("rev-parse", "HEAD")
	}
	git("init", "-qb", "chosen")
	a := commit("first")
	marker := filepath.Join(src, "hook-ran")
	for _, name := range []string{"post-checkout", "post-merge", "reference-transaction"} {
		write(filepath.Join(src, ".git", "hooks", name), "#!/bin/sh\ntouch '"+marker+"'\n")
	}
	loose := filepath.Join(checkout, "unmanaged.md")
	write(loose, "private")
	s, e := Open(db)
	must(e)
	must(s.Startup(ctx, checkout))
	list := func(scope string) []Entry { v, e := s.List(ctx, scope); must(e); return v }
	if len(list(checkout)) != 0 {
		t.Fatal("implicit install")
	}
	for _, scope := range []string{"", checkout, other} {
		must(s.Install(ctx, scope, "demo", src, "chosen"))
	}
	if s.Install(ctx, checkout, "demo", src, "chosen") == nil {
		t.Fatal("duplicate replaced")
	}
	must(s.Pin(ctx, "", "demo", true))
	b := commit("second")
	write(doc, "my uncommitted edits")
	before := list(checkout)
	if len(before) != 2 || before[0].Scope != checkout || before[0].Revision != a {
		t.Fatal(before)
	}
	must(s.Startup(ctx, checkout))
	updated := list(checkout)
	if updated[0].Revision != b || updated[0].Instructions != "second" || updated[1].Revision != a || !updated[1].Pinned || list(other)[0].Revision != a || before[0].Instructions != "first" {
		t.Fatal(updated)
	}
	for path, want := range map[string]string{doc: "my uncommitted edits", loose: "private"} {
		v, e := os.ReadFile(path)
		must(e)
		if string(v) != want {
			t.Fatal(path)
		}
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatal("hook ran", e)
	}
	must(s.Close())
	must(os.Rename(src, src+"-offline"))
	t.Cleanup(func() { _ = os.Rename(src+"-offline", src) })
	s, e = Open(db)
	must(e)
	defer func() { _ = s.Close() }()
	if s.Startup(ctx, checkout) == nil {
		t.Fatal("missing offline diagnostic")
	}
	fallback := list(checkout)[0]
	if fallback.Revision != b || fallback.Instructions != "second" || fallback.Updated != updated[0].Updated || fallback.Checked == updated[0].Checked {
		t.Fatal(fallback)
	}
	must(s.Rollback(ctx, checkout, "demo"))
	must(s.Startup(ctx, checkout))
	rolled := list(checkout)[0]
	if rolled.Revision != a || rolled.Instructions != "first" || !rolled.Pinned {
		t.Fatal(rolled)
	}
}
