package sqlite_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/obs"
	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

func TestPlanApprovalQuestion(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	for _, sess := range []core.Session{{ID: "chat", Principal: "one"}, {ID: "worker", Owner: "chat", Principal: "one"}, {ID: "other", Principal: "two"}} {
		if err := s.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	id := addOneNode(t, s, plan.Node{Goal: "evaluate", Origin: "chat", Status: plan.StatusPending, Assignee: plan.AssigneeAgent})
	reg := tool.New()
	if err := plan.RegisterTool(reg, s); err != nil {
		t.Fatal(err)
	}
	request := func(sid string) core.ToolResult {
		return reg.Dispatch(obs.With(ctx, obs.Correlation{SessionID: sid}), core.ToolCall{Name: "plan", Args: []byte(fmt.Sprintf(`{"op":"update","node":%d,"status":"blocked","outcome":"Awaiting budget","approval":"Approve up to $12 for this evaluation?"}`, id))})
	}
	silent := reg.Dispatch(obs.With(ctx, obs.Correlation{SessionID: "worker"}), core.ToolCall{Name: "plan", Args: []byte(fmt.Sprintf(`{"op":"update","node":%d,"status":"blocked","outcome":"Awaiting budget"}`, id))})
	if !silent.IsError {
		t.Fatal("silent blocker accepted")
	}
	if !request("other").IsError {
		t.Fatal("unrelated chat requested approval")
	}
	if res := request("worker"); res.IsError {
		t.Fatal(res.Content)
	}
	if !request("worker").IsError {
		t.Fatal("duplicate accepted")
	}
	n, err := s.PlanNode(ctx, id)
	if err != nil || n.Status != plan.StatusBlocked || !strings.Contains(n.Outcome, "$12") {
		t.Fatal(n, err)
	}
	for i, chat := range []string{"other", "worker", "chat", "chat"} {
		msgs, err := s.ClaimOutboxFor(ctx, "web", "one", []string{chat})
		if err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			if chat != "chat" || len(msgs) != 1 || !strings.Contains(msgs[0].Text, "Approve up to $12") {
				t.Fatal(msgs)
			}
		} else if len(msgs) != 0 {
			t.Fatal("duplicate or misrouted approval", msgs)
		}
	}
}
