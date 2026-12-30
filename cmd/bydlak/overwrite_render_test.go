package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
)

func TestTUIRendererShowsOverwriteEvidence(t *testing.T) {
	var out bytes.Buffer
	r := &tuiRenderer{out: &out, width: 80, counts: map[string]int{}}
	r.toolFinish(core.ToolResult{Details: json.RawMessage(`{"overwrite":true,"diff":"-1 previous\n+1 replacement"}`)})
	if got := out.String(); !strings.Contains(got, "    -1 previous") || !strings.Contains(got, "    +1 replacement") {
		t.Fatalf("TUI output = %q", got)
	}
}

func TestBatchRendererShowsOverwriteEvidence(t *testing.T) {
	var out, status bytes.Buffer
	r := newRenderer(&out, &status)
	r.toolStart(core.ToolCall{ID: "write", Name: "write", Args: json.RawMessage(`{"path":"file.txt"}`)})
	r.toolFinish(core.ToolResult{CallID: "write", Details: json.RawMessage(`{"overwrite":true,"diff":"-1 previous\n+1 replacement"}`)})
	if got := status.String(); !strings.Contains(got, "write file.txt") || !strings.Contains(got, "    -1 previous\n    +1 replacement\n") {
		t.Fatalf("batch status = %q", got)
	}
	if out.Len() != 0 {
		t.Fatalf("overwrite evidence should not touch answer stream: %q", out.String())
	}
}
