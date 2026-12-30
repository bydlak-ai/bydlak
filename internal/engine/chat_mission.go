package engine

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/core"
)

const chatMissionSource = "chat-mission"
const maxMissionHandoffs = 16

type chatMission struct {
	root        int64
	goal        string
	instruction string
	seen        map[string]bool
	handoffs    int
}

func (e *Engine) chatMission(ctx context.Context, c *Conversation, text string) (chatMission, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 || fields[0] != "/mission" || e.cfg.ChatMission == nil {
		return chatMission{}, nil
	}
	if !c.canStartMission || len(fields) < 2 {
		return chatMission{}, fmt.Errorf("use /mission <plan-root-id> [instructions] in the plan's owning chat")
	}
	root, err := strconv.ParseInt(strings.TrimPrefix(fields[1], "#"), 10, 64)
	if err != nil || root <= 0 {
		return chatMission{}, fmt.Errorf("/mission requires a positive plan root ID")
	}
	key, instruction, err := e.cfg.ChatMission(ctx, c.id, root)
	if err != nil {
		return chatMission{}, err
	}
	if key == "" {
		return chatMission{}, fmt.Errorf("plan #%d is not an actionable mission in this chat; inspect its plan status", root)
	}
	return chatMission{root: root, goal: text, instruction: instruction, seen: map[string]bool{}}, nil
}

func (m *chatMission) advance(key, instruction string) bool {
	if m.handoffs >= maxMissionHandoffs || m.seen[key] {
		return false
	}
	m.seen[key] = true
	m.handoffs++
	m.instruction = instruction
	return true
}

func (m chatMission) segment() core.Segment {
	content := "No active /mission request for this turn."
	if m.root != 0 {
		content = "Current explicit operator request:\n" + m.goal + "\n\n" + m.instruction
	}
	return core.Segment{Source: chatMissionSource, Content: content}
}

func hasMissionContext(events []core.Event) bool {
	for i := len(events) - 1; i >= 0; i-- {
		p, ok := events[i].Payload.(core.ContextPayload)
		if !ok {
			continue
		}
		for _, s := range p.Segments {
			if s.Source == chatMissionSource {
				return s.Content != "No active /mission request for this turn."
			}
		}
	}
	return false
}
