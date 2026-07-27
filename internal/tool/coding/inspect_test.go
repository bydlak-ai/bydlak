package coding

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/michalbe/bydlak/internal/core"
)

func TestInspectDispatch(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "note")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rg"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	rt, err := NewInspectRuntime(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.Names(); !slices.Equal(got, []string{"find", "grep", "ls", "read"}) {
		t.Fatalf("inspect tools: %v", got)
	}
	for _, tc := range []struct{ name, args, want string }{{"ls", "{}", "note"}, {"find", `{"pattern":"note"}`, "note"}, {"read", `{"path":"note"}`, "original"}, {"grep", `{"pattern":"original"}`, "note:1:"}} {
		res := rt.Dispatch(t.Context(), core.ToolCall{Name: tc.name, Args: []byte(tc.args)})
		if res.IsError || !strings.Contains(res.Content, tc.want) {
			t.Errorf("%s: %+v", tc.name, res)
		}
	}
	for _, name := range []string{"write", "edit", "bash", "undo", "changes", "browser", "fetch", "plan", "delegate", "ui", "mcp__read_only", "future_tool"} {
		res := rt.Dispatch(t.Context(), core.ToolCall{Name: name, Args: []byte(`{"path":"note","content":"changed","command":"rm note"}`)})
		if !res.IsError || res.Content != "unknown tool: "+name {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "original" {
		t.Fatalf("note: %q, %v", b, err)
	}
}
