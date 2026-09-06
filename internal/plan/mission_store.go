package plan

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrMissionConflict = errors.New("mission changed; reload its current generation")

type MissionFileCreate struct {
	Path    string
	Content string
	Draft   string `json:",omitempty"`
}

type MissionContract struct {
	Goal        string
	Conventions []string
	Criteria    []MissionCriterion
	MaxAttempts int
	MaxCalls    int `json:",omitempty"`
	Deadline    time.Time
}

type Mission struct {
	Root       NodeID
	Owner      string
	Workspace  string
	Generation uint64
	Contract   MissionContract
	Snapshot   MissionSnapshot
	Attempts   map[string]int
	Failures   map[string]string
	Calls      int
}

func (c MissionContract) Validate() error {
	if strings.TrimSpace(c.Goal) == "" || c.MaxAttempts < 1 || c.MaxAttempts > 100 || c.Deadline.IsZero() {
		return fmt.Errorf("mission requires a goal, a deadline and 1–100 attempts per criterion")
	}
	if _, err := missionCriteria(MissionSnapshot{Revision: 1, Criteria: c.Criteria}); err != nil {
		return err
	}
	if c.MaxCalls < 0 || c.MaxCalls > 100 {
		return fmt.Errorf("mission call budget must be between 0 and 100")
	}
	for _, criterion := range c.Criteria {
		if criterion.Create != nil && criterion.Create.Draft != "" && c.MaxCalls == 0 {
			return fmt.Errorf("draft criteria require an explicit model call budget")
		}
		if err := validateMissionRef(criterion); err != nil {
			return fmt.Errorf("criterion %q: %w", criterion.ID, err)
		}
		if err := validateMissionFile(criterion); err != nil {
			return fmt.Errorf("criterion %q: %w", criterion.ID, err)
		}
	}
	return nil
}

func (m Mission) Decision(now time.Time) MissionDecision {
	s := m.Snapshot
	s.Criteria = append([]MissionCriterion(nil), m.Contract.Criteria...)
	for i := range s.Criteria {
		c := &s.Criteria[i]
		if reason := m.Failures[c.ID]; c.Blocker == "" && reason != "" {
			c.Blocker = reason
		}
		if c.Blocker == "" && c.Create != nil && c.Create.Draft != "" && m.Calls >= m.Contract.MaxCalls {
			c.Blocker = "model call budget exhausted"
		}
		if c.Blocker == "" && m.Attempts[c.ID] >= m.Contract.MaxAttempts {
			c.Blocker = "attempt limit reached; amend the criterion or inspect its evidence"
		}
	}
	if !now.Before(m.Contract.Deadline) {
		s.Limit = "mission deadline elapsed"
	}
	return ReconcileMission(s)
}
