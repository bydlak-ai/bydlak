package plan

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"sync"
	"time"
)

type MissionRepository interface {
	MissionStore
	CreateMission(context.Context, string, string, MissionContract) (Mission, error)
	Mission(context.Context, string, string) (Mission, error)
}

type MissionService struct {
	store     MissionRepository
	workspace string
	enabled   bool
	draft     MissionDrafter
	mu        sync.Mutex
	active    map[NodeID]context.CancelFunc
}

func NewMissionService(store MissionRepository, workspace string, enabled bool, draft MissionDrafter) (*MissionService, error) {
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return &MissionService{store: store, workspace: root, enabled: enabled, draft: draft, active: make(map[NodeID]context.CancelFunc)}, nil
}

type MissionStatus struct {
	ID         NodeID
	Generation uint64
	Revision   uint64
	Goal       string
	Enabled    bool
	Decision   MissionDecision
}

func (s *MissionService) Enabled() bool { return s.enabled }

func (s *MissionService) status(m Mission) MissionStatus {
	d := m.Decision(time.Now())
	s.mu.Lock()
	if s.active[m.Root] != nil && !m.Snapshot.Stopped {
		d.State, d.Reason = MissionRunning, "model_worker_live"
	}
	s.mu.Unlock()
	return s.project(m, d)
}

func (s *MissionService) project(m Mission, d MissionDecision) MissionStatus {
	if !s.enabled && !m.Snapshot.Stopped && d.State != MissionComplete {
		d = MissionDecision{State: MissionBlocked, Reason: "feature_disabled", Detail: "enable missions and explicitly resume"}
	}
	d.Action = ""
	return MissionStatus{ID: m.Root, Generation: m.Generation, Revision: m.Snapshot.Revision, Goal: m.Contract.Goal, Enabled: s.enabled, Decision: d}
}

func (s *MissionService) Status(ctx context.Context, owner string) (MissionStatus, error) {
	m, err := s.store.Mission(ctx, s.workspace, owner)
	if err != nil {
		return MissionStatus{}, err
	}
	return s.status(m), nil
}

func (s *MissionService) Start(ctx context.Context, owner string, c MissionContract) (MissionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled {
		return MissionStatus{}, fmt.Errorf("missions are disabled on this host")
	}
	if err := validateNewMission(c); err != nil {
		return MissionStatus{}, err
	}
	m, err := s.store.CreateMission(ctx, s.workspace, owner, c)
	if err != nil {
		return MissionStatus{}, err
	}
	return s.project(m, m.Decision(time.Now())), nil
}

func validateNewMission(c MissionContract) error {
	now := time.Now()
	if !c.Deadline.After(now) || c.Deadline.After(now.Add(6*time.Hour)) {
		return fmt.Errorf("deadline must be within the next six hours")
	}
	return c.Validate()
}

func (s *MissionService) Update(ctx context.Context, owner, op string, generation uint64, c *MissionContract) (MissionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op != "stop" && !s.enabled {
		return MissionStatus{}, fmt.Errorf("missions are disabled on this host")
	}
	m, err := s.store.Mission(ctx, s.workspace, owner)
	if err != nil {
		return MissionStatus{}, err
	}
	if op != "stop" && m.Generation != generation {
		return MissionStatus{}, ErrMissionConflict
	}
	rev := m.Snapshot.Revision
	switch op {
	case "stop":
		m.Snapshot.Stopped = true
		if m.Snapshot.Work != nil && m.Snapshot.Work.State == MissionWorkQueued {
			m.Snapshot.Work = nil
		}
	case "resume":
		m.Snapshot.Stopped = false
	case "amend":
		if c == nil {
			return MissionStatus{}, fmt.Errorf("amend requires a contract")
		}
		if err := validateNewMission(*c); err != nil {
			return MissionStatus{}, err
		}
		if m.Snapshot.Work != nil && m.Snapshot.Work.State != MissionWorkQueued {
			return MissionStatus{}, fmt.Errorf("reconcile the current effect before amending")
		}
		m.Snapshot.Work = nil
		if c.Conventions == nil {
			c.Conventions = m.Contract.Conventions
		}
		previous := make(map[string]MissionCriterion, len(m.Contract.Criteria))
		for _, criterion := range m.Contract.Criteria {
			previous[criterion.ID] = criterion
		}
		for _, criterion := range c.Criteria {
			old, ok := previous[criterion.ID]
			if !ok || !reflect.DeepEqual(old, criterion) {
				continue
			}
			for _, evidence := range m.Snapshot.Evidence {
				if evidence.Criterion != criterion.ID || evidence.Revision != rev || !evidence.Passed {
					continue
				}
				// Check current bytes before carrying forward a completed create.
				if criterion.Create != nil && criterion.Create.Draft == "" {
					if ok, _ := observeMissionFile(m.Workspace, *criterion.Create, false); !ok {
						continue
					}
				} else {
					continue
				}
				evidence.Revision = rev + 1
				m.Snapshot.Evidence = append(m.Snapshot.Evidence, evidence)
			}
		}
		m.Contract = *c
		m.Snapshot.Revision++
		m.Failures = nil
	default:
		return MissionStatus{}, fmt.Errorf("unknown mission operation %q", op)
	}
	m, err = s.store.SaveMission(ctx, m, rev)
	if err != nil {
		return MissionStatus{}, err
	}
	if cancel := s.active[m.Root]; cancel != nil && (op == "stop" || op == "amend") {
		cancel()
	}
	return s.project(m, m.Decision(time.Now())), nil
}

func (s *MissionService) Tick(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, err := s.store.Missions(ctx, s.workspace)
	if err != nil {
		return err
	}
	for _, m := range ms {
		if s.active[m.Root] != nil {
			continue
		}
		if !s.enabled {
			if m.Snapshot.Stopped || m.Decision(time.Now()).State == MissionComplete {
				continue
			}
			m.Snapshot.Stopped = true
			if m.Snapshot.Work != nil && m.Snapshot.Work.State == MissionWorkQueued {
				m.Snapshot.Work = nil
			}
			_, err = s.store.SaveMission(ctx, m, m.Snapshot.Revision)
		} else if m.Snapshot.Work != nil && m.Snapshot.Work.State == MissionWorkUnresolved && m.Snapshot.Stopped {
			// A stopped mission may verify, but never issue, an interrupted effect.
			for _, c := range m.Contract.Criteria {
				if c.ID == m.Snapshot.Work.Criterion {
					err = finishMissionFile(ctx, s.store, m, c, false)
					break
				}
			}
		} else {
			var draft MissionDrafter
			if s.draft != nil {
				draft = s.runDraft
			}
			err = StepMission(ctx, s.store, m, time.Now(), draft)
		}
		if err != nil && err != ErrMissionConflict {
			return err
		}
	}
	return nil
}

func (s *MissionService) runDraft(ctx context.Context, m Mission, c MissionCriterion) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	s.active[m.Root] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.active, m.Root)
		cancel()
	}()
	return s.draft(ctx, m, c)
}

func (s *MissionService) Run(ctx context.Context, logger *slog.Logger) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("mission reconciliation failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
