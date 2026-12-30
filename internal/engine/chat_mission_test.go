package engine_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
)

func TestChatMissionContinuesAfterFinalAnswer(t *testing.T) {
	for _, tc := range []struct {
		name            string
		admitted, stall bool
		wantCalls       int
		stop            core.StopReason
	}{
		{"explicit mission", true, false, 3, core.StopAnswered},
		{"ordinary status question", false, false, 1, core.StopAnswered},
		{"prose loop bounded", true, true, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			st, err := sqlite.Open(filepath.Join(t.TempDir(), "sessions.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			const sid = "mission-chat"
			ids, err := st.AddPlanNodes(ctx, 0, []plan.Node{{Goal: "deliver both fixes", Origin: sid, Status: plan.StatusPending, Assignee: plan.AssigneeAgent}, {Goal: "first fix", Origin: sid, Status: plan.StatusPending, Assignee: plan.AssigneeAgent}, {Goal: "second fix", Origin: sid, Check: "go test", Status: plan.StatusPending, Assignee: plan.AssigneeAgent}}, []bool{false, false, false})
			if err != nil {
				t.Fatal(err)
			}
			if err = st.SetPlanNodeStatus(ctx, ids[1], plan.StatusDone, "first fix verified", sid); err != nil {
				t.Fatal(err)
			}
			p := &lifecycleStream{frames: [][]core.LLMChunk{
				{{Done: true, ContentDelta: "The first batch is complete."}},
				{{Done: true, ToolCalls: []core.ToolCall{{ID: "second", Name: "complete_step"}}}},
				{{Done: true, ContentDelta: "Both fixes verified."}},
			}}
			if tc.stall {
				p.frames[1] = []core.LLMChunk{{Done: true, ContentDelta: "I will do it later."}}
			}
			tool := &missionTestTool{store: st, node: ids[2]}
			e := engine.New(p, tool, st, fake.NewClock(), engine.Config{Model: "fixture", SystemPrompt: "full", CodingProfile: func(string, []core.ToolSchema) (string, []core.ToolSchema) {
				return "compact", nil
			}, ChatMission: func(ctx context.Context, id core.SessionID, root int64) (string, string, error) {
				return plan.ChatContinuation(ctx, st, string(id), plan.NodeID(root))
			}})
			c, err := e.StartSession(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			prompt := "What is the status?"
			if tc.admitted {
				prompt = fmt.Sprintf("/mission #%d do not push", ids[0])
			}
			c.Send(core.PromptIntent{Text: prompt})
			done, err := engine.Drive(ctx, c, nil)
			cancel()
			<-c.Done()
			if tc.admitted {
				for _, req := range p.requests {
					if req.Messages[0].Content != "full" || len(req.Tools) != 1 || req.Tools[0].Name != "complete_step" {
						t.Fatalf("mission profile changed: %v", req.Tools)
					}
				}
			}
			if tc.stall {
				if err == nil || !strings.Contains(err.Error(), "still has unfinished work") || len(p.requests) != tc.wantCalls {
					t.Fatalf("expected bounded stall, got requests=%d error=%v", len(p.requests), err)
				}
				return
			}
			if err != nil || done.StopReason != tc.stop || len(p.requests) != tc.wantCalls {
				t.Fatalf("terminal=%+v requests=%d error=%v", done, len(p.requests), err)
			}
			if tc.admitted && !tc.stall {
				if tool.calls != 1 {
					t.Fatalf("executed %d times", tool.calls)
				}
				msgs := p.requests[1].Messages
				last := msgs[len(msgs)-1].Content
				if !strings.Contains(last, "second fix") || !strings.Contains(last, "do not push") {
					t.Fatalf("missing mission handoff: %s", last)
				}
				if done.FinalResponse != "Both fixes verified." {
					t.Fatalf("wrong final response %q", done.FinalResponse)
				}
			}
		})
	}
}

type missionTestTool struct {
	store *sqlite.Store
	node  plan.NodeID
	calls int
}

func (*missionTestTool) Schemas() []core.ToolSchema {
	return []core.ToolSchema{{Name: "complete_step"}}
}
func (t *missionTestTool) Dispatch(ctx context.Context, c core.ToolCall) core.ToolResult {
	t.calls++
	err := t.store.SetPlanNodeStatus(ctx, t.node, plan.StatusDone, "second fix verified", "mission-chat")
	if err != nil {
		return core.ToolResult{CallID: c.ID, IsError: true, Content: err.Error()}
	}
	return core.ToolResult{CallID: c.ID, Content: "verified"}
}
