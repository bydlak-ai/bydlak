package engine_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
)

type lifecycleStream struct {
	fake.Provider
	requests []core.LLMRequest
	frames   [][]core.LLMChunk
}

func (p *lifecycleStream) Stream(_ context.Context, req core.LLMRequest) (<-chan core.LLMChunk, error) {
	i := len(p.requests)
	p.requests = append(p.requests, req)
	if i >= len(p.frames) {
		return nil, io.ErrUnexpectedEOF
	}
	out := make(chan core.LLMChunk, len(p.frames[i]))
	for _, chunk := range p.frames[i] {
		out <- chunk
	}
	close(out)
	return out, nil
}

func TestStreamLifecycleRecovery(t *testing.T) {
	call := core.ToolCall{ID: "effect", Name: "fake_tool"}
	toolChunk := core.LLMChunk{Done: true, ToolCalls: []core.ToolCall{call}}
	answer := core.LLMChunk{Done: true, ContentDelta: "done"}
	partial := core.LLMChunk{ContentDelta: "partial"}
	for _, tc := range []struct {
		name                             string
		frames                           [][]core.LLMChunk
		iterations, requests, dispatches int
		stop                             core.StopReason
		providerTools, canRetryPrompt    bool
	}{
		{name: "incomplete call discarded before retry", frames: [][]core.LLMChunk{{{ToolCalls: []core.ToolCall{call}}}, {answer}}, requests: 2, stop: core.StopAnswered},
		{name: "visible partial answer settles as failure", frames: [][]core.LLMChunk{{partial}}, requests: 1, canRetryPrompt: true},
		{name: "visible tool composition settles as failure", frames: [][]core.LLMChunk{{{ToolProgress: &core.ToolCallProgress{ID: call.ID, Name: call.Name}}}}, requests: 1, canRetryPrompt: true},
		{name: "safe retry of next model step preserves tool result", frames: [][]core.LLMChunk{{toolChunk}, {}, {answer}}, requests: 3, dispatches: 1, stop: core.StopAnswered},
		{name: "partial after dispatch cannot resend prompt", frames: [][]core.LLMChunk{{toolChunk}, {partial}}, requests: 2, dispatches: 1},
		{name: "provider hosted tools cannot replay", frames: [][]core.LLMChunk{{}}, requests: 1, providerTools: true},
		{name: "budget is terminal without another request", frames: [][]core.LLMChunk{{toolChunk}}, iterations: 1, requests: 1, dispatches: 1, stop: core.StopMaxSteps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			st := fake.NewStore()
			p := &lifecycleStream{frames: tc.frames}
			e := engine.New(p, fake.Tools{}, st, fake.NewClock(), engine.Config{Model: "fake", MaxIterations: tc.iterations, Retry: fastRetry(2)})
			c, err := e.StartSession(ctx, "stream-lifecycle")
			if err != nil {
				t.Fatal(err)
			}
			if tc.providerTools {
				c.Send(core.SetWebSearchIntent{Enabled: true})
			}
			c.Send(core.PromptIntent{Text: "start"})
			starts := 0
			var terminal core.KernelEvent
			for env := range c.Events() {
				switch env.Event.(type) {
				case core.ToolStarted:
					starts++
				case core.ErrorEvent, core.TurnComplete:
					terminal = env.Event
				}
				if terminal != nil {
					break
				}
			}
			cancel()
			<-c.Done()
			if starts != tc.dispatches || len(p.requests) != tc.requests {
				t.Fatalf("tool starts=%d requests=%d; want %d/%d", starts, len(p.requests), tc.dispatches, tc.requests)
			}
			events, err := st.Events(t.Context(), c.ID())
			if err != nil {
				t.Fatal(err)
			}
			last, ok := events[len(events)-1].Payload.(core.TurnStatePayload)
			if !ok {
				t.Fatalf("missing persisted terminal: %+v", events)
			}
			if tc.stop != "" {
				if done, ok := terminal.(core.TurnComplete); !ok || done.StopReason != tc.stop || last.State != core.TurnCompleteState || last.Reason != string(tc.stop) {
					t.Fatalf("terminal=%+v durable=%+v; want %s", terminal, last, tc.stop)
				}
			} else if failed, ok := terminal.(core.ErrorEvent); !ok || failed.Retryable != tc.canRetryPrompt || !strings.Contains(failed.Err, io.ErrUnexpectedEOF.Error()) || last.State != core.TurnError || last.Reason != "provider" {
				t.Fatalf("unexpected failure: terminal=%+v durable=%+v", terminal, last)
			}
			if tc.requests == 3 {
				for _, req := range p.requests[1:] {
					if m := req.Messages[len(req.Messages)-1]; m.Role != core.RoleTool || m.ToolCallID != call.ID {
						t.Fatalf("missing prior result: %+v", req.Messages)
					}
				}
			}
		})
	}
}
