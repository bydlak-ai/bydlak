package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/ports"
)

// approvePolicy requires approval for the named tools.
type approvePolicy struct{ gate map[string]bool }

func (p approvePolicy) Requires(call core.ToolCall) (string, bool) {
	if p.gate[call.Name] {
		return "tool " + call.Name + " needs confirmation", true
	}
	return "", false
}

// writeTool is a single non-read-only tool that reports "wrote".
type writeTool struct{}

func (writeTool) Schemas() []core.ToolSchema {
	return []core.ToolSchema{{Name: "write_file", Parameters: json.RawMessage(`{"type":"object"}`), ReadOnly: false}}
}

func (writeTool) Dispatch(ctx context.Context, call core.ToolCall) core.ToolResult {
	return core.ToolResult{CallID: call.ID, Content: "wrote"}
}

// singleToolProvider asks for one named tool, then answers once a result lands.
type singleToolProvider struct{ tool string }

func (singleToolProvider) Name() string                     { return "single" }
func (singleToolProvider) Capabilities() ports.Capabilities { return ports.Capabilities{Tools: true} }

func (p singleToolProvider) Stream(ctx context.Context, req core.LLMRequest) (<-chan core.LLMChunk, error) {
	out := make(chan core.LLMChunk, 4)
	go func() {
		defer close(out)
		for _, m := range req.Messages {
			if m.Role == core.RoleTool {
				out <- core.LLMChunk{ContentDelta: "all done"}
				out <- core.LLMChunk{Done: true, Usage: &core.Usage{TotalTokens: 1}}
				return
			}
		}
		out <- core.LLMChunk{ToolCalls: []core.ToolCall{{ID: "t1", Name: p.tool, Args: json.RawMessage(`{}`)}}}
		out <- core.LLMChunk{Done: true}
	}()
	return out, nil
}

func approvalEngine(t *testing.T) *engine.Engine {
	t.Helper()
	return engine.New(
		singleToolProvider{tool: "write_file"},
		writeTool{},
		fake.NewStore(),
		fake.NewClock(),
		engine.Config{Model: "single", MaxIterations: 10},
		engine.WithApproval(approvePolicy{gate: map[string]bool{"write_file": true}}),
	)
}

// drainUntilApproval reads events until an ApprovalRequest and returns its id.
func drainUntilApproval(t *testing.T, conv *engine.Conversation) core.RequestID {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case env := <-conv.Events():
			if ar, ok := env.Event.(core.ApprovalRequest); ok {
				return ar.RequestID
			}
		case <-timeout:
			t.Fatal("never received an ApprovalRequest")
		}
	}
}

func TestApprovalApprovedProceeds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conv, err := approvalEngine(t).StartSession(ctx, "s-approve")
	if err != nil {
		t.Fatal(err)
	}
	conv.Send(core.PromptIntent{Text: "go"})
	id := drainUntilApproval(t, conv)
	conv.Send(core.ApprovalResponseIntent{RequestID: id, Approved: true})

	tr := drain(t, conv)
	if tr.finalText != "all done" {
		t.Fatalf("approved turn should complete: %q (%v)", tr.finalText, tr.kinds)
	}
	if len(tr.toolResults) != 1 || tr.toolResults[0] != "wrote" {
		t.Fatalf("tool should have run on approval: %+v", tr.toolResults)
	}
}

func TestApprovalDeniedSkipsTool(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conv, err := approvalEngine(t).StartSession(ctx, "s-deny")
	if err != nil {
		t.Fatal(err)
	}
	conv.Send(core.PromptIntent{Text: "go"})
	id := drainUntilApproval(t, conv)
	conv.Send(core.ApprovalResponseIntent{RequestID: id, Approved: false})

	tr := drain(t, conv)
	if len(tr.toolResults) != 1 || !strings.Contains(tr.toolResults[0], "denied") {
		t.Fatalf("denied call must yield a denial result: %+v", tr.toolResults)
	}
}

