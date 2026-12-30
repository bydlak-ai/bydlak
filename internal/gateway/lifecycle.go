package gateway

import "github.com/bydlak-ai/bydlak/internal/core"

// Collapse transient states to one row per run. Never infer a crash from an
// idle socket, a timeout, or the absence of markers in a pre-lifecycle log.
func replayTurnStates(events []core.Event, owns func(string) bool) map[int]replayJSON {
	rows := map[int]replayJSON{}
	seen := map[string]bool{}
	// A hard stop can leave tool calls/results after the last state write.
	// Place the diagnosis after that evidence, not before the dangling call.
	end := len(events) - 1
	for i := len(events) - 1; i >= 0; i-- {
		last := end
		if events[i].Payload.Kind() == core.EventUserMessage {
			end = i - 1
		}
		var state core.TurnStatePayload
		switch p := events[i].Payload.(type) {
		case core.MessagePayload:
			state = core.TurnStatePayload{Run: p.Run, State: core.TurnRunning}
		case core.InterruptPayload:
			seen[p.Run] = true
			continue
		case core.TurnStatePayload:
			state = p
		default:
			continue
		}
		if state.Run == "" || seen[state.Run] {
			continue
		}
		seen[state.Run] = true
		switch state.State {
		case core.TurnRunning, core.TurnWaitingInput, core.TurnWaitingJob:
			if !core.RunInSession(state.Run, events[i].SessionID) {
				continue
			}
			if !owns(state.Run) {
				state.Reason = string(state.State)
				state.State = core.TurnCrash
			}
		case core.TurnCompleteState, core.TurnError, core.TurnStopped, core.TurnInterrupted, core.TurnCrash:
		}
		at := i
		if state.State == core.TurnCrash || state.State == core.TurnRunning {
			at = last
		}
		rows[at] = replayJSON{Type: "turn_state", Seq: events[i].Seq, State: state.State, Reason: state.Reason}
	}
	return rows
}
