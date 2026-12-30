package gateway

import (
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
	"path/filepath"
	"testing"
	"time"
)

func TestRestartHistoryInterpretsOnlyUnfinishedLocalRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	const id core.SessionID = "thread"
	if err := st.CreateSession(ctx, core.Session{ID: id}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	user := core.Message{Role: core.RoleUser}
	a := core.TurnRunID("old", "1", id)
	b := core.TurnRunID("old", "2", id)
	fork := core.TurnRunID("old", "3", "parent")
	for _, ev := range []*core.Event{core.NewMessageEvent(id, user, now), core.NewPromptEvent(id, user, fork, now), core.NewPromptEvent(id, user, a, now), core.NewTurnStateEvent(id, core.TurnStatePayload{Run: a, State: core.TurnCompleteState, Reason: "max_steps"}, now), core.NewPromptEvent(id, user, b, now), core.NewTurnStateEvent(id, core.TurnStatePayload{Run: b, State: core.TurnWaitingJob}, now)} {
		if err := st.AppendEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	s := Server{Store: st}
	out, err := s.sessionReplay(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	rows := out["events"].([]replayJSON)
	if len(rows) != 6 || rows[3].State != core.TurnCompleteState || rows[3].Reason != "max_steps" || rows[5].State != core.TurnCrash || rows[5].Reason != "waiting_job" {
		t.Fatalf("unexpected replay: %+v", rows)
	}
	evs, err := st.Events(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	live := replayTurnStates(evs, func(run string) bool { return run == b })
	if live[5].State != core.TurnWaitingJob || len(live) != 2 {
		t.Fatal(live)
	}
}
