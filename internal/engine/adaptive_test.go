package engine_test

import (
	"context"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAdaptiveToolRequests(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		st, err := sqlite.Open(filepath.Join(t.TempDir(), "db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := st.Close(); err != nil {
				t.Error(err)
			}
		}()
		frames := [][]core.LLMChunk{{{Done: true, ToolCalls: []core.ToolCall{{ID: "1", Name: "ls"}}}}, {{Done: true, ToolCalls: []core.ToolCall{{ID: "2", Name: engine.ActivateTools}}}}, {{Done: true, ToolCalls: []core.ToolCall{{ID: "3", Name: "ls"}}}}, {{Done: true, ContentDelta: "done"}}}
		p := &lifecycleStream{frames: frames}
		if scheduled {
			p.frames = frames[3:]
		}
		e := engine.New(p, fake.Tools{}, st, fake.NewClock(), engine.Config{Model: "fixture", SystemPrompt: "full", InitialEvidence: func(context.Context, core.SessionID, string) string { return "evidence fixture" }, CodingProfile: func(string, []core.ToolSchema) (string, []core.ToolSchema) { return "small", nil }})
		var opts []engine.SessionOption
		if scheduled {
			opts = append(opts, engine.WithOrigin(core.OriginScheduler))
		}
		c, err := e.StartSession(ctx, "test", opts...)
		if err != nil {
			t.Fatal(err)
		}
		c.Send(core.PromptIntent{Text: "Fix the parser"})
		_, err = engine.Drive(ctx, c, nil)
		cancel()
		<-c.Done()
		if err != nil {
			t.Fatal(err)
		}
		if len(p.requests) != len(p.frames) {
			t.Fatalf("requests %d", len(p.requests))
		}
		for i, r := range p.requests {
			seen := 0
			for _, msg := range r.Messages {
				seen += strings.Count(msg.Content, "evidence fixture")
			}
			wantEvidence := 0
			if !scheduled && i == 0 {
				wantEvidence = 1
			}
			if seen != wantEvidence {
				t.Fatalf("scheduled=%t request %d evidence=%d", scheduled, i, seen)
			}
			full := scheduled || i >= 2
			want := "small"
			if full {
				want = "full"
			}
			if r.Messages[0].Content != want || reflect.DeepEqual(r.Tools, fake.Tools{}.Schemas()) != full {
				t.Fatalf("scheduled=%t request %d prompt=%q tools=%v", scheduled, i, r.Messages[0].Content, r.Tools)
			}
			if !full && (len(r.Tools) != 1 || r.Tools[0].Name != engine.ActivateTools) {
				t.Fatal(r.Tools)
			}
		}
	}
}
