package codeintel

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The UI's restart on a failed engine resets the crash counter and leaves the
// state at starting at once; the engine then comes back.
func TestRestartNowFromFailed(t *testing.T) {
	f := newFake(t, "crash")
	s := f.start(t, "")
	if st := waitPhase(t, s, PhaseFailed, 10*time.Second); st.Crashes == 0 {
		t.Fatalf("failed without crashes: %+v", st)
	}
	f.setMode(t, "ok")
	st := s.RestartNow()
	if st.Phase != PhaseStarting || st.Crashes != 0 || st.Reason != "" {
		t.Fatalf("after RestartNow: %+v", st)
	}
	if st := waitPhase(t, s, PhaseReady, 5*time.Second); st.Crashes != 0 {
		t.Fatalf("ready with crashes: %+v", st)
	}
}

func TestRestartNowOffIsNoop(t *testing.T) {
	s := Off("", "indexing is off")
	if st := s.RestartNow(); st.Phase != PhaseOff {
		t.Fatalf("off supervisor restarted: %+v", st)
	}
	if _, err := s.Purge(); err != ErrIndexOff {
		t.Fatalf("purge on off: %v", err)
	}
}

func TestPurgeDeletesCacheAndRestarts(t *testing.T) {
	f := newFake(t, "ok")
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	stale := filepath.Join(f.opts.CacheDir, "stale.bin")
	if err := os.MkdirAll(f.opts.CacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := s.testSpawns()
	if _, err := s.Purge(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("cache entry survived purge: %v", err)
	}
	waitPhase(t, s, PhaseReady, 5*time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for s.testSpawns() <= before {
		if time.Now().After(deadline) {
			t.Fatal("engine not restarted after purge")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Search pairs each shown hit with its breakdown, in rank order, and leaves
// out hits the check blocks.
func TestUISearchPairsReasons(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	fb := &fakeBackend{state: State{Phase: PhaseReady, Root: root}, reply: map[string]CallResult{}}
	fb.reply["search_code"] = searchReply("a.go", "secret/s.go", "b.go")
	check := func(display, abs string) error {
		if filepath.Base(filepath.Dir(abs)) == "secret" {
			return os.ErrPermission
		}
		return nil
	}
	out, err := Search(context.Background(), fb, root, check, SearchArgs{Query: "approval gate"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Hits) != 2 || out.Hits[0].Path != "a.go" || out.Hits[1].Path != "b.go" {
		t.Fatalf("hits %+v", out.Hits)
	}
	for _, h := range out.Hits {
		if h.Reason != "semantic" || h.Why["path"] != h.Path || h.Why["dense"] != 0.5 {
			t.Fatalf("hit %+v", h)
		}
	}
	if out.Excluded != 1 || out.State != PhaseIndexing || out.Coverage == nil || *out.Coverage != 40 {
		t.Fatalf("search %+v", out)
	}
}
