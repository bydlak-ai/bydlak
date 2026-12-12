//go:build !codeintel

package codeintel

import (
	"context"
	"errors"
	"testing"
)

func TestStubHasNoEngine(t *testing.T) {
	ok, reason := Available()
	if ok || reason != "built without engine" {
		t.Fatalf("Available() = %v, %q; want false, %q", ok, reason, "built without engine")
	}
	if _, ok := EngineBlob(); ok {
		t.Fatal("EngineBlob reports a blob in an untagged build")
	}
	t.Setenv(EngineDirEnv, t.TempDir())
	if _, err := Extract(context.Background()); !errors.Is(err, ErrNoEngine) {
		t.Fatalf("Extract err = %v, want ErrNoEngine", err)
	}
}
