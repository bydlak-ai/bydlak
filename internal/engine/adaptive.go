package engine

import "github.com/bydlak-ai/bydlak/internal/core"

const ActivateTools = "activate_tools"

type activationKey struct{}

func activationSchema() core.ToolSchema {
	return core.ToolSchema{Name: ActivateTools, Description: "Restore all available tools and their instructions for the rest of this turn.", Parameters: []byte(`{"type":"object","properties":{},"additionalProperties":false}`), ReadOnly: true}
}
func hasActivationCollision(tools []core.ToolSchema) bool {
	for _, t := range tools {
		if t.Name == ActivateTools {
			return true
		}
	}
	return false
}
