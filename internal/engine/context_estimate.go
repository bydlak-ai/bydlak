package engine

import (
	"context"

	"github.com/bydlak-ai/bydlak/internal/core"
)

func (e *Engine) effectiveModel(model string) string {
	if model == "" {
		return e.cfg.Model
	}
	return model
}

// ProjectContextEstimate estimates the input the current engine would build
// from this snapshot, excluding unsent input and any future context injections.
// It never runs injectors, compaction, or a provider request.
func (e *Engine) ProjectContextEstimate(model string, events []core.Event) core.ContextEstimate {
	model = e.effectiveModel(model)
	return contextEstimate(model, estimateTokens(e.project(events))+estimateTokens(e.projectContext(events))+estimateToolTokens(e.tools.Schemas()))
}

func (e *Engine) refreshContextEstimate(ctx context.Context, c *Conversation) {
	events, err := e.store.Events(ctx, c.id)
	if err != nil {
		c.emit(ctx, core.ContextEstimate{Model: e.effectiveModel(c.model)})
		return
	}
	c.emit(ctx, e.ProjectContextEstimate(c.model, events))
}

func contextEstimate(model string, tokens int) core.ContextEstimate {
	return core.ContextEstimate{Model: model, ProjectedContextTokens: &tokens}
}

func estimateTokens(msgs []core.Message) int {
	total := 0
	for _, m := range msgs {
		total += core.EstimateTokens(m)
	}
	return total
}

func estimateToolTokens(tools []core.ToolSchema) int {
	total := 0
	for _, t := range tools {
		total += (len(t.Name) + len(t.Description) + len(t.Parameters) + 3) / 4
	}
	return total
}
