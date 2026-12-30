package codingspec

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/tool"
)

type notice struct {
	paths  []string
	rescan bool
}

// recorder is a ChangeNotifier that records each notice; failing makes every
// notice fail, which the tools must ignore.
type recorder struct {
	got     chan notice
	failing bool
}

func newRecorder() *recorder { return &recorder{got: make(chan notice, 16)} }

func (r *recorder) Changed(_ context.Context, paths []string, rescan bool) error {
	r.got <- notice{paths, rescan}
	if r.failing {
		return errors.New("engine down")
	}
	return nil
}

func (r *recorder) next(t *testing.T) notice {
	t.Helper()
	select {
	case n := <-r.got:
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("no change notice")
		return notice{}
	}
}

func (r *recorder) none(t *testing.T) {
	t.Helper()
	select {
	case n := <-r.got:
		t.Fatalf("unexpected notice %+v", n)
	case <-time.After(100 * time.Millisecond):
	}
}

func specNamed(t *testing.T, specs []tool.Spec, name string) tool.Spec {
	t.Helper()
	for _, s := range specs {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no %s spec", name)
	return tool.Spec{}
}

func invoke(t *testing.T, s tool.Spec, args any) (tool.Result, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	return s.Invoke(context.Background(), raw)
}

// Covers F3: write, edit and an undo apply send the changed paths, bash a
// rescan hint; a failed call and an undo preview send nothing.
func TestChangeNotifier(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, b, err)
		}
	}
	rec := newRecorder()
	specs := SpecsWith(root, rec)
	abs := filepath.Join(root, "a.go")

	if _, err := invoke(t, specNamed(t, specs, "write"), WriteArgs{Path: "a.go", Content: "package a\n"}); err != nil {
		t.Fatal(err)
	}
	if n := rec.next(t); !slices.Equal(n.paths, []string{abs}) || n.rescan {
		t.Fatalf("write notice %+v; want [%s]", n, abs)
	}
	if _, err := invoke(t, specNamed(t, specs, "edit"), EditArgs{Path: "a.go", Edits: []Edit{{OldText: "package a", NewText: "package b"}}}); err != nil {
		t.Fatal(err)
	}
	if n := rec.next(t); !slices.Equal(n.paths, []string{abs}) || n.rescan {
		t.Fatalf("edit notice %+v; want [%s]", n, abs)
	}
	if _, err := invoke(t, specNamed(t, specs, "edit"), EditArgs{Path: "a.go", Edits: []Edit{{OldText: "absent", NewText: "x"}}}); err == nil {
		t.Fatal("edit of absent text succeeded")
	}
	rec.none(t)

	if _, err := invoke(t, specNamed(t, specs, "bash"), BashArgs{Command: "true"}); err != nil {
		t.Fatal(err)
	}
	if n := rec.next(t); len(n.paths) != 0 || !n.rescan {
		t.Fatalf("bash notice %+v; want a rescan hint", n)
	}

	undo := specNamed(t, specs, "undo")
	preview, err := invoke(t, undo, UndoArgs{})
	if err != nil {
		t.Fatal(err)
	}
	rec.none(t)
	m := regexp.MustCompile(`Apply token: (\S+)`).FindStringSubmatch(preview.Content)
	if m == nil {
		t.Fatalf("no apply token in %q", preview.Content)
	}
	if _, err := invoke(t, undo, UndoArgs{Apply: m[1]}); err != nil {
		t.Fatal(err)
	}
	if n := rec.next(t); !slices.Equal(n.paths, []string{tool.ResourceKey(abs)}) || n.rescan {
		t.Fatalf("undo notice %+v; want [%s]", n, tool.ResourceKey(abs))
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("undo left a.go: %v", err)
	}
}

// A notifier that fails, or a nil one, never fails or blocks the tool.
func TestChangeNotifierFailureIsIgnored(t *testing.T) {
	root := t.TempDir()
	rec := newRecorder()
	rec.failing = true
	if _, err := invoke(t, specNamed(t, SpecsWith(root, rec), "write"), WriteArgs{Path: "x.txt", Content: "x"}); err != nil {
		t.Fatalf("write with a failing notifier: %v", err)
	}
	rec.next(t)
	if _, err := invoke(t, specNamed(t, SpecsWith(root, nil), "write"), WriteArgs{Path: "y.txt", Content: "y"}); err != nil {
		t.Fatalf("write without a notifier: %v", err)
	}
}

// slowNotifier never answers until released.
type slowNotifier struct{ release chan struct{} }

func (s slowNotifier) Changed(ctx context.Context, _ []string, _ bool) error {
	select {
	case <-s.release:
	case <-ctx.Done():
	}
	return nil
}

// A hung engine delays a tool by at most notifyWait.
func TestChangeNotifierDoesNotBlock(t *testing.T) {
	n := slowNotifier{release: make(chan struct{})}
	defer close(n.release)
	began := time.Now()
	if _, err := invoke(t, specNamed(t, SpecsWith(t.TempDir(), n), "write"), WriteArgs{Path: "x.txt", Content: "x"}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(began); d > notifyWait+500*time.Millisecond {
		t.Fatalf("write took %v with a hung notifier", d)
	}
}
