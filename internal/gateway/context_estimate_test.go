package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
)

func TestSessionReplayProjectedContextAfterCompaction(t *testing.T) {
	ctx := t.Context()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "replay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	clock := fake.NewClock()
	eng := engine.New(fake.Provider{}, fake.Tools{}, store, clock, engine.Config{Model: "fake", SystemPrompt: "project system prompt"})
	s := &Server{Store: store, Engine: eng}
	const id core.SessionID = "compact-replay"
	if err := store.CreateSession(ctx, core.Session{ID: id, Model: "fixture-model"}); err != nil {
		t.Fatal(err)
	}
	appendEvent := func(ev *core.Event) {
		t.Helper()
		if err := store.AppendEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	appendEvent(core.NewMessageEvent(id, core.Message{Role: core.RoleUser, Content: strings.Repeat("historical input ", 200)}, clock.Now()))
	appendEvent(core.NewUsageEvent(id, core.Usage{TotalTokens: 9999}, clock.Now()))
	get := func() (int, int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/sessions/compact-replay/events", nil)
		r.SetPathValue("id", string(id))
		w := httptest.NewRecorder()
		s.handleSessionEvents(w, r)
		var reply struct {
			Events  []json.RawMessage `json:"events"`
			Session struct {
				Model  string `json:"model"`
				Tokens *int   `json:"projected_context_tokens"`
			} `json:"session"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || reply.Session.Model != "fixture-model" || reply.Session.Tokens == nil {
			t.Fatalf("unexpected replay: status %d, %s", w.Code, w.Body)
		}
		return *reply.Session.Tokens, len(reply.Events)
	}
	before, beforeRows := get()
	appendEvent(core.NewCompressionEvent(id, "folded summary", 0, 0, clock.Now()))
	after, afterRows := get()
	if after <= 0 || before <= after || beforeRows != 1 || afterRows != beforeRows {
		t.Fatalf("replay context %d -> %d, visible transcript rows %d -> %d", before, after, beforeRows, afterRows)
	}
}
