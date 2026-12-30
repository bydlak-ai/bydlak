package piwire

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/agent"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/plan"
)

type wakeAgentFunc func(context.Context, agent.Task, func(core.Envelope)) (agent.Result, error)

func (f wakeAgentFunc) Run(ctx context.Context, task agent.Task, emit func(core.Envelope)) (agent.Result, error) {
	return f(ctx, task, emit)
}

func TestSelfWakeContinuation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls int
		fail  bool
	}{
		{"continued", 2, false}, {"exhausted", 2, true}, {"tool started", 1, true}, {"descendant", 1, true}, {"missing completion", 1, true}, {"length limit", 1, true}, {"step budget", 1, true}, {"explicit stop", 1, true}, {"disconnect", 1, true}, {"cancelled", 1, true}, {"lookup failed", 1, true}, {"changed", 1, true}, {"claimed by wake", 1, true}, {"completed elsewhere", 1, false}, {"claimed elsewhere", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := plan.Node{ID: 7, Goal: "report", Origin: "chat", Status: plan.StatusPending, Assignee: plan.AssigneeAgent}
			w := plan.WakeEvent{Reason: plan.WakeReady, Node: n}
			calls := 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var deadline time.Time
			run := wakeAgentFunc(func(ctx context.Context, task agent.Task, emit func(core.Envelope)) (agent.Result, error) {
				calls++
				d, ok := ctx.Deadline()
				if !ok || (calls > 1 && d != deadline) {
					t.Fatal("deadline not shared")
				}
				deadline = d
				if task.Owner != "chat" || task.SpawnedBy != core.SpawnedByNode(7) || task.Origin != core.OriginScheduler || (calls == 2 && !strings.Contains(task.Instruction, "previous turn")) {
					t.Fatalf("unexpected task: %+v", task)
				}
				result := agent.Result{ChildSession: "wake"}
				end := core.TurnComplete{FinalResponse: "I will act", StopReason: core.StopAnswered}
				emit(core.Envelope{SessionID: "wake", Event: core.ContextEstimate{}})
				switch tc.name {
				case "continued":
					if calls == 2 {
						n.Status = plan.StatusDone
						emit(core.Envelope{Event: core.ToolFinished{}})
					}
				case "tool started":
					emit(core.Envelope{Event: core.ToolStarted{}})
				case "descendant":
					emit(core.Envelope{Depth: 1, Event: core.MessageDelta{}})
				case "missing completion":
					return result, nil
				case "length limit":
					end.StopReason = core.StopLengthLimit
				case "step budget":
					end.StopReason = core.StopMaxSteps
				case "explicit stop":
					emit(core.Envelope{SessionID: "wake", Event: core.Interrupted{}})
					return result, context.Canceled
				case "disconnect":
					return result, errors.New("disconnect")
				case "cancelled":
					cancel()
				case "changed":
					n.UpdatedAt = time.Now()
				case "claimed by wake":
					n.Status, n.Owner = plan.StatusActive, "wake"
				case "claimed elsewhere":
					n.Status, n.Owner = plan.StatusActive, "other"
				case "completed elsewhere":
					n.Status = plan.StatusDone
				}
				emit(core.Envelope{SessionID: "wake", Event: end})
				return result, nil
			})
			err := selfWake(run, func(context.Context, plan.NodeID) (plan.Node, error) {
				if tc.name == "lookup failed" && calls > 0 {
					return plan.Node{}, errors.New("lookup failed")
				}
				return n, nil
			})(ctx, w)
			if (err != nil) != tc.fail || calls != tc.calls {
				t.Fatalf("got %d calls, err=%v; want %d calls, failure=%v", calls, err, tc.calls, tc.fail)
			}
		})
	}
}

func TestWakeTimeoutSupportsLongRuns(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{
		{"", 6 * time.Hour},
		{"10800", 3 * time.Hour},
		{"9223372036854775807", 6 * time.Hour},
	} {
		t.Setenv("BYDLAK_WAKE_TIMEOUT", tc.value)
		if got := wakeTimeout(); got != tc.want {
			t.Fatalf("wake timeout for %q = %s, want %s", tc.value, got, tc.want)
		}
	}
}

func TestSelfWakeReportsItsOwnDeadline(t *testing.T) {
	t.Setenv("BYDLAK_WAKE_TIMEOUT", "1")
	wake := selfWake(wakeAgentFunc(func(ctx context.Context, _ agent.Task, _ func(core.Envelope)) (agent.Result, error) {
		<-ctx.Done()
		return agent.Result{}, ctx.Err()
	}), nil)
	w := plan.WakeEvent{Reason: plan.WakeCondition, Node: plan.Node{ID: 31}}
	err := wake(t.Context(), w)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "scheduled run #31 exceeded its 1s time limit") {
		t.Fatalf("wake returned %v", err)
	}
	parent, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := wake(parent, w); err != context.DeadlineExceeded {
		t.Fatalf("parent deadline mislabeled: %v", err)
	}
}

func TestSelfWakeNonOneShot(t *testing.T) {
	for _, w := range []plan.WakeEvent{{Reason: plan.WakeDue, Node: plan.Node{Every: time.Minute}}, {Reason: plan.WakeCondition}, {Reason: plan.WakeCmdFailed}} {
		calls := 0
		run := wakeAgentFunc(func(context.Context, agent.Task, func(core.Envelope)) (agent.Result, error) {
			calls++
			return agent.Result{}, nil
		})
		err := selfWake(run, nil)(context.Background(), w)
		if err != nil || calls != 1 {
			t.Fatalf("%s: calls=%d err=%v", w.Reason, calls, err)
		}
	}
}
