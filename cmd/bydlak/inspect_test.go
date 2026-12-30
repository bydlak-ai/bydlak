package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInspectDirtyCheckout(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	t.Setenv("BYDLAK_PROVIDER", "openai")
	for _, key := range []string{"BYDLAK_OPENAI_API_KEY", "OPENAI_API_KEY", "BYDLAK_OPENROUTER_API_KEY"} {
		t.Setenv(key, "")
	}
	t.Setenv("BYDLAK_MCP_CONFIG", "not valid JSON")
	git := func(args ...string) string {
		t.Helper()
		b, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s (%v)", args, b, err)
		}
		return string(b)
	}
	git("init", "-q")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("tracked", "staged")
	git("add", "tracked")
	write("tracked", "unstaged")
	write("loose", "untracked")
	before := git("status", "--porcelain", "-uall")
	if err := dispatch([]string{"inspect", "use a tool"}); err != nil {
		t.Fatal(err)
	}
	if got := git("status", "--porcelain", "-uall"); got != before {
		t.Fatalf("status changed: %q -> %q", before, got)
	}
	if got := git("show", ":tracked"); got != "staged" {
		t.Fatalf("index: %q", got)
	}
	for path, want := range map[string]string{"tracked": "unstaged", "loose": "untracked"} {
		b, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(b) != want {
			t.Fatalf("%s: %q (%v)", path, b, err)
		}
	}
}
