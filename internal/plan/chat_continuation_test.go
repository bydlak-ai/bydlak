package plan

import (
	"context"
	"testing"
)

type chatPlanFixture []Node

func (f chatPlanFixture) PlanNodesByPlan(context.Context, NodeID) ([]Node, error) { return f, nil }

func TestChatContinuationSkipsWorkAlreadyOwnedOrScheduled(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Node, *Node)
	}{
		{"foreign root", func(root, _ *Node) { root.Origin = "another-chat" }},
		{"completed root", func(root, _ *Node) { root.Status = StatusDone }},
		{"blocked child", func(_, child *Node) { child.Status = StatusBlocked }},
		{"already armed", func(_, child *Node) { child.WakeOnReady = true }},
		{"claimed elsewhere", func(_, child *Node) { child.Status = StatusActive; child.Owner = "worker" }},
		{"human input", func(_, child *Node) { child.Assignee = AssigneeHuman }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := Node{ID: 1, Origin: "chat", Status: StatusPending}
			child := Node{ID: 2, Parent: 1, Origin: "chat", Status: StatusPending, Assignee: AssigneeAgent}
			tc.change(&root, &child)
			if key, _, err := ChatContinuation(t.Context(), chatPlanFixture{root, child}, "chat", 1); key != "" || err != nil {
				t.Fatalf("unexpected handoff %q: %v", key, err)
			}
		})
	}
}
