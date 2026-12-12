// Package codeintel carries Bydlak's code intelligence engine (ADR-0042).
//
// Release builds embed the platform's engine, zstd-compressed, behind the
// `codeintel` build tag (blob_codeintel.go). Untagged builds compile a stub
// (blob_stub.go) that reports the engine as unavailable, so `go build ./...`
// and `go install` work without a Rust toolchain.
//
// Extract writes the engine into the user cache under a directory named by its
// version and content hash. It writes to a fresh temp file in that directory
// and renames it into place, so concurrent extractions never collide and an
// engine file that is already running is never written in place.
package codeintel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// EngineDirEnv overrides the base directory engines are extracted under.
const EngineDirEnv = "BYDLAK_ENGINE_DIR"

const engineName = "bydlak-engine"

// ReasonNoEngine is the reason Available gives for an untagged build.
const ReasonNoEngine = "built without engine"

// ErrNoEngine is returned by Extract in a build without an embedded engine.
var ErrNoEngine = errors.New(ReasonNoEngine)

// Blob is an embedded engine: the zstd-compressed executable, the sha256 of
// the decompressed executable, the engine version and the GOOS/GOARCH it was
// built for.
type Blob struct {
	Zst     []byte
	SHA256  string
	Version string
	Target  string
}

// EngineBlob returns the embedded engine, and false in an untagged build.
func EngineBlob() (Blob, bool) { return embedded() }

// Available reports whether this binary carries a usable engine, and if not,
// why.
func Available() (bool, string) {
	b, ok := embedded()
	if !ok {
		return false, ReasonNoEngine
	}
	if err := b.check(); err != nil {
		return false, err.Error()
	}
	return true, ""
}

// Extract writes the embedded engine to the cache, or reuses a copy whose hash
// matches, and returns its path. Callers run it before every engine start: it
// verifies the cached file's hash each time.
func Extract(ctx context.Context) (string, error) {
	b, ok := embedded()
	if !ok {
		return "", ErrNoEngine
	}
	base, err := BaseDir()
	if err != nil {
		return "", err
	}
	return extract(ctx, base, b)
}

// BaseDir is the directory engines are extracted under: $BYDLAK_ENGINE_DIR,
// else <user cache>/bydlak/engine. It never falls back to the temp dir, which
// may be mounted noexec.
func BaseDir() (string, error) {
	if dir := os.Getenv(EngineDirEnv); dir != "" {
		return dir, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no user cache directory for the engine (set %s): %w", EngineDirEnv, err)
	}
	return filepath.Join(cache, "bydlak", "engine"), nil
}

func (b Blob) check() error {
	if len(b.SHA256) != sha256.Size*2 {
		return fmt.Errorf("embedded engine has a malformed sha256 %q", b.SHA256)
	}
	if _, err := hex.DecodeString(b.SHA256); err != nil {
		return fmt.Errorf("embedded engine has a malformed sha256 %q", b.SHA256)
	}
	if b.Version == "" || b.Version == "." || b.Version == ".." || strings.ContainsAny(b.Version, `/\`) {
		return fmt.Errorf("embedded engine has a malformed version %q", b.Version)
	}
	if host := runtime.GOOS + "/" + runtime.GOARCH; b.Target != "" && b.Target != host {
		return fmt.Errorf("embedded engine is built for %s, not %s", b.Target, host)
	}
	return nil
}

// extract places b under base/<version>-<sha8>/bydlak-engine.
//
// A cached file whose hash or mode is wrong is replaced by a fresh extraction
// renamed over it, never rewritten in place: rename swaps the directory entry,
// so a process still running the old inode is untouched (macOS kills a process
// whose executable pages change under it).
func extract(ctx context.Context, base string, b Blob) (string, error) {
	if err := b.check(); err != nil {
		return "", err
	}
	dir := filepath.Join(base, b.Version+"-"+b.SHA256[:8])
	final := filepath.Join(dir, engineName)
	if intact(final, b.SHA256) {
		return final, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("engine cache %s is not writable: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+engineName+"-*.tmp")
	if err != nil {
		return "", fmt.Errorf("engine cache %s is not writable: %w", dir, err)
	}
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return "", fmt.Errorf("engine decompressor: %w", err)
	}
	defer dec.Close()
	if err := dec.Reset(bytes.NewReader(b.Zst)); err != nil {
		return "", fmt.Errorf("embedded engine is corrupt: %w", err)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(ctxWriter{ctx, tmp}, h), dec); err != nil {
		return "", fmt.Errorf("extract engine to %s: %w", dir, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != b.SHA256 {
		return "", fmt.Errorf("embedded engine is corrupt: sha256 %s, want %s", got, b.SHA256)
	}
	if err := tmp.Chmod(0o755); err != nil {
		return "", fmt.Errorf("extract engine to %s: %w", dir, err)
	}
	if err := tmp.Sync(); err != nil {
		return "", fmt.Errorf("extract engine to %s: %w", dir, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("extract engine to %s: %w", dir, err)
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return "", fmt.Errorf("extract engine to %s: %w", dir, err)
	}
	done = true
	return final, nil
}

// intact reports whether path is an executable regular file with the given
// sha256.
func intact(path, want string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 != 0o111 {
		return false
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == want
}

// ctxWriter stops a long write when the context is cancelled.
type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (c ctxWriter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.w.Write(p)
}
