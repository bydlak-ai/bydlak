package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/ports"
)

// probeProvider calls the "probe" tool once, then answers.
type probeProvider struct{}

func (probeProvider) Name() string                     { return "probe" }
func (probeProvider) Capabilities() ports.Capabilities { return ports.Capabilities{Tools: true} }

func (probeProvider) Stream(_ context.Context, req core.LLMRequest) (<-chan core.LLMChunk, error) {
	out := make(chan core.LLMChunk, 2)
	defer close(out)
	if req.Messages[len(req.Messages)-1].Role == core.RoleTool {
		out <- core.LLMChunk{ContentDelta: "done"}
	} else {
		out <- core.LLMChunk{ToolCalls: []core.ToolCall{{ID: "p1", Name: "probe", Args: json.RawMessage(`{}`)}}}
	}
	out <- core.LLMChunk{Done: true}
	return out, nil
}

type probeTool struct{}

func (probeTool) Schemas() []core.ToolSchema {
	return []core.ToolSchema{{Name: "probe", Parameters: json.RawMessage(`{"type":"object"}`)}}
}

func (probeTool) Dispatch(_ context.Context, call core.ToolCall) core.ToolResult {
	return core.ToolResult{CallID: call.ID, Content: "probed"}
}

// approverPolicy asks when a human can answer and denies otherwise, like the
// ignore-file gate.
type approverPolicy struct{}

func (approverPolicy) Requires(core.ToolCall) (string, bool) { return "probe", true }

func (approverPolicy) Decide(ctx context.Context, _ core.ToolCall) ports.ApprovalVerdict {
	if ports.HumanApproverPresent(ctx) {
		return ports.ApprovalVerdict{Decision: ports.ApprovalAsk, Reason: "probe"}
	}
	return ports.ApprovalVerdict{Decision: ports.ApprovalDeny, Reason: "denied: nobody to ask"}
}

// TestOneShotApproverNeedsTTY: the one-shot door answers approvals from a
// stdin line, so it declares a human approver only when stdin is a terminal.
// Without one the policy denies at once and nothing reads stdin.
func TestOneShotApproverNeedsTTY(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tty   bool
		input string
		want  string
	}{
		{"piped stdin is denied without asking", false, "y\n", "denied: nobody to ask"},
		{"terminal stdin is asked", true, "y\n", "probed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prevTTY, prevStdin := stdinCanApprove, os.Stdin
			t.Cleanup(func() { stdinCanApprove, os.Stdin = prevTTY, prevStdin })
			stdinCanApprove = func() bool { return tc.tty }
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if _, err := w.WriteString(tc.input); err != nil {
				t.Fatal(err)
			}
			_ = w.Close()
			os.Stdin = r

			store := fake.NewStore()
			eng := engine.New(probeProvider{}, probeTool{}, store, fake.NewClock(),
				engine.Config{Model: "probe", MaxIterations: 5}, engine.WithApproval(approverPolicy{}))
			ctx := context.Background()
			if err := oneShot(ctx, eng, nil, piwire.Config{}, "go", "s-oneshot", false, true); err != nil {
				t.Fatal(err)
			}
			events, err := store.Events(ctx, "s-oneshot")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, ev := range events {
				if p, ok := ev.Payload.(core.ToolResultPayload); ok {
					got = append(got, p.Result.Content)
				}
			}
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("tool results %q, want [%q]", got, tc.want)
			}
		})
	}
}
