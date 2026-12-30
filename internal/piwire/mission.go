package piwire

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/ports"
)

func MissionDrafter(cfg Config) plan.MissionDrafter {
	if !cfg.HasLLM {
		return nil
	}
	return missionDrafter(cfg.NewProvider(), cfg.Model)
}

func missionDrafter(provider ports.LLMProvider, model string) plan.MissionDrafter {
	return func(ctx context.Context, m plan.Mission, c plan.MissionCriterion) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		prompt := fmt.Sprintf("Mission revision %d\nGoal: %s\nRepo conventions: %s\nCriterion: %s\nAuthorized new file: %s\nRequest: %s", m.Snapshot.Revision, m.Contract.Goal, strings.Join(m.Contract.Conventions, "\n"), c.ID, c.Create.Path, c.Create.Draft)
		if len(prompt) > 24000 {
			return "", fmt.Errorf("mission worker context exceeds its input budget")
		}
		chunks, err := provider.Stream(ctx, core.LLMRequest{Model: model, Stream: true, MaxTokens: 2048, Reasoning: core.ReasoningOff, Messages: []core.Message{
			{Role: core.RoleSystem, Content: "Return only the exact contents of the specified new file, without any surrounding Markdown fences or status commentary. You have no tools and cannot change the path or approve another operation."},
			{Role: core.RoleUser, Content: prompt},
		}})
		if err != nil {
			return "", err
		}
		var text strings.Builder
		for {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case chunk, ok := <-chunks:
				if !ok {
					return "", fmt.Errorf("mission response ended without a terminal frame")
				}
				if chunk.Err != nil {
					return "", chunk.Err
				}
				if len(chunk.ToolCalls) > 0 || len(chunk.Images) > 0 || text.Len()+len(chunk.ContentDelta) > 16000 {
					return "", fmt.Errorf("mission response exceeds its allowed output")
				}
				text.WriteString(chunk.ContentDelta)
				if chunk.Done {
					if chunk.FinishReason != "" && chunk.FinishReason != "stop" && chunk.FinishReason != "end_turn" && chunk.FinishReason != "STOP" {
						return "", fmt.Errorf("mission response did not finish normally")
					}
					if strings.TrimSpace(text.String()) == "" || strings.HasPrefix(strings.TrimSpace(text.String()), "```") {
						return "", fmt.Errorf("mission response was not raw file content")
					}
					return text.String(), nil
				}
			}
		}
	}
}
