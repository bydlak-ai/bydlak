package ignorefile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConcatenatesNamedFilesInOrder(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{".a": "*.log\n", ".b": "  \n!keep.log\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rules := Load(dir, []string{".a", ".missing", ".b"})
	if len(rules) != 2 || rules[0].File != filepath.Join(dir, ".a") || rules[1].File != filepath.Join(dir, ".b") ||
		rules[1].Text != "!keep.log" || !rules[1].Negate {
		t.Fatalf("Load = %+v", rules)
	}
	// The later file wins under last-match-wins.
	if r, ok := LastMatch(dir, rules, filepath.Join(dir, "x", "keep.log"), false); !ok || !r.Negate {
		t.Fatalf("LastMatch keep.log = %+v, %v", r, ok)
	}
	if r, ok := LastMatch(dir, rules, filepath.Join(dir, "a.log"), false); !ok || r.Negate {
		t.Fatalf("LastMatch a.log = %+v, %v", r, ok)
	}
	if _, ok := LastMatch(dir, rules, filepath.Join(filepath.Dir(dir), "a.log"), false); ok {
		t.Fatal("matched a path outside the rules' directory")
	}
}
