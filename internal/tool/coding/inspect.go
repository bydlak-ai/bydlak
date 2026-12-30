package coding

import (
	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/tool"
	"github.com/bydlak-ai/bydlak/internal/tool/codingspec"
)

// NewInspectRuntime builds the read-only navigation toolset bound to root:
// ls, read, find and grep, plus search_code, outline and find_symbol when
// search is given and its engine is not off (codeintel.ToolsEnabled). It
// holds nothing that writes or runs commands.
func NewInspectRuntime(root string, search codeintel.Backend) (*tool.Registry, error) {
	r, err := registry(codingspec.InspectSpecs(root))
	if err != nil {
		return nil, err
	}
	if codeintel.ToolsEnabled(search) {
		if err := codeintel.RegisterTools(r, search, codeintel.ToolOptions{Root: root, Check: codingspec.AgentIgnoreCheck(root)}); err != nil {
			return nil, err
		}
	}
	return r, nil
}
