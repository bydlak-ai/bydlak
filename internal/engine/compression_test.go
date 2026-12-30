package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/compaction"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/ports"
)

func TestCompressionUsesSwitchedModel(t *testing.T) {
	ctx := t.Context()
	store := fake.NewStore()
	eng := engine.New(chattyProvider{}, fake.Tools{}, store, fake.NewClock(), engine.Config{Model: "large"},
		engine.WithModelContextPolicy(func(_ context.Context, model string) ports.ContextPolicy {
			limit := 10000
			if model == "small" {
				limit = 200
			}
			return compaction.TokenBudget{MaxTokens: limit, KeepTurns: 1}
		}, stubSummarizer{}))
	const id = core.SessionID("s-switch-budget")
	conv, err := eng.StartSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		t.Helper()
		events, err := store.Events(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, ev := range events {
			if _, ok := ev.Payload.(core.CompressionPayload); ok {
				n++
			}
		}
		return n
	}
	var before int
	for range 3 {
		conv.Send(core.PromptIntent{Text: "tell me more"})
		estimates := readTurnEstimates(t, conv)
		before = contextTokens(t, estimates[len(estimates)-1], "large")
	}
	if n := count(); n != 0 {
		t.Fatalf("large model compacted %d times", n)
	}
	conv.Send(core.SetModelIntent{Model: "small"})
	conv.Send(core.PromptIntent{Text: "tell me more"})
	estimates := readTurnEstimates(t, conv)
	if len(estimates) != 3 {
		t.Fatalf("want switch, request, and completion estimates; got %+v", estimates)
	}
	if switched := contextTokens(t, estimates[0], "small"); switched != before {
		t.Fatalf("model switch changed the same input estimate: %d -> %d", before, switched)
	}
	if in, after := contextTokens(t, estimates[1], "small"), contextTokens(t, estimates[2], "small"); in >= after || after >= before {
		t.Fatalf("want compacted request < completion < old context, got %d, %d, %d", in, after, before)
	}
	if n := count(); n != 1 {
		t.Fatalf("small model compacted %d times, want 1", n)
	}
}

func TestManualCompressionPublishesContextDrop(t *testing.T) {
	store := fake.NewStore()
	eng := engine.New(chattyProvider{}, fake.Tools{}, store, fake.NewClock(), engine.Config{Model: "fixture"},
		engine.WithContextPolicy(compaction.TokenBudget{MaxTokens: 10000, KeepTurns: 1}, stubSummarizer{}))
	conv, err := eng.StartSession(t.Context(), "manual-compact")
	if err != nil {
		t.Fatal(err)
	}
	var before int
	for range 3 {
		conv.Send(core.PromptIntent{Text: "more"})
		estimates := readTurnEstimates(t, conv)
		before = contextTokens(t, estimates[len(estimates)-1], "fixture")
	}
	conv.Send(core.CompactIntent{})
	select {
	case env := <-conv.Events():
		estimate, ok := env.Event.(core.ContextEstimate)
		if !ok {
			t.Fatalf("expected context estimate after compaction, got %+v", env)
		}
		if after := contextTokens(t, estimate, "fixture"); after >= before {
			t.Fatalf("manual compaction did not lower context: %d -> %d", before, after)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no context update after manual compaction")
	}
}

func readTurnEstimates(t *testing.T, conv *engine.Conversation) []core.ContextEstimate {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var estimates []core.ContextEstimate
	_, err := engine.Drive(ctx, conv, func(env core.Envelope) {
		if est, ok := env.Event.(core.ContextEstimate); ok {
			estimates = append(estimates, est)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(estimates) == 0 {
		t.Fatal("turn did not emit a context estimate")
	}
	return estimates
}

func contextTokens(t *testing.T, estimate core.ContextEstimate, model string) int {
	t.Helper()
	if estimate.Model != model || estimate.ProjectedContextTokens == nil {
		t.Fatalf("missing context estimate for %q: %+v", model, estimate)
	}
	return *estimate.ProjectedContextTokens
}

// stubSummarizer returns a fixed marker so the test is deterministic.
type stubSummarizer struct{}

func (stubSummarizer) Summarize(ctx context.Context, msgs []core.Message) (string, error) {
	return "SUMMARY", nil
}

// chattyProvider always answers with a long string and no tool calls, so each
// turn grows the conversation until the budget triggers compression.
type chattyProvider struct{}

func (chattyProvider) Name() string                     { return "chatty" }
func (chattyProvider) Capabilities() ports.Capabilities { return ports.Capabilities{} }
func (chattyProvider) Stream(ctx context.Context, req core.LLMRequest) (<-chan core.LLMChunk, error) {
	out := make(chan core.LLMChunk, 2)
	go func() {
		defer close(out)
		out <- core.LLMChunk{ContentDelta: strings.Repeat("token ", 200)}
		out <- core.LLMChunk{Done: true, Usage: &core.Usage{TotalTokens: 10}}
	}()
	return out, nil
}

func TestCompressionFoldsOldTurns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := fake.NewStore()
	eng := engine.New(
		chattyProvider{},
		fake.Tools{},
		store,
		fake.NewClock(),
		engine.Config{Model: "chatty", MaxIterations: 5},
		engine.WithContextPolicy(compaction.TokenBudget{MaxTokens: 200, KeepTurns: 2}, stubSummarizer{}),
	)
	conv, err := eng.StartSession(ctx, "s-compress")
	if err != nil {
		t.Fatal(err)
	}

	// Drive several turns; each adds a long assistant message, eventually
	// crossing the budget so the next turn compresses the oldest turns.
	for i := 0; i < 5; i++ {
		conv.Send(core.PromptIntent{Text: "tell me more"})
		drain(t, conv)
	}

	events, err := store.Events(ctx, "s-compress")
	if err != nil {
		t.Fatal(err)
	}
	var compressions int
	for _, ev := range events {
		if cp, ok := ev.Payload.(core.CompressionPayload); ok {
			compressions++
			if cp.Summary != "SUMMARY" {
				t.Fatalf("summarizer output not used: %q", cp.Summary)
			}
		}
	}
	if compressions == 0 {
		t.Fatal("expected at least one compression event after exceeding the budget")
	}

	// The projection must contain the summary and stay valid (folded spans gone).
	msgs := core.Project(events, "sys")
	foundSummary := false
	for _, m := range msgs {
		if strings.Contains(m.Content, "SUMMARY") {
			foundSummary = true
		}
	}
	if !foundSummary {
		t.Fatal("compressed summary not rendered in the projection")
	}
}
