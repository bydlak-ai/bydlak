//go:build codeintel

package codeintel

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/settings"
)

// realEngine starts a supervisor on a fresh git fixture with the embedded
// engine, extracted into a temp dir.
func realEngine(t *testing.T) (*Supervisor, string) {
	t.Helper()
	if ok, reason := Available(); !ok {
		t.Fatalf("engine unavailable in a codeintel build: %s", reason)
	}
	t.Setenv(EngineDirEnv, t.TempDir())
	top, _ := gitRepo(t, "repo")
	if git, err := exec.LookPath("git"); err == nil {
		_ = exec.Command(git, "init", "-q", top).Run()
	}
	s := New(Options{
		Root:        top,
		CacheDir:    filepath.Join(t.TempDir(), "cache"),
		backoffMin:  50 * time.Millisecond,
		backoffMax:  200 * time.Millisecond,
		statusEvery: 50 * time.Millisecond,
		stopGrace:   time.Second,
	})
	s.Start()
	t.Cleanup(s.Close)
	return s, top
}

func TestRealEngineReadyAndCall(t *testing.T) {
	s, top := realEngine(t)
	st := waitPhase(t, s, PhaseReady, 30*time.Second)
	b, _ := EngineBlob()
	if st.Root != top || st.EngineVersion != b.Version {
		t.Fatalf("ready state %+v; want root %s, version %s", st, top, b.Version)
	}
	text, isErr, err := s.Call(context.Background(), "search_code", map[string]string{"query": "main"})
	if err != nil || isErr || text == "" {
		t.Fatalf("search_code = %q, %v, %v", text, isErr, err)
	}
	if err := s.Changed(context.Background(), nil, true); err != nil {
		t.Fatalf("Changed: %v", err)
	}
}

// Covers AE6 with the real engine.
func TestRealEngineRestartsAfterKill(t *testing.T) {
	s, _ := realEngine(t)
	waitPhase(t, s, PhaseReady, 30*time.Second)
	pid := s.testPID()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	for s.State().Phase == PhaseReady && s.testPID() == pid && time.Since(began) < 2*time.Second {
		time.Sleep(time.Millisecond)
	}
	// With a warm cache the new engine can be ready again before this loop
	// looks, so a new pid with the crash counted is as good as degraded.
	if st := s.State(); st.Crashes != 1 || (s.testPID() == pid && st.Phase != PhaseDegraded && st.Phase != PhaseStarting) {
		t.Fatalf("after SIGKILL state %+v; want degraded or restarted with one crash", st)
	}
	waitPhase(t, s, PhaseReady, 30*time.Second)
	if s.testPID() == pid {
		t.Fatal("engine was not restarted")
	}
	waitGone(t, pid, "killed engine")
}

// Closing the engine's stdin, as an exec-in-place restart does, makes the real
// engine exit and leaves no orphan.
func TestRealEngineExitsOnStdinEOF(t *testing.T) {
	s, _ := realEngine(t)
	waitPhase(t, s, PhaseReady, 30*time.Second)
	s.mu.Lock()
	p := s.proc
	s.mu.Unlock()
	_ = p.stdin.Close()
	select {
	case <-p.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("engine did not exit on stdin EOF")
	}
	if p.err != nil {
		t.Fatalf("engine exit on stdin EOF: %v", p.err)
	}
	waitGone(t, p.pid, "engine")
	waitGone(t, -p.pid, "engine process group")
}

func TestRealEngineCloseStopsProcessGroup(t *testing.T) {
	s, _ := realEngine(t)
	waitPhase(t, s, PhaseReady, 30*time.Second)
	pid := s.testPID()
	s.Close()
	waitGone(t, pid, "engine")
	waitGone(t, -pid, "engine process group")
	if _, _, err := s.Call(context.Background(), "search_code", map[string]string{"query": "x"}); !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("Call after Close = %v", err)
	}
}

func TestRealEngineForWorkspace(t *testing.T) {
	t.Setenv(EngineDirEnv, t.TempDir())
	// Keep the default index cache directory out of the real user cache.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	_, sub := gitRepo(t, "repo")
	s := ForWorkspace(sub, settings.CodeIntel{}, nil)
	defer s.Close()
	waitPhase(t, s, PhaseReady, 30*time.Second)
	off := ForWorkspace(sub, settings.CodeIntel{Enabled: ptr(false)}, nil)
	defer off.Close()
	if st := off.State(); st.Phase != PhaseOff || st.Reason != ReasonDisabled {
		t.Fatalf("global off state %+v", st)
	}
}
