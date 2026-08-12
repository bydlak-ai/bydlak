package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEvidenceTerminalAndJSON(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		if _, e := evidenceGit(dir, args...); e != nil {
			t.Fatal(e)
		}
	}
	check := func(want string, args ...string) checkEvidence {
		t.Helper()
		var buf bytes.Buffer
		e := runEvidence(dir, append([]string{"--json"}, args...), &buf, io.Discard)
		if (e == nil) != (want == "passed") {
			t.Fatal(e)
		}
		var r checkEvidence
		if e = json.Unmarshal(buf.Bytes(), &r); e != nil || r.Status != want {
			t.Fatalf("%s: %v", buf.String(), e)
		}
		buf.Reset()
		e = runEvidence(dir, nil, &buf, io.Discard)
		expected := fmt.Sprintf("Check: %s\nTree: %s\nCommand: %q\nReason: %s\n", want, r.Tree, r.Command, r.Reason)
		if buf.String() != expected || (e == nil) != (want == "passed") {
			t.Fatalf("terminal: %s; expected %s", buf.String(), expected)
		}
		return r
	}
	write := func(s string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(dir, "source"), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	check("not checked")
	write("abc")
	first := check("passed", "--", "sh", "-c", "test \"$(cat source)\" = abc")
	write("abd")
	if r := check("not checked"); r.Tree == first.Tree || !strings.Contains(r.Reason, "changed") {
		t.Fatal(r)
	}
	check("failed", "--", "sh", "-c", "exit 2")
	check("blocked", "--", "bydlak-nonexistent-fixture-cmd")
	check("not checked", "--", "sh", "-c", "echo different >source")
	if _, e := evidenceGit(dir, "add", "source"); e != nil {
		t.Fatal(e)
	}
	check("passed", "--", "true")
	write("changed again")
	check("not checked")
}