// TestApprovalFastReplyNoRace guards the rendezvous-ordering fix: replying the
// instant the ApprovalRequest is seen must never drop the response. Run many
// times under -race to surface any residual ordering window.
func TestApprovalFastReplyNoRace(t *testing.T) {
	for i := 0; i < 50; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		conv, err := approvalEngine(t).StartSession(ctx, core.SessionID("s-fast"))
		if err != nil {
			t.Fatal(err)
		}
		conv.Send(core.PromptIntent{Text: "go"})
		id := drainUntilApproval(t, conv)
		conv.Send(core.ApprovalResponseIntent{RequestID: id, Approved: true})
		tr := drain(t, conv)
		if tr.kinds[len(tr.kinds)-1] != "turn_complete" {
			cancel()
			t.Fatalf("iteration %d: fast reply was dropped (got %v)", i, tr.kinds)
		}
		cancel()
	}
}

func TestInterruptWhileAwaitingApproval(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conv, err := approvalEngine(t).StartSession(ctx, "s-int")
	if err != nil {
		t.Fatal(err)
	}
	conv.Send(core.PromptIntent{Text: "go"})
	drainUntilApproval(t, conv)
	conv.Send(core.InterruptIntent{})

	tr := drain(t, conv)
	if tr.kinds[len(tr.kinds)-1] != "interrupted" {
		t.Fatalf("interrupt while awaiting approval should interrupt the turn: %v", tr.kinds)
	}
}

// humanGatePolicy asks for write_file when the call context declares a human
// approver and denies it otherwise — the shape of the ignore-file gate
// (KTD10). It counts dispatched tool calls through countingWriteTool.
type humanGatePolicy struct{}

func (humanGatePolicy) Requires(call core.ToolCall) (string, bool) {
	return "needs a developer", call.Name == "write_file"
}

func (humanGatePolicy) Decide(ctx context.Context, call core.ToolCall) ports.ApprovalVerdict {
	if call.Name != "write_file" {
		return ports.ApprovalVerdict{}
	}
	if ports.HumanApproverPresent(ctx) {
		return ports.ApprovalVerdict{Decision: ports.ApprovalAsk, Reason: "needs a developer"}
	}
	return ports.ApprovalVerdict{Decision: ports.ApprovalDeny, Reason: "denied: a developer must approve this change"}
}

// countingWriteTool is writeTool that records how often it really ran.
type countingWriteTool struct{ ran *atomic.Int32 }

func (countingWriteTool) Schemas() []core.ToolSchema { return writeTool{}.Schemas() }

func (w countingWriteTool) Dispatch(ctx context.Context, call core.ToolCall) core.ToolResult {
	w.ran.Add(1)
	return writeTool{}.Dispatch(ctx, call)
}

func humanGateEngine(ran *atomic.Int32) *engine.Engine {
	return engine.New(
		singleToolProvider{tool: "write_file"},
		countingWriteTool{ran: ran},
		fake.NewStore(),
		fake.NewClock(),
		engine.Config{Model: "single", MaxIterations: 10},
		engine.WithApproval(humanGatePolicy{}),
	)
}

// drainNoApproval drains a turn and fails on any ApprovalRequest: a policy
// deny must never ask.
func drainNoApproval(t *testing.T, conv *engine.Conversation) transcript {
	t.Helper()
	var tr transcript
	timeout := time.After(3 * time.Second)
	for {
		select {
		case env := <-conv.Events():
			switch e := env.Event.(type) {
			case core.ApprovalRequest:
				t.Fatalf("a denied call must not emit an ApprovalRequest: %+v", e)
			case core.ToolFinished:
				tr.toolResults = append(tr.toolResults, e.Result.Content)
			case core.TurnComplete:
				tr.kinds = append(tr.kinds, "turn_complete")
				tr.finalText = e.FinalResponse
				return tr
			case core.Interrupted, core.ErrorEvent:
				t.Fatalf("turn ended abnormally: %T %+v", e, e)
			}
		case <-timeout:
			t.Fatal("turn never completed (waiting on an approval nobody can give?)")
		}
	}
}

