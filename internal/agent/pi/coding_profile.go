package pi

import (
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"regexp"
	"strings"
	"unicode"
)

var evidenceAction = regexp.MustCompile(`^(?:please\s+)?(?:fix|debug|refactor|implement|modify|trace|locate|rename|update|find|explain)\b`)
var evidenceTarget = regexp.MustCompile(`\b(?:parser|compiler|codebase|repository|unit tests?|source code|[a-z0-9_/-]+\.(?:go|rs|py|tsx?|jsx?|java|cpp))\b`)

func wantsEvidence(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	return !strings.Contains(text, "no initial evidence") && evidenceAction.MatchString(text) && evidenceTarget.MatchString(text)
}

func routineCoding(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if strings.HasPrefix(text, "/") || strings.Contains(text, "full tools") {
		return false
	}
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) }) {
		switch word {
		case "code", "bug", "parser", "refactor", "implement", "function", "tests", "test", "compile", "rename", "debug", "repository":
			return true
		}
	}
	return false
}

func codingProfile(opts PromptOptions) func(string, []core.ToolSchema) (string, []core.ToolSchema) {
	return func(text string, all []core.ToolSchema) (string, []core.ToolSchema) {
		if !routineCoding(text) {
			return "", nil
		}
		var subset []core.ToolSchema
		var names []string
		for _, s := range all {
			switch s.Name {
			case "ls", "find", "grep", "read", "edit", "write", "bash", "search_code", "find_symbol", "outline", "await", "ask":
				subset = append(subset, s)
				names = append(names, s.Name)
			}
		}
		var b strings.Builder
		b.WriteString("You are a coding agent. Inspect the existing code, make the smallest requested change, and verify it locally. Respect project instructions and permissions. Do not publish or perform unrequested destructive actions. Report what you changed and tested.\nAvailable tools: ")
		b.WriteString(strings.Join(append(names, engine.ActivateTools), ", "))
		b.WriteString(". Call activate_tools for skills, specialized workflows, or any missing capability.\n")
		b.WriteString(approvalRule + "\n")
		appendPromptContext(&b, opts, false, opts.Cwd, opts.Now)
		return b.String(), subset
	}
}
