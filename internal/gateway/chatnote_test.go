package gateway

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
)

func TestReplayDeliveredWebNotices(t *testing.T) {
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	for _, id := range []string{"mine", "other"} {
		if err := st.CreateSession(ctx, core.Session{ID: core.SessionID(id)}); err != nil {
			t.Fatal(err)
		}
		if err := st.Notify(ctx, id, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.ClaimOutboxFor(ctx, viaWeb, core.PrincipalLocal, []string{"mine", "other"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Notify(ctx, "pending", "mine"); err != nil {
		t.Fatal(err)
	}
	s := Server{Store: st}
	out, err := s.sessionReplay(ctx, "mine")
	if err != nil {
		t.Fatal(err)
	}
	rows := out["events"].([]replayJSON)
	if len(rows) != 1 || rows[0].Type != "notice" || rows[0].Text != "mine" {
		t.Fatalf("unexpected replay: %+v", rows)
	}
}

// sessionReplay must emit a chat_note row (this is a Go type switch, NOT
// exhaustive-linted, so a missing case fails silently as "no chat history").
// The chat note must NOT appear as an agent-transcript row.
func TestSessionReplayIncludesChatNote(t *testing.T) {
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	const sid core.SessionID = "s-replay"
	if err := st.CreateSession(ctx, core.Session{ID: sid}); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(0, 0)
	if err := st.AppendEvent(ctx, core.NewMessageEvent(sid, core.Message{Role: core.RoleUser, Content: "agent prompt"}, now)); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendEvent(ctx, core.NewChatNoteEvent(sid, core.Message{Role: core.RoleUser, Content: "side note", Author: "Alice"}, now)); err != nil {
		t.Fatal(err)
	}

	s := &Server{Store: st}
	out, err := s.sessionReplay(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	events, _ := out["events"].([]replayJSON)
	var sawChatNote, sawUser bool
	for _, e := range events {
		switch e.Type {
		case "chat_note":
			sawChatNote = true
			if e.Text != "side note" || e.Author != "Alice" {
				t.Errorf("chat_note row wrong: %+v", e)
			}
		case "user":
			sawUser = true
			if e.Text == "side note" {
				t.Error("chat note leaked into the agent transcript as a user row")
			}
		}
	}
	if !sawChatNote {
		t.Error("sessionReplay did not emit a chat_note row — side chat would vanish on reload")
	}
	if !sawUser {
		t.Error("expected the agent user message to still replay")
	}
}
