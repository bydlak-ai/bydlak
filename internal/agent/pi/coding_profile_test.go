package pi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
)

func TestCodingProfileSizeAndParity(t *testing.T) {
	cfg, rt, err := (Options{}).buildForRoot(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	all := rt.Schemas()
	prompt, tools := cfg.CodingProfile("Fix the parser bug", all)
	var names []string
	for _, s := range tools {
		names = append(names, s.Name)
	}
	if !strings.Contains(prompt, "Available tools: "+strings.Join(append(slices.Clone(names), engine.ActivateTools), ", ")+".") || slices.Contains(names, "browser") {
		t.Fatal(prompt)
	}
	fullJSON, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	smallJSON, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("system prompt bytes %d -> %d; fixture runtime schema bytes %d -> %d (before activation schema)", len(cfg.SystemPrompt), len(prompt), len(fullJSON), len(smallJSON))
	if len(prompt) >= len(cfg.SystemPrompt) || len(smallJSON) >= len(fullJSON) {
		t.Fatal("expected smaller profile")
	}
	for _, s := range []string{"hello", "/mission 3 fix the tests", "use full tools to refactor"} {
		if p, _ := cfg.CodingProfile(s, all); p != "" {
			t.Fatal(s)
		}
	}
	opts := PromptOptions{ContextFiles: []ContextFile{{Path: "AGENTS.md", Content: "Keep this project rule"}}}
	p, ss := codingProfile(opts)("debug tests", []core.ToolSchema{{Name: "read"}, {Name: "custom"}})
	if len(ss) != 1 || ss[0].Name != "read" || !strings.Contains(p, "Keep this project rule") {
		t.Fatal(p, ss)
	}
}
