package core

import (
	"strings"
	"time"
)

const EventTurnState EventKind = "turn_state"

func TurnRunID(instance, nonce string, id SessionID) string {
	return instance + "/" + nonce + "/" + string(id)
}

// RunInSession distinguishes original work from a copied rewind prefix.
func RunInSession(run string, id SessionID) bool {
	parts := strings.SplitN(run, "/", 3)
	return len(parts) == 3 && parts[2] == string(id)
}

type TurnState string

const (
	TurnRunning       TurnState = "running"
	TurnWaitingInput  TurnState = "waiting_input"
	TurnWaitingJob    TurnState = "waiting_job"
	TurnCompleteState TurnState = "complete"
	TurnError         TurnState = "error"
	TurnStopped       TurnState = "stopped"
	TurnInterrupted   TurnState = "interrupted"
	TurnCrash         TurnState = "crash"
)

// TurnStatePayload is operational history, not model input. Reason is a code,
// never a provider response, tool argument or free-form error string.
type TurnStatePayload struct {
	Run    string
	State  TurnState
	Reason string `json:",omitempty"`
}

func (TurnStatePayload) Kind() EventKind { return EventTurnState }
func NewTurnStateEvent(id SessionID, p TurnStatePayload, now time.Time) *Event {
	return newEvent(id, now, p)
}
func NewPromptEvent(id SessionID, m Message, run string, now time.Time) *Event {
	return newEvent(id, now, MessagePayload{Message: m, Run: run})
}
func NewStoppedEvent(id SessionID, run, reason string, now time.Time) *Event {
	return newEvent(id, now, InterruptPayload{Run: run, Reason: reason})
}
