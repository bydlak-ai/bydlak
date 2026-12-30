package codeintel

import (
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
)

func TestSearchContext(t *testing.T) {
	body := strings.Repeat("func original() {}\n", 6)
	text := "[index: ready]\n<repository-data>\n1. a.go:1-6 (symbol) original\n" + body + "\n2. b.go:1-6 (symbol) original\n" + body + "</repository-data>"
	calls := core.Message{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "a", Name: "search_code"}, {ID: "b", Name: "search_code"}, {ID: "c", Name: "read"}}}
	a := core.Message{Role: core.RoleTool, ToolCallID: "a", Content: text}
	b := core.Message{Role: core.RoleTool, ToolCallID: "b", Content: strings.Replace(text, "func original", "func changed", 1)}
	c := core.Message{Role: core.RoleTool, ToolCallID: "c", Content: text}
	msgs := []core.Message{calls, a, b, c, {Role: core.RoleUser}, calls, a}
	got := SearchContext(msgs)
	if got[1].Content != text || got[3].Content != text || got[6].Content != text || msgs[2].Content != b.Content {
		t.Fatal("rewrote original or unrelated content")
	}
	if !strings.Contains(got[2].Content, "func changed") || !strings.Contains(got[2].Content, "2. b.go:1-6 (symbol) original\n"+repeatNote+"\n</repository-data>") {
		t.Fatal(got[2].Content)
	}
	for _, s := range []string{text, strings.TrimSuffix(text, "</repository-data>"), "unavailable"} {
		a.Content = s
		if SearchContext([]core.Message{calls, a})[1].Content != s {
			t.Fatal("missing prior result")
		}
	}
}
