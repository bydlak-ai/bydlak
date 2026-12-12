package codeintel

import (
	"errors"
	"fmt"
	"time"
)

// Phase is the engine's lifecycle state as reported to tools, UI and CLI (R6).
type Phase string

const (
	// PhaseOff: indexing is disabled for this workspace, or the binary has no
	// engine. Reason says which.
	PhaseOff Phase = "off"
	// PhaseStarting: the engine is being extracted, spawned or handshaken.
	PhaseStarting Phase = "starting"
	// PhaseIndexing: the engine answers and is still walking the workspace.
	PhaseIndexing Phase = "indexing"
	// PhaseReady: the index is complete.
	PhaseReady Phase = "ready"
	// PhaseDegraded: the engine crashed and a restart is pending.
	PhaseDegraded Phase = "degraded"
	// PhaseFailed: the engine was refused or crashed too often. It stays
	// failed until Restart is called or Bydlak restarts.
	PhaseFailed Phase = "failed"
)

// Progress is the engine's indexing progress, from bydlak/status.
type Progress struct {
	Files  int `json:"files"`
	Chunks int `json:"chunks"`
}

// State is a snapshot of one workspace's engine.
type State struct {
	Phase  Phase  `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Root is the indexed directory; empty when indexing is off for lack of one.
	Root          string   `json:"root,omitempty"`
	Progress      Progress `json:"progress"`
	EngineVersion string   `json:"engine_version,omitempty"`
	// Crashes counts crashes inside the current crash window.
	Crashes int `json:"crashes,omitempty"`
	// Report, set when the phase is failed, is a bug report with paths and
	// names removed, for the user to attach to an issue (see IssueHint).
	Report string    `json:"report,omitempty"`
	Since  time.Time `json:"since"`
}

// Usable reports whether calls are sent to the engine in this state.
func (s State) Usable() bool { return s.Phase == PhaseIndexing || s.Phase == PhaseReady }

// ErrEngineUnavailable is matched (errors.Is) by every error Call and Changed
// return when the engine cannot serve: off, starting, degraded, failed, or
// gone mid-call. Callers fall back to grep, read and find (R3).
var ErrEngineUnavailable = errors.New("code intelligence engine unavailable")

// UnavailableError is the typed form of ErrEngineUnavailable: the state at the
// time of the call and, for a call that failed in flight, the cause.
type UnavailableError struct {
	State State
	Cause error
}

func (e *UnavailableError) Error() string {
	msg := fmt.Sprintf("%s (%s", ErrEngineUnavailable, e.State.Phase)
	if e.State.Reason != "" {
		msg += ": " + e.State.Reason
	}
	msg += ")"
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

func (e *UnavailableError) Is(target error) bool { return target == ErrEngineUnavailable }

func (e *UnavailableError) Unwrap() error { return e.Cause }
