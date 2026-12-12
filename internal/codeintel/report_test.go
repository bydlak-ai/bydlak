package codeintel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnonymizeRemovesPathsAndNames(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	root := filepath.Join(home, "work", "acme-billing")
	in := strings.Join([]string{
		"panicked at crates/engine/src/chunk/code.rs:120:9:",
		"cannot read " + filepath.Join(root, "clients", "acme", "contract.py") + ": denied",
		"open '" + filepath.Join(home, ".ssh", "id_rsa") + "'",
		"relative src/payments/stripe_keys.go too",
		"/home/runner/.cargo/registry/src/index.crates.io-1949cf8c6b5b557f/tree-sitter-0.27.2/binding_rust/lib.rs:12:5",
		"/rustc/abc123/library/core/src/str/mod.rs:68:5",
		"repo acme-billing on linux/amd64",
	}, "\n")
	out := anonymize(in, root)
	for _, want := range []string{
		"crates/engine/src/chunk/code.rs:120:9",
		"cannot read <path>.py: denied",
		"open '<path>'",
		"relative <path>.go too",
		"tree-sitter-0.27.2/binding_rust/lib.rs:12:5",
		"library/core/src/str/mod.rs:68:5",
		"repo <redacted> on <path>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, leak := range []string{home, "acme", "contract", "stripe_keys", "id_rsa"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaked into:\n%s", leak, out)
		}
	}
}

func TestLastLines(t *testing.T) {
	if got := lastLines("a\n\nb\nc\n", 2); got != "b\nc" {
		t.Fatalf("lastLines = %q", got)
	}
}
