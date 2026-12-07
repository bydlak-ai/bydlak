package plan

import "testing"

func TestMissionContinuationAfterAnswerAndRestart(t *testing.T) {
	s := MissionSnapshot{Accepted: true, Revision: 1, Criteria: []MissionCriterion{
		{ID: "release", Verifier: "release", Subject: "distribution", Blocker: "second machine required"},
		{ID: "a", Verifier: "test", Subject: "patch-a"},
		{ID: "b", Verifier: "remote-ref", Subject: "commit-b", Requires: []string{"a"}},
		{ID: "c", Verifier: "test", Subject: "patch-c"},
	}}
	check := func(state MissionState, action MissionAction, criterion string) {
		t.Helper()
		if got := ReconcileMission(s); got.State != state || got.Action != action || got.Criterion != criterion {
			t.Fatalf("got %+v; want %s/%s/%s", got, state, action, criterion)
		}
	}
	check(MissionQueued, MissionDispatch, "a")
	s.Work = &MissionWork{ID: "wake-a", Criterion: "a", State: MissionWorkQueued}
	check(MissionQueued, "", "a")
	s.Work.State = MissionWorkRunning
	check(MissionRunning, "", "a")
	s.Work = nil
	s.Evidence = []MissionEvidence{{Criterion: "a", Verifier: "test", Subject: "patch-a", Revision: 1, Passed: true}}
	check(MissionQueued, MissionDispatch, "b")
	s.Work = &MissionWork{ID: "wake-b", Criterion: "b", State: MissionWorkUnresolved}
	check(MissionRecovering, MissionInspect, "b")
	s.Work = nil
	s.Criteria[2].Blocker = "remote outcome unknown"
	check(MissionQueued, MissionDispatch, "c")
	s.Evidence = append(s.Evidence, MissionEvidence{Criterion: "b", Verifier: "remote-ref", Subject: "commit-b", Revision: 1, Passed: true})
	check(MissionQueued, MissionDispatch, "c")
	s.Evidence = append(s.Evidence, MissionEvidence{Criterion: "c", Verifier: "test", Subject: "patch-c", Revision: 1, Passed: true})
	check(MissionBlocked, "", "release")
	s.Evidence = append(s.Evidence, MissionEvidence{Criterion: "release", Verifier: "release", Subject: "distribution", Revision: 1, Passed: true})
	for range 381 {
		check(MissionComplete, "", "")
	}
}

func TestMissionRechecksDependenciesBeforeDispatch(t *testing.T) {
	s := MissionSnapshot{Accepted: true, Revision: 1, Criteria: []MissionCriterion{
		{ID: "optional", Verifier: "test", Subject: "optional", Optional: true},
		{ID: "publish", Verifier: "ref", Subject: "commit", Requires: []string{"test"}},
		{ID: "test", Verifier: "test", Subject: "patch", Requires: []string{"build"}},
		{ID: "build", Verifier: "build", Subject: "tree"},
	}, Evidence: []MissionEvidence{{Criterion: "test", Verifier: "test", Subject: "patch", Revision: 1, Passed: true}}}
	if got := ReconcileMission(s); got.Action != MissionDispatch || got.Criterion != "build" {
		t.Fatalf("got %+v; want prerequisite build, not publication or optional work", got)
	}
}

func TestMissionRequiresMatchingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    MissionEvidence
		want MissionState
	}{
		{"no proof", MissionEvidence{}, MissionQueued},
		{"no push", MissionEvidence{Criterion: "publish", Verifier: "remote-ref", Subject: "expected-tip", Revision: 2, Passed: false}, MissionQueued},
		{"old revision", MissionEvidence{Criterion: "publish", Verifier: "remote-ref", Subject: "expected-tip", Revision: 1, Passed: true}, MissionQueued},
		{"wrong subject", MissionEvidence{Criterion: "publish", Verifier: "remote-ref", Subject: "another-tip", Revision: 2, Passed: true}, MissionQueued},
		{"wrong verifier", MissionEvidence{Criterion: "publish", Verifier: "unit-test", Subject: "expected-tip", Revision: 2, Passed: true}, MissionQueued},
		{"verified", MissionEvidence{Criterion: "publish", Verifier: "remote-ref", Subject: "expected-tip", Revision: 2, Passed: true}, MissionComplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := MissionSnapshot{Accepted: true, Revision: 2, Evidence: []MissionEvidence{tc.e}, Criteria: []MissionCriterion{{ID: "publish", Verifier: "remote-ref", Subject: "expected-tip"}, {ID: "optional", Verifier: "test", Subject: "patch", Optional: true}}}
			if got := ReconcileMission(s); got.State != tc.want {
				t.Fatalf("got %+v; want %s", got, tc.want)
			}
		})
	}
}

func TestMissionDoesNotDispatchUnsafeSnapshots(t *testing.T) {
	c := MissionCriterion{ID: "local", Verifier: "test", Subject: "patch"}
	for _, tc := range []struct {
		name string
		s    MissionSnapshot
		want MissionState
	}{
		{"legacy", MissionSnapshot{Criteria: []MissionCriterion{c}}, MissionInactive},
		{"stopped with work", MissionSnapshot{Accepted: true, Stopped: true, Work: &MissionWork{ID: "draining", State: MissionWorkRunning}}, MissionStopped},
		{"budget spent", MissionSnapshot{Accepted: true, Revision: 1, Criteria: []MissionCriterion{c}, Limit: "call limit"}, MissionBlocked},
		{"no criteria", MissionSnapshot{Accepted: true, Revision: 1}, MissionFailed},
		{"duplicate IDs", MissionSnapshot{Accepted: true, Revision: 1, Criteria: []MissionCriterion{c, c}}, MissionFailed},
		{"cycle", MissionSnapshot{Accepted: true, Revision: 1, Criteria: []MissionCriterion{{ID: "local", Verifier: "test", Subject: "patch", Requires: []string{"local"}}}}, MissionFailed},
		{"unknown dependency", MissionSnapshot{Accepted: true, Revision: 1, Criteria: []MissionCriterion{{ID: "local", Verifier: "test", Subject: "patch", Requires: []string{"missing"}}}}, MissionFailed},
		{"wait for job", MissionSnapshot{Accepted: true, Work: &MissionWork{ID: "run", State: MissionWorkWaiting, WaitFor: "job-1"}}, MissionWaiting},
		{"missing event", MissionSnapshot{Accepted: true, Work: &MissionWork{ID: "run", State: MissionWorkWaiting}}, MissionFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReconcileMission(tc.s); got.State != tc.want || got.Action != "" || got.Reason == "" {
				t.Fatalf("got %+v; want %s with no action and a reason", got, tc.want)
			}
		})
	}
}
