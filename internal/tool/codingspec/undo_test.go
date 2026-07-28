package codingspec

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/michalbe/bydlak/internal/tool"
)

func TestUndoDirtyWorktree(t *testing.T) {
	for _, scenario := range []string{"apply", "human edit", "human stage", "symlink", "stale token", "missing journal"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			ctx := context.Background()
			cp := newCheckpointer(root)
			ledger := newReadLedger()
			git := func(args ...string) string {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir = root
				cmd.Env = append(os.Environ(), gitIdentity...)
				b, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %s: %v", args, b, err)
				}
				return string(b)
			}
			put := func(path, s string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, path), []byte(s), 0644); err != nil {
					t.Fatal(err)
				}
			}
			check := func(path, want string) {
				t.Helper()
				got, err := os.ReadFile(filepath.Join(root, path))
				if err != nil || string(got) != want {
					t.Fatalf("%q: got %q (%v), want %q", path, got, err, want)
				}
			}
			invoke := func(spec tool.Spec, args any) string {
				t.Helper()
				b, err := json.Marshal(args)
				if err != nil {
					t.Fatal(err)
				}
				r, err := spec.Invoke(ctx, b)
				if err != nil {
					t.Fatal(err)
				}
				return r.Content
			}
			git("init", "-q")
			put("tracked", "base")
			git("add", "tracked")
			git("commit", "-qm", "base")
			put("tracked", "staged")
			git("add", "tracked")
			put("tracked", "unstaged")
			put("untracked", "before")
			index := git("ls-files", "--stage", "-z")
			invoke(editSpec(root, ledger, cp), EditArgs{Path: "tracked", Edits: []Edit{{OldText: "unstaged", NewText: "agent"}}})
			write := writeSpec(root, ledger, cp)
			invoke(write, WriteArgs{Path: "untracked", Content: "one"})
			invoke(write, WriteArgs{Path: "untracked", Content: "two"})
			created := "a [new]\nfile"
			invoke(write, WriteArgs{Path: created, Content: "created"})
			put("other", "unrelated")
			preview := invoke(undoSpec(cp), UndoArgs{})
			_, token, ok := strings.Cut(preview, "Apply token: ")
			if !ok || token == "" {
				t.Fatal(preview)
			}
			check("tracked", "agent")
			check(created, "created")
			check("untracked", "two")
			failure := "CONFLICT"
			switch scenario {
			case "human edit":
				put("tracked", "human")
			case "human stage":
				git("add", "tracked")
				index = git("ls-files", "--stage", "-z")
			case "symlink":
				p := filepath.Join(root, "tracked")
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "other"), p); err != nil {
					t.Fatal(err)
				}
			case "stale token":
				invoke(write, WriteArgs{Path: "untracked", Content: "three"})
				failure = "stale"
			case "missing journal":
				cp = newCheckpointer(root)
				failure = "no attributed"
			}
			_, err := cp.restore(ctx, UndoArgs{Apply: token})
			if scenario == "apply" {
				if err != nil {
					t.Fatal(err)
				}
				check("tracked", "unstaged")
				check("untracked", "before")
				if _, err := os.Lstat(filepath.Join(root, created)); !os.IsNotExist(err) {
					t.Fatal("created file not removed", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), failure) {
					t.Fatalf("expected %q: %v", failure, err)
				}
				check(created, "created")
				if scenario == "human edit" {
					check("tracked", "human")
				}
			}
			check("other", "unrelated")
			if got := git("ls-files", "--stage", "-z"); got != index {
				t.Fatalf("index changed: %q != %q", got, index)
			}
		})
	}
}
