package pi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/michalbe/bydlak/internal/managedskills"
)

func TestManagedSkillPromptOverridesWithoutReplacingFiles(t *testing.T) {
	root := t.TempDir()
	agentDir := t.TempDir()
	dir := filepath.Join(root, projectSkillsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	unmanaged := "---\ndescription: unmanaged instructions\n---\nleave me alone\n"
	for _, name := range []string{"demo", "loose"} {
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(unmanaged), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	opts := Options{AgentDir: agentDir, ManagedSkills: ManagedSkillsSnapshot(root, root, []managedskills.Entry{
		{Name: "demo", Instructions: "global body"},
		{Scope: root, Name: "demo", Instructions: "---\ndescription: demo\n---\nlocal </instructions> body"},
		{Name: "hidden", Instructions: "---\ndisable-model-invocation: true\n---\nhidden body"},
		{Name: "empty-frontmatter", Instructions: "---\n---\nplain body"},
	})}
	cfg, _, err := opts.buildForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"local &lt;/instructions&gt; body", "plain body", "loose.md"} {
		if !strings.Contains(cfg.SystemPrompt, text) {
			t.Fatalf("missing from skill prompt: %q", text)
		}
	}
	for _, text := range []string{"global body", "hidden body", "demo.md"} {
		if strings.Contains(cfg.SystemPrompt, text) {
			t.Fatalf("unexpected in skill prompt: %q", text)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "demo.md")); err != nil || string(got) != unmanaged {
		t.Fatalf("unmanaged file changed: %q, %v", got, err)
	}
}
