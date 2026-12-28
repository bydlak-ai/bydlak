package pi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptReferences(t *testing.T) {
	root := t.TempDir()
	for name, data := range map[string]string{"notes here": "hello", "secret": "hidden", ".agentignore": "secret\n", "big": strings.Repeat("x", 20000)} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	resolve := promptContext(root, []Skill{{Name: "review", FilePath: "review/SKILL.md", DisableModelInvocation: true}, {Name: "debug", CachedInstructions: "look carefully"}})
	got := resolve("please /review, check @\"notes here\" and @secret\n/debug @big")
	for _, want := range []string{"hello", "review/SKILL.md", "look carefully", "truncated", "excluded"} {
		if !strings.Contains(got, want) || strings.Contains(got, "hidden") {
			t.Fatalf("missing %s: %.220s", want, got)
		}
	}
	if got := resolve("x@secret https://host/review /review/path @../secret"); got != "" {
		t.Fatal(got)
	}
}
