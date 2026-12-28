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
	resolve := promptContext(root, "", []Skill{{Name: "review", FilePath: "review/SKILL.md", DisableModelInvocation: true}, {Name: "debug", CachedInstructions: "look carefully"}})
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

func TestReferenceResolution(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{projectPromptsDir, "ignored/sub"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{projectPromptsDir + "/same.md": "template", "ignored/private": "secret", ".agentignore": "ignored/\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	resolve := promptContext(root, "", []Skill{{Name: "same", FilePath: "skill.md"}})
	if resolve("/same args") != "" || !strings.Contains(resolve("use /same"), "skill.md") {
		t.Fatal("leading templates take precedence over skills only at the start")
	}
	if err := os.Symlink("ignored/sub", filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if got := resolve("@link/../private"); strings.Contains(got, "secret") {
		t.Fatal(got)
	}
}
