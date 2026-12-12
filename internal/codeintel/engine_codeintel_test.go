//go:build codeintel

package codeintel

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"testing"
	"time"
)

// TestEmbeddedEngineStarts extracts the real embedded engine, asks it hello
// over stdio and checks it exits cleanly once stdin closes.
func TestEmbeddedEngineStarts(t *testing.T) {
	if ok, reason := Available(); !ok {
		t.Fatalf("engine unavailable in a codeintel build: %s", reason)
	}
	b, _ := EngineBlob()
	t.Setenv(EngineDirEnv, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	path, err := Extract(ctx)
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(ctx, path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", path, err)
	}
	if _, err := fmt.Fprintln(stdin, `{"jsonrpc":"2.0","id":1,"method":"bydlak/hello"}`); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read hello reply: %v", err)
	}
	var reply struct {
		ID     int `json:"id"`
		Result struct {
			Protocol      int    `json:"protocol"`
			EngineVersion string `json:"engine_version"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		t.Fatalf("decode %q: %v", line, err)
	}
	if reply.ID != 1 || reply.Result.Protocol < 1 || reply.Result.EngineVersion != b.Version {
		t.Fatalf("hello reply %s; want id 1, protocol >= 1, engine_version %s", line, b.Version)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("engine did not exit cleanly on stdin EOF: %v", err)
	}
}
