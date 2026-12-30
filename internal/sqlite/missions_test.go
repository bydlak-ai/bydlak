package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/plan"
)

func TestMissionStoreReopenAndFence(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	db := filepath.Join(workspace, "sessions.db")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err = s.CreateSession(ctx, core.Session{ID: "operator", Status: core.SessionActive}); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSession(ctx, core.Session{ID: "child", Owner: "operator", Origin: core.OriginScheduler, Status: core.SessionActive}); err != nil {
		t.Fatal(err)
	}
	c := plan.MissionContract{Goal: "verify", Deadline: time.Now().Add(time.Hour), MaxAttempts: 2, Criteria: []plan.MissionCriterion{{ID: "a", Verifier: "test", Subject: "patch"}}}
	if _, err := s.CreateMission(ctx, workspace, "child", c); err == nil {
		t.Fatal("accepted child as operator")
	}
	if rows, err := s.Missions(ctx, workspace); err != nil || len(rows) != 0 {
		t.Fatalf("legacy sessions unexpectedly activated: %v %v", rows, err)
	}
	m, err := s.CreateMission(ctx, workspace, "operator", c)
	if err != nil {
		t.Fatal(err)
	}
	other, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, store := range []*Store{s, other} {
		wg.Go(func() {
			div := m
			div.Snapshot.Work = &plan.MissionWork{ID: "intent", State: plan.MissionWorkQueued, Criterion: "a"}
			_, err := store.SaveMission(ctx, div, 1)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		} else if !errors.Is(err, plan.ErrMissionConflict) {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("got %d winning dispatches", winners)
	}
	m, err = other.Mission(ctx, workspace, "operator")
	if err != nil || m.Snapshot.Work == nil || m.Generation != 2 {
		t.Fatalf("reopened mission %+v, %v", m, err)
	}
	m.Contract.Goal = "amended"
	m.Snapshot.Revision = 2
	if _, err := other.SaveMission(ctx, m, 1); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM mission_revisions WHERE root=?", m.Root).Scan(&count); err != nil || count != 2 {
		t.Fatalf("revision count %d: %v", count, err)
	}
}
