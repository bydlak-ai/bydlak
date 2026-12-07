package plan

import (
	"fmt"
	"strings"
)

type MissionCriterion struct {
	ID, Verifier, Subject string
	Requires              []string
	Optional              bool
	Blocker, WaitFor      string
	Create                *MissionFileCreate `json:",omitempty"`
	Publish               *MissionRefUpdate  `json:",omitempty"`
}

type MissionEvidence struct {
	Criterion, Verifier, Subject string
	Revision                     uint64
	Passed                       bool
	Receipt                      string `json:",omitempty"`
}

type MissionWorkState string

const (
	MissionWorkQueued     MissionWorkState = "queued"
	MissionWorkRunning    MissionWorkState = "running"
	MissionWorkWaiting    MissionWorkState = "waiting"
	MissionWorkUnresolved MissionWorkState = "unresolved"
)

type MissionWork struct {
	ID, Criterion string
	State         MissionWorkState
	WaitFor       string
	Drafted       *MissionFileCreate `json:",omitempty"`
}

type MissionSnapshot struct {
	Accepted, Stopped bool
	Revision          uint64
	Criteria          []MissionCriterion
	Evidence          []MissionEvidence // ordered oldest to newest
	Work              *MissionWork
	Limit             string
}

type MissionState string
type MissionAction string

const (
	MissionInactive   MissionState = "inactive"
	MissionQueued     MissionState = "queued"
	MissionRunning    MissionState = "running"
	MissionWaiting    MissionState = "waiting"
	MissionRecovering MissionState = "recovering"
	MissionBlocked    MissionState = "blocked"
	MissionStopped    MissionState = "stopped"
	MissionComplete   MissionState = "complete"
	MissionFailed     MissionState = "failed"

	MissionDispatch MissionAction = "dispatch"
	MissionInspect  MissionAction = "inspect"
)

type MissionDecision struct {
	State     MissionState
	Action    MissionAction
	Criterion string
	WorkID    string
	Reason    string
	Detail    string
}

// ReconcileMission selects an action from observations; it never executes it.
func ReconcileMission(s MissionSnapshot) MissionDecision {
	if !s.Accepted {
		return MissionDecision{State: MissionInactive, Reason: "not_accepted"}
	}
	if s.Stopped {
		d := MissionDecision{State: MissionStopped, Reason: "operator_stop"}
		if s.Work != nil {
			d.WorkID = s.Work.ID
		}
		return d
	}
	if w := s.Work; w != nil {
		d := MissionDecision{WorkID: w.ID, Criterion: w.Criterion}
		switch w.State {
		case MissionWorkQueued:
			d.State, d.Reason = MissionQueued, "dispatch_exists"
		case MissionWorkRunning:
			d.State, d.Reason = MissionRunning, "worker_live"
		case MissionWorkWaiting:
			if strings.TrimSpace(w.WaitFor) == "" {
				return MissionDecision{State: MissionFailed, WorkID: w.ID, Reason: "invalid_work", Detail: "waiting work has no resumption event"}
			}
			d.State, d.Reason, d.Detail = MissionWaiting, "work_waiting", w.WaitFor
		case MissionWorkUnresolved:
			d.State, d.Action, d.Reason = MissionRecovering, MissionInspect, "effect_unresolved"
		default:
			return MissionDecision{State: MissionFailed, WorkID: w.ID, Reason: "invalid_work", Detail: "unknown work state"}
		}
		return d
	}
	criteria, err := missionCriteria(s)
	if err != nil {
		return MissionDecision{State: MissionFailed, Reason: "invalid_contract", Detail: err.Error()}
	}
	passed := make(map[string]bool)
	for _, e := range s.Evidence {
		c, ok := criteria[e.Criterion]
		if ok && e.Revision == s.Revision && e.Verifier == c.Verifier && e.Subject == c.Subject {
			passed[c.ID] = e.Passed
		}
	}
	needed := make(map[string]bool)
	var require func(string)
	require = func(id string) {
		if needed[id] {
			return
		}
		needed[id] = true
		for _, dep := range criteria[id].Requires {
			require(dep)
		}
	}
	for _, c := range s.Criteria {
		if !c.Optional {
			require(c.ID)
		}
	}
	verified := make(map[string]bool)
	var verify func(string) bool
	verify = func(id string) bool {
		if result, ok := verified[id]; ok {
			return result
		}
		result := passed[id]
		for _, dep := range criteria[id].Requires {
			result = result && verify(dep)
		}
		verified[id] = result
		return result
	}
	complete := true
	for id := range needed {
		if !verify(id) {
			complete = false
			break
		}
	}
	if complete {
		return MissionDecision{State: MissionComplete, Reason: "required_verified"}
	}
	if s.Limit != "" {
		return MissionDecision{State: MissionBlocked, Reason: "limit_exhausted", Detail: s.Limit}
	}
	var wait, block MissionDecision
	for _, c := range s.Criteria {
		if !needed[c.ID] || passed[c.ID] {
			continue
		}
		ready := true
		for _, dep := range c.Requires {
			if !verify(dep) {
				ready = false
				break
			}
		}
		if !ready {
			continue
		}
		switch {
		case c.Blocker != "":
			if block.State == "" {
				block = MissionDecision{State: MissionBlocked, Criterion: c.ID, Reason: "criterion_blocked", Detail: c.Blocker}
			}
		case c.WaitFor != "":
			if wait.State == "" {
				wait = MissionDecision{State: MissionWaiting, Criterion: c.ID, Reason: "criterion_waiting", Detail: c.WaitFor}
			}
		default:
			return MissionDecision{State: MissionQueued, Action: MissionDispatch, Criterion: c.ID, Reason: "criterion_ready"}
		}
	}
	if wait.State != "" {
		return wait
	}
	return block
}

func missionCriteria(s MissionSnapshot) (map[string]MissionCriterion, error) {
	if s.Revision == 0 {
		return nil, fmt.Errorf("missing contract revision")
	}
	criteria := make(map[string]MissionCriterion, len(s.Criteria))
	required := false
	for _, c := range s.Criteria {
		if strings.TrimSpace(c.ID) == "" || strings.TrimSpace(c.Verifier) == "" || strings.TrimSpace(c.Subject) == "" {
			return nil, fmt.Errorf("criterion %q requires an ID, verifier and subject", c.ID)
		}
		if _, ok := criteria[c.ID]; ok {
			return nil, fmt.Errorf("duplicate criterion %q", c.ID)
		}
		criteria[c.ID] = c
		required = required || !c.Optional
	}
	if !required {
		return nil, fmt.Errorf("missing required criterion")
	}
	seen, active := make(map[string]bool), make(map[string]bool)
	var visit func(string) error
	visit = func(id string) error {
		if active[id] {
			return fmt.Errorf("criterion dependency cycle at %q", id)
		}
		if seen[id] {
			return nil
		}
		c, ok := criteria[id]
		if !ok {
			return fmt.Errorf("unknown criterion dependency %q", id)
		}
		active[id] = true
		for _, dep := range c.Requires {
			if err := visit(dep); err != nil {
				return err
			}
		}
		delete(active, id)
		seen[id] = true
		return nil
	}
	for _, c := range s.Criteria {
		if err := visit(c.ID); err != nil {
			return nil, err
		}
	}
	return criteria, nil
}
