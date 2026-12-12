package ignorefile

import (
	"os"
	"path/filepath"
	"reflect"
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

func TestParse(t *testing.T) {
	type rule struct {
		pattern                   string
		negate, dirOnly, anchored bool
	}
	data := "# comment\n\n*.log  \r\n!keep.log\nbuild/\n/root-only\ndoc/frotz\n\\#hash\n\\!bang\n/\n!\nlogs/**/debug\n"
	var got []rule
	for _, r := range Parse([]byte(data)) {
		got = append(got, rule{pattern: r.Pattern, negate: r.Negate, dirOnly: r.DirOnly, anchored: r.Anchored})
	}
	want := []rule{
		{pattern: "*.log"}, // trailing spaces and CR trimmed
		{pattern: "keep.log", negate: true},
		{pattern: "build", dirOnly: true},
		{pattern: "root-only", anchored: true},
		{pattern: "doc/frotz", anchored: true},
		{pattern: "#hash"},
		{pattern: "!bang"},
		// "/" and "!" reduce to empty patterns and are dropped.
		{pattern: "logs/**/debug", anchored: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse:\n got %+v\nwant %+v", got, want)
	}
}
