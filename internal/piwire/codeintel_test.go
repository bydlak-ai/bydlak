package piwire

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

func TestStartCodeIntelHonoursSettings(t *testing.T) {
	plain := t.TempDir()
	if s := startCodeIntel(plain, nil, nil); s.State().Phase != codeintel.PhaseOff || s.State().Reason != codeintel.ReasonNotGit {
		t.Fatalf("non-git with default settings: %+v", s.State())
	}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	prefs, err := settings.Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	off := false
	v := prefs.Get()
	v.CodeIntel.Enabled = &off
	if err := prefs.Set(v); err != nil {
		t.Fatal(err)
	}
	s := startCodeIntel(repo, prefs, nil)
	defer s.Close()
	if st := s.State(); st.Phase != codeintel.PhaseOff || st.Reason != codeintel.ReasonDisabled {
		t.Fatalf("global switch off: %+v", st)
	}
}

// Assemble gives the host a supervisor for its git workspace without waiting
// on the engine, and Cleanup stops it.
func TestAssembleStartsAndCleanupStopsCodeIntel(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv(codeintel.EngineDirEnv, filepath.Join(home, "engine"))
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	host, err := Assemble(HostConfig{Config: Config{Model: "fake"}, Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if host.CodeIntel == nil {
		host.Cleanup()
		t.Fatal("host has no code intelligence supervisor")
	}
	if ok, _ := codeintel.Available(); !ok {
		if st := host.CodeIntel.State(); st.Phase != codeintel.PhaseOff || st.Reason != codeintel.ReasonNoEngine {
			t.Fatalf("untagged build state %+v", st)
		}
	} else {
		deadline := time.Now().Add(30 * time.Second)
		for host.CodeIntel.State().Phase != codeintel.PhaseReady {
			if time.Now().After(deadline) {
				host.Cleanup()
				t.Fatalf("engine not ready: %+v", host.CodeIntel.State())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	host.Cleanup()
	if st := host.CodeIntel.State(); st.Phase != codeintel.PhaseOff {
		t.Fatalf("state after Cleanup %+v", st)
	}
	if _, _, err := host.CodeIntel.Call(context.Background(), "search_code", map[string]string{"query": "x"}); !errors.Is(err, codeintel.ErrEngineUnavailable) {
		t.Fatalf("Call after Cleanup = %v", err)
	}
}