// TestPolicyDenyRecordsResultWithoutAsking covers an undeclared session (a
// scheduler wake, an unattended one-shot, any door that declared nothing):
// the deny lands as an error tool result at once, the tool never runs, and
// the turn continues to its answer.
func TestPolicyDenyRecordsResultWithoutAsking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var ran atomic.Int32
	conv, err := humanGateEngine(&ran).StartSession(ctx, "s-undeclared")
	if err != nil {
		t.Fatal(err)
	}
	conv.Send(core.PromptIntent{Text: "go"})
	tr := drainNoApproval(t, conv)
	if tr.finalText != "all done" {
		t.Fatalf("turn should continue after a deny: %+v", tr)
	}
	if len(tr.toolResults) != 1 || !strings.Contains(tr.toolResults[0], "a developer must approve") {
		t.Fatalf("deny result should carry the policy reason: %+v", tr.toolResults)
	}
	if n := ran.Load(); n != 0 {
		t.Fatalf("denied tool ran %d times", n)
	}
}

// TestPolicyAsksWhenHumanDeclared: the same policy asks once a door declares
// a human approver, and the call runs only after approval.
func TestPolicyAsksWhenHumanDeclared(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var ran atomic.Int32
	conv, err := humanGateEngine(&ran).StartSession(ctx, "s-declared")
	if err != nil {
		t.Fatal(err)
	}
	conv.DeclareHumanApprover()
	conv.Send(core.PromptIntent{Text: "go"})
	id := drainUntilApproval(t, conv)
	if n := ran.Load(); n != 0 {
		t.Fatalf("tool ran before approval (%d)", n)
	}
	conv.Send(core.ApprovalResponseIntent{RequestID: id, Approved: true})
	tr := drain(t, conv)
	if len(tr.toolResults) != 1 || tr.toolResults[0] != "wrote" || ran.Load() != 1 {
		t.Fatalf("approved call should run once: %+v ran=%d", tr.toolResults, ran.Load())
	}
}

// TestNestedSessionDoesNotInheritApprover: a session started inside a context
// that already declares a human (a delegated child starts inside its
// parent's tool call) is still undeclared itself, so it is denied.
func TestNestedSessionDoesNotInheritApprover(t *testing.T) {
	ctx, cancel := context.WithCancel(ports.WithHumanApprover(context.Background(), true))
	defer cancel()
	var ran atomic.Int32
	conv, err := humanGateEngine(&ran).StartSession(ctx, "s-child")
	if err != nil {
		t.Fatal(err)
	}
	conv.Send(core.PromptIntent{Text: "go"})
	tr := drainNoApproval(t, conv)
	if len(tr.toolResults) != 1 || !strings.Contains(tr.toolResults[0], "denied") || ran.Load() != 0 {
		t.Fatalf("child must be denied: %+v ran=%d", tr.toolResults, ran.Load())
	}
}

// TestMissionTurnCannotApprove: a /mission turn runs unattended even on an
// interactive door, so a human-aware policy denies rather than asks.
func TestMissionTurnCannotApprove(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var ran, checks atomic.Int32
	eng := engine.New(
		singleToolProvider{tool: "write_file"},
		countingWriteTool{ran: &ran},
		fake.NewStore(),
		fake.NewClock(),
		engine.Config{Model: "single", MaxIterations: 10, ChatMission: func(context.Context, core.SessionID, int64) (string, string, error) {
			if checks.Add(1) == 1 {
				return "work", "do the work", nil
			}
			return "", "", nil
		}},
		engine.WithApproval(humanGatePolicy{}),
	)
	conv, err := eng.StartSession(ctx, "s-mission")
	if err != nil {
		t.Fatal(err)
	}
	conv.DeclareHumanApprover()
	conv.Send(core.PromptIntent{Text: "/mission #1 go"})
	tr := drainNoApproval(t, conv)
	if len(tr.toolResults) != 1 || !strings.Contains(tr.toolResults[0], "denied") || ran.Load() != 0 {
		t.Fatalf("mission turn must be denied: %+v ran=%d", tr.toolResults, ran.Load())
	}
}
