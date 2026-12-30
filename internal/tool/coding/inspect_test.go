package coding

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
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
	rt, err := NewInspectRuntime(root, nil)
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

// searchStub is an engine that is up and answers every tool with its name.
type searchStub struct{ phase codeintel.Phase }

func (s searchStub) State() codeintel.State { return codeintel.State{Phase: s.phase} }

func (searchStub) CallResult(_ context.Context, name string, _ any) (codeintel.CallResult, error) {
	return codeintel.CallResult{Text: "engine " + name}, nil
}

func (searchStub) Changed(context.Context, []string, bool) error { return nil }

// With indexing on, inspect's read-only set includes the search tools; with
// it off the set is unchanged.
func TestInspectIncludesSearchTools(t *testing.T) {
	root := t.TempDir()
	rt, err := NewInspectRuntime(root, searchStub{codeintel.PhaseReady})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.Names(); !slices.Equal(got, []string{"find", "find_symbol", "grep", "ls", "outline", "read", "search_code"}) {
		t.Fatalf("inspect tools with search: %v", got)
	}
	res := rt.Dispatch(t.Context(), core.ToolCall{Name: "find_symbol", Args: []byte(`{"name":"X"}`)})
	if res.IsError || res.Content != "engine find_symbol" {
		t.Fatalf("find_symbol: %+v", res)
	}
	for _, name := range []string{"write", "bash", "edit"} {
		if res := rt.Dispatch(t.Context(), core.ToolCall{Name: name, Args: []byte(`{}`)}); !res.IsError {
			t.Fatalf("%s dispatched in inspect", name)
		}
	}
	rt, err = NewInspectRuntime(root, searchStub{codeintel.PhaseOff})
	if err != nil {
		t.Fatal(err)
	}
	if got := rt.Names(); !slices.Equal(got, []string{"find", "grep", "ls", "read"}) {
		t.Fatalf("inspect tools with indexing off: %v", got)
	}
}
