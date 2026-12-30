package sqlite_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
)

type watchClock struct{ now atomic.Int64 }

func (c *watchClock) Now() time.Time { return time.Unix(0, c.now.Load()) }

func TestOneShotConditionNotifiesWithoutWake(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := &watchClock{}
	clock.now.Store(time.Now().UnixNano())
	id := addOneNode(t, store, plan.Node{Status: plan.StatusPending, Assignee: plan.AssigneeAgent, Goal: "ready once", Once: true, Every: time.Minute, NextDue: clock.Now(), Cond: "ready", Notify: "ready", Origin: "chat"})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var calls, notifications, wakes atomic.Int32
	scheduler := plan.NewScheduler(store, clock, func(context.Context, plan.WakeEvent) error { wakes.Add(1); return nil }, func(context.Context, string) (string, int, string, error) {
		if calls.Add(1) == 1 {
			return "", 1, "", nil
		}
		return "", 0, "", nil
	}, func(_ context.Context, msg, session string, node plan.NodeID) error {
		if msg != "ready" || session != "chat" || node != id {
			t.Errorf("unexpected notification: %q, %q, %d", msg, session, node)
		}
		notifications.Add(1)
		return nil
	}, nil)
	defer scheduler.Close()
	wait := func(status plan.Status, wantCalls int32) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			n, err := store.PlanNode(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if n.Once && n.Status == status && calls.Load() == wantCalls {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("did not reach %s after %d calls (got %d)", status, wantCalls, calls.Load())
	}
	scheduler.Kick()
	wait(plan.StatusPending, 1)
	if notifications.Load() != 0 {
		t.Fatal("false condition notified")
	}
	clock.now.Add(int64(time.Minute))
	scheduler.Kick()
	wait(plan.StatusDone, 2)
	clock.now.Add(int64(time.Hour))
	nodes, err := store.OpenPlanNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mechanical, conditions, agent := plan.Fireable(nodes, clock.Now())
	if len(mechanical)+len(conditions)+len(agent) != 0 || notifications.Load() != 1 || wakes.Load() != 0 {
		t.Fatalf("unexpected repeat or agent wake: notifications=%d wakes=%d", notifications.Load(), wakes.Load())
	}
}
