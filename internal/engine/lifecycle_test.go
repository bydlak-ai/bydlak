package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
)

type lifecycleJob struct {
	writeTool
	entered chan struct{}
}

func (j lifecycleJob) Dispatch(ctx context.Context, call core.ToolCall) core.ToolResult {
	close(j.entered)
	<-ctx.Done()
	return core.ToolResult{CallID: call.ID, IsError: true}
}

func TestLifecycleWaitAndExplicitStop(t *testing.T) {
	st := fake.NewStore()
	job := lifecycleJob{entered: make(chan struct{})}
	e := engine.New(singleToolProvider{tool: "await"}, job, st, fake.NewClock(), engine.Config{}, engine.WithApproval(approvePolicy{gate: map[string]bool{"await": true}}))
	c, err := e.StartSession(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	c.Send(core.PromptIntent{Text: "go"})
	req := drainUntilApproval(t, c)
	latest := func() core.EventPayload {
		t.Helper()
		evs, err := st.Events(t.Context(), c.ID())
		if err != nil {
			t.Fatal(err)
		}
		return evs[len(evs)-1].Payload
	}
	input := latest().(core.TurnStatePayload)
	if input.State != core.TurnWaitingInput || !e.OwnsRun(input.Run) {
		t.Fatal(input)
	}
	c.Send(core.ApprovalResponseIntent{RequestID: req, Approved: true})
	select {
	case <-job.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("await did not start")
	}
	jobState := latest().(core.TurnStatePayload)
	if jobState.State != core.TurnWaitingJob || jobState.Run != input.Run {
		t.Fatal(jobState)
	}
	c.Send(core.InterruptIntent{})
	if got := awaitTerminal(t, c); got != "interrupted" {
		t.Fatal(got)
	}
	stop := latest().(core.InterruptPayload)
	if stop.Run != input.Run || stop.Reason != "user interrupt" {
		t.Fatal(stop)
	}
}
func TestLifecycleTerminalReasonBeforeDelivery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fail   bool
		state  core.TurnState
		reason string
	}{{"complete", false, core.TurnCompleteState, "answered"}, {"provider error", true, core.TurnError, "provider"}} {
		t.Run(tc.name, func(t *testing.T) {
			st := fake.NewStore()
			e := engine.New(&flakyProvider{failModels: map[string]bool{"x": tc.fail}, permanent: true}, fake.Tools{}, st, fake.NewClock(), engine.Config{Model: "x"})
			runTurn(t, e, "s")
			evs, err := st.Events(t.Context(), "s")
			if err != nil {
				t.Fatal(err)
			}
			p := evs[len(evs)-1].Payload.(core.TurnStatePayload)
			if p.Run != evs[0].Payload.(core.MessagePayload).Run || p.State != tc.state || p.Reason != tc.reason {
				t.Fatal(p)
			}
		})
	}
}
