package codingspec

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteOverwriteEvidence(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file.txt")
	other := filepath.Join(root, "unrelated.txt")
	if err := os.WriteFile(path, []byte("header\nuser's uncommitted line\nfooter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("unrelated work"), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := writeSpec(root, newReadLedger(), newCheckpointer(root))
	write := func(path, content string) writeDetails {
		t.Helper()
		args, _ := json.Marshal(WriteArgs{Path: path, Content: content})
		result, err := spec.Invoke(context.Background(), args)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(result.Content, "uncommitted line") {
			t.Fatalf("preimage leaked to model: %q", result.Content)
		}
		var details writeDetails
		if err := json.Unmarshal(result.Details, &details); err != nil {
			t.Fatal(err)
		}
		return details
	}
	const first = "header\nreplacement\nfooter\n"
	got := write("file.txt", first)
	if !got.Overwrite || !strings.Contains(got.Diff, "-2 user's uncommitted line\n+2 replacement") || strings.Contains(got.Diff, "unrelated work") {
		t.Fatalf("overwrite evidence = %+v", got)
	}
	if got := write("file.txt", first); !got.Overwrite || got.Diff != "" {
		t.Fatalf("identical overwrite evidence = %+v", got)
	}
	const second = "header\nsecond replacement\nfooter\n"
	if got := write("file.txt", second); !got.Overwrite || !strings.Contains(got.Diff, "-2 replacement\n+2 second replacement") {
		t.Fatalf("subsequent overwrite evidence = %+v", got)
	}
	if got := write("new.txt", "new content"); got.Overwrite || got.Diff != "" {
		t.Fatalf("creation evidence = %+v", got)
	}
	for name, want := range map[string]string{path: second, other: "unrelated work"} {
		b, err := os.ReadFile(name)
		if err != nil || string(b) != want {
			t.Fatalf("file %q = %q, %v; want %q", name, b, err, want)
		}
	}
}

func TestOverwriteDiffShowsFinalNewlineAndEmptyFileAccurately(t *testing.T) {
	if got := overwriteDiff([]byte("line"), "line\n"); got != "-1 line\n\\ No newline at end of file\n+1 line" {
		t.Fatalf("newline evidence = %q", got)
	}
	if got := overwriteDiff(nil, "line\n"); got != "+1 line" {
		t.Fatalf("empty preimage evidence = %q", got)
	}
}

func TestOverwriteDiffLimits(t *testing.T) {
	if got := overwriteDiff([]byte{0xff, 0}, "new"); got != "(diff omitted: binary content)" {
		t.Fatalf("binary evidence = %q", got)
	}
	if got := overwriteDiff([]byte(strings.Repeat("a", maxOverwriteDiffBytes)), "new"); got != "(diff omitted: file too large to display)" {
		t.Fatalf("oversized evidence = %q", got)
	}
	if got := overwriteDiff([]byte("old\x1b\r\n"), "new\n"); !strings.Contains(got, `-1 old\x1b\r`) || strings.ContainsAny(got, "\x1b\r") {
		t.Fatalf("control characters not made visible: %q", got)
	}
}
