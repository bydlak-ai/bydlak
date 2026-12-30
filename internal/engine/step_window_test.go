package engine_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
)

func TestStepWindowContinuation(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		window, extensions, toolCalls int
		repeat, fail                  bool
		wantStarts, wantRequests      int
		stop                          core.StopReason
	}{
		{name: "cross normal fifty step boundary", window: 50, extensions: 1, toolCalls: 51, wantStarts: 51, wantRequests: 52, stop: core.StopAnswered},
		{name: "repeated calls do not renew budget", window: 3, extensions: 2, toolCalls: 8, repeat: true, wantStarts: 3, wantRequests: 3, stop: core.StopMaxSteps},
		{name: "failed calls do not renew budget", window: 3, extensions: 2, toolCalls: 8, fail: true, wantStarts: 3, wantRequests: 3, stop: core.StopMaxSteps},
		{name: "productive work still has a ceiling", window: 2, extensions: 2, toolCalls: 8, wantStarts: 6, wantRequests: 6, stop: core.StopMaxSteps},
		{name: "explicit hard budget is unchanged", window: 2, toolCalls: 8, wantStarts: 2, wantRequests: 2, stop: core.StopMaxSteps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			p := &lifecycleStream{}
			for i := range tc.toolCalls {
				arg := i
				if tc.repeat {
					arg = 0
				}
				p.frames = append(p.frames, []core.LLMChunk{{Done: true, ToolCalls: []core.ToolCall{{ID: fmt.Sprintf("step-%d", i), Name: "work", Args: []byte(fmt.Sprintf(`{"item":%d}`, arg))}}}})
			}
			p.frames = append(p.frames, []core.LLMChunk{{Done: true, ContentDelta: "verified"}})
			tools := &stepWindowTools{fail: tc.fail}
			store := fake.NewStore()
			e := engine.New(p, tools, store, fake.NewClock(), engine.Config{Model: "fixture", MaxIterations: tc.window, StepWindowExtensions: tc.extensions})
			c, err := e.StartSession(ctx, "step-window")
			if err != nil {
				t.Fatal(err)
			}
			c.Send(core.PromptIntent{Text: "Finish the requested work"})
			done, err := engine.Drive(ctx, c, nil)
			cancel()
			<-c.Done()
			if err != nil || done.StopReason != tc.stop || tools.calls != tc.wantStarts || len(p.requests) != tc.wantRequests {
				t.Fatalf("stop=%s tools=%d requests=%d error=%v", done.StopReason, tools.calls, len(p.requests), err)
			}
			if tc.stop == core.StopAnswered {
				req := p.requests[tc.window]
				last := req.Messages[len(req.Messages)-1]
				if last.Role != core.RoleTool || last.ToolCallID != fmt.Sprintf("step-%d", tc.window-1) {
					t.Fatalf("previous tool result lost at boundary: %+v", last)
				}
				events, err := store.Events(t.Context(), c.ID())
				if err != nil {
					t.Fatal(err)
				}
				users, results := 0, 0
				for _, ev := range events {
					switch ev.Payload.Kind() {
					case core.EventUserMessage:
						users++
					case core.EventToolResult:
						results++
					default:
						// Only user messages and tool results are counted.
					}
				}
				if users != 1 || results != tc.wantStarts {
					t.Fatalf("durable users=%d tool results=%d", users, results)
				}
			}
		})
	}
}

type stepWindowTools struct {
	calls int
	fail  bool
}

func (s *stepWindowTools) Schemas() []core.ToolSchema { return []core.ToolSchema{{Name: "work"}} }
func (s *stepWindowTools) Dispatch(_ context.Context, c core.ToolCall) core.ToolResult {
	s.calls++
	return core.ToolResult{CallID: c.ID, Content: "recorded", IsError: s.fail}
}
