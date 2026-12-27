package codeintel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInitialEvidenceFiltersAndValidates(t *testing.T) {
	f := newAssistFixture(t, AssistOptions{})
	files := []string{"secret/s.go", "b.go", "c.go", "d.go"}
	f.fb.reply["search_code"] = searchReply(files...)
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.root, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".agentignore", "secret/\n")
	write(".gitignore", "b.go\n")
	for i, path := range files {
		if path != "c.go" {
			write(path, strings.Repeat("\n", 9)+"func body"+itoa(i+1)+"() {\n\n}\n")
		}
	}
	lookup := InitialEvidence(f.fb, f.sessions, AssistOptions{Root: f.root, Enabled: f.on.Load})
	ctx := t.Context()
	f.on.Store(false)
	if lookup(ctx, "s", "fix parser") != "" || f.engineCalls() != 0 {
		t.Fatal("disabled lookup")
	}
	f.on.Store(true)
	got := lookup(ctx, "s", "fix parser")
	if !strings.Contains(got, "d.go:10-12") || !strings.Contains(got, "func body4()") || !strings.Contains(got, "search_code") || len(got) > AssistBudget*4 {
		t.Fatalf("unexpected evidence: %q", got)
	}
	for _, p := range files[:3] {
		if strings.Contains(got, p) {
			t.Fatalf("leaked %s: %s", p, got)
		}
	}
	if lookup(ctx, "s", "fix parser") != "" {
		t.Fatal("repeated hit")
	}
	if lookup(ctx, "other", "fix parser") == "" {
		t.Fatal("cross-session suppression")
	}
	before := f.engineCalls()
	f.fb.setPhase(PhaseFailed, "")
	if lookup(ctx, "x", "fix parser") != "" || before != f.engineCalls() {
		t.Fatal("unavailable lookup")
	}
}

func TestInitialEvidenceSlowBackend(t *testing.T) {
	f := newAssistFixture(t, AssistOptions{})
	lookup := InitialEvidence(f.fb, f.sessions, AssistOptions{Root: f.root, Timeout: 10 * time.Millisecond})
	f.fb.mu.Lock()
	defer f.fb.mu.Unlock()
	start := time.Now()
	if lookup(t.Context(), "s", "fix parser") != "" || time.Since(start) > time.Second {
		t.Fatal("slow backend held up request")
	}
}
