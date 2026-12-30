package codingspec

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/tool"
)

func TestUndoDirtyWorktree(t *testing.T) {
	for _, scenario := range []string{"apply", "human edit", "human stage", "symlink", "hard link", "stale token", "missing journal"} {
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
			call := func(spec tool.Spec, args any) (string, error) {
				t.Helper()
				b, err := json.Marshal(args)
				if err != nil {
					t.Fatal(err)
				}
				r, err := spec.Invoke(ctx, b)
				return r.Content, err
			}
			invoke := func(spec tool.Spec, args any) string {
				t.Helper()
				s, err := call(spec, args)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			indexBytes := func() string {
				t.Helper()
				b, err := os.ReadFile(filepath.Join(root, ".git", "index"))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			gitState := func() [4]string {
				t.Helper()
				return [4]string{
					git("rev-parse", "HEAD"),
					git("--no-optional-locks", "diff", "--cached", "--binary"),
					git("--no-optional-locks", "diff", "--binary"),
					git("ls-files", "--others", "--exclude-standard", "-z"),
				}
			}
			git("init", "-q")
			put("tracked", "base")
			git("add", "tracked")
			git("commit", "-qm", "base")
			put("tracked", "staged")
			git("add", "tracked")
			put("tracked", "unstaged")
			put("untracked", "before")
			put("other", "unrelated")
			base := gitState()
			index := indexBytes()
			invoke(editSpec(root, ledger, cp), EditArgs{Path: "tracked", Edits: []Edit{{OldText: "unstaged", NewText: "agent"}}})
			write := writeSpec(root, ledger, cp)
			invoke(write, WriteArgs{Path: "untracked", Content: "one"})
			invoke(write, WriteArgs{Path: "untracked", Content: "two"})
			created := "a [new]\nfile"
			invoke(write, WriteArgs{Path: created, Content: "created"})
			undo := undoSpec(cp)
			preview := invoke(undo, UndoArgs{})
			plan, token, ok := strings.Cut(preview, "Apply token: ")
			trackedPath := tool.ResourceKey(filepath.Join(root, "tracked"))
			wantPlan := fmt.Sprintf("remove created file %q\nrestore previous bytes %q\nrestore previous bytes %q\n",
				tool.ResourceKey(filepath.Join(root, created)), trackedPath, tool.ResourceKey(filepath.Join(root, "untracked")))
			if !ok || token == "" || plan != wantPlan {
				t.Fatalf("unexpected preview:\n%s", preview)
			}
			check("tracked", "agent")
			check(created, "created")
			check("untracked", "two")
			if indexBytes() != index {
				t.Fatal("index changed before apply")
			}
			failure := "CONFLICT"
			tracked, untracked := "agent", "two"
			switch scenario {
			case "human edit":
				tracked = "human"
				put("tracked", tracked)
			case "human stage":
				git("add", "tracked")
				index = indexBytes()
			case "symlink":
				p := filepath.Join(root, "tracked")
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "other"), p); err != nil {
					t.Fatal(err)
				}
				tracked = "unrelated"
			case "hard link":
				if err := os.Link(filepath.Join(root, "tracked"), filepath.Join(root, "human-link")); err != nil {
					t.Fatal(err)
				}
			case "stale token":
				untracked = "three"
				invoke(write, WriteArgs{Path: "untracked", Content: untracked})
				failure = "stale"
			case "missing journal":
				undo = undoSpec(newCheckpointer(root))
				failure = "no attributed"
			}
			beforeApply := gitState()
			if scenario != "apply" && failure == "CONFLICT" {
				blocked, err := call(undo, UndoArgs{})
				wantConflict := strings.Replace(wantPlan, fmt.Sprintf("restore previous bytes %q", trackedPath), fmt.Sprintf("CONFLICT %q", trackedPath), 1)
				if err == nil || !strings.Contains(err.Error(), wantConflict) || strings.Contains(blocked+err.Error(), "Apply token:") {
					t.Errorf("expected a blocked preview with no token and plan %q; got %q (%v)", wantConflict, blocked, err)
				}
			}
			_, err := call(undo, UndoArgs{Apply: token})
			if scenario == "apply" {
				if err != nil {
					t.Fatal(err)
				}
				check("tracked", "unstaged")
				check("untracked", "before")
				if _, err := os.Lstat(filepath.Join(root, created)); !os.IsNotExist(err) {
					t.Fatal("created file not removed", err)
				}
				if got := gitState(); got != base {
					t.Fatalf("undo did not restore original git state: got %q, want %q", got, base)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), failure) {
					t.Errorf("expected %q: %v", failure, err)
				}
				if scenario == "hard link" {
					check("human-link", "agent")
				}
				check("tracked", tracked)
				check("untracked", untracked)
				check(created, "created")
				if got := gitState(); got != beforeApply {
					t.Fatalf("blocked undo changed git state: got %q, want %q", got, beforeApply)
				}
			}
			check("other", "unrelated")
			if indexBytes() != index {
				t.Fatal("undo changed index bytes")
			}
		})
	}
}
