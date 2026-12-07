package plan

import (
	"context"
	"fmt"
)

type ChatPlanReader interface {
	PlanNodesByPlan(context.Context, NodeID) ([]Node, error)
}

// ChatContinuation considers only ordinary, unscheduled work owned by the
// chat. Already-armed work remains under the scheduler's control.
func ChatContinuation(ctx context.Context, store ChatPlanReader, owner string, root NodeID) (key, instruction string, err error) {
	nodes, err := store.PlanNodesByPlan(ctx, root)
	if err != nil {
		return "", "", err
	}
	var mission Node
	for _, n := range nodes {
		if n.ID == root {
			mission = n
			break
		}
	}
	if mission.ID == 0 || mission.Parent != 0 || mission.Origin != owner || mission.Armed() || mission.Gated() || (mission.Status != StatusPending && (mission.Status != StatusActive || mission.Owner != owner)) {
		return "", "", nil
	}
	for _, n := range nodes {
		if n.ID != root && n.Status == StatusActive && n.Owner != owner {
			return "", "", nil
		}
	}
	var active, pending Node
	for _, n := range nodes {
		if n.Parent != root || n.Origin != owner || n.Executor() != ExecAgent || n.Armed() || n.Gated() {
			continue
		}
		if n.Status == StatusActive && n.Owner == owner && active.ID == 0 {
			active = n
		}
		if n.Status == StatusPending && n.Owner == "" && pending.ID == 0 && !GatedBySibling(nodes, n) {
			pending = n
		}
	}
	n := active
	if n.ID == 0 {
		n = pending
	}
	if n.ID == 0 {
		return "", "", nil
	}
	instruction = fmt.Sprintf("The operator explicitly requested work on mission #%d. A model answer does not finish the mission. Goal: %s\nContinue node #%d now: %s\nVerification: %s\nUse the existing transcript, approvals, and user constraints. Do not replay completed work or broaden permissions. Verify and record the outcome in the plan; if you cannot proceed, record the concrete blocker. Do not only summarize or promise future work.", root, clipText(mission.Goal, 500), n.ID, clipText(n.Goal, 1000), clipText(n.Check, 500))
	return fmt.Sprintf("%d:%s", n.ID, n.Status), instruction, nil
}
