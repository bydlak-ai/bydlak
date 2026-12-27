package codeintel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImpactEvidence(t *testing.T) {
	f := newAssistFixture(t, AssistOptions{})
	f.fb.reply["search_code"] = searchReply("a.go", "a_test.go", "c.go", "secret/s.go")
	for i, path := range []string{"a.go", "a_test.go", "c.go", "secret/s.go"} {
		if err := os.WriteFile(filepath.Join(f.root, path), []byte(strings.Repeat("\n", 9)+"func body"+itoa(i+1)+"() {\n\n}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.root, ".gitignore"), []byte("secret/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lookup := impactEvidence(f.fb, f.sessions, AssistOptions{Root: f.root})
	ctx := t.Context()
	got := lookup(ctx, "s", "a.go", "Target")
	if !strings.Contains(got, "[related test]") || !strings.Contains(got, "[sibling file]") || strings.Contains(got, "secret/") || strings.Contains(got, "a.go:10") {
		t.Fatal(got)
	}
	if lookup(ctx, "s", "a.go", "Target") != "" || lookup(ctx, "child", "a.go", "Target") == "" {
		t.Fatal("wrong session deduplication")
	}
	before := f.engineCalls()
	if lookup(ctx, "child", "secret/s.go", "Target") != "" || f.engineCalls() != before {
		t.Fatal("queried ignored edit")
	}
}

func TestImpactCaller(t *testing.T) {
	hits := impactCandidates("pkg/x.go", "Target", []assistHit{{key: "other/x.go:2-4", body: []string{"pkg.Target(x)"}}, {key: "other/y.go:1-3", body: []string{"pkg.Target(y)"}}})
	if len(hits) != 1 || !strings.Contains(hits[0].rest, "possible caller") {
		t.Fatal(hits)
	}
}
