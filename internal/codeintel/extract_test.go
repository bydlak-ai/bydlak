package codeintel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/klauspost/compress/zstd"
)

var fakeEngine = []byte("#!/bin/sh\necho fake engine\n")

func testBlob(t *testing.T, raw []byte) Blob {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return Blob{
		Zst:     enc.EncodeAll(raw, nil),
		SHA256:  hex.EncodeToString(sum[:]),
		Version: "0.1.0",
		Target:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}

func inode(t *testing.T, path string) (uint64, int64) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino, fi.ModTime().UnixNano()
}

func TestExtractWritesExecutableThenReuses(t *testing.T) {
	base := t.TempDir()
	b := testBlob(t, fakeEngine)
	path, err := extract(context.Background(), base, b)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "0.1.0-"+b.SHA256[:8], engineName)
	if path != want {
		t.Fatalf("path = %s, want %s", path, want)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o111 != 0o111 {
		t.Fatalf("mode = %v, want executable", fi.Mode())
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, fakeEngine) {
		t.Fatalf("content = %q", got)
	}
	ino1, mtime1 := inode(t, path)

	again, err := extract(context.Background(), base, b)
	if err != nil || again != path {
		t.Fatalf("second extract = %s, %v", again, err)
	}
	ino2, mtime2 := inode(t, path)
	if ino1 != ino2 || mtime1 != mtime2 {
		t.Fatalf("second extract rewrote the file: inode %d->%d mtime %d->%d", ino1, ino2, mtime1, mtime2)
	}
	assertNoTemps(t, filepath.Dir(path))
}

func TestExtractConcurrent(t *testing.T) {
	base := t.TempDir()
	b := testBlob(t, bytes.Repeat([]byte("engine bytes "), 1<<16))
	const n = 8
	var wg sync.WaitGroup
	paths := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() { paths[i], errs[i] = extract(context.Background(), base, b) })
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("extract %d: %v", i, errs[i])
		}
		if paths[i] != paths[0] {
			t.Fatalf("paths differ: %s vs %s", paths[i], paths[0])
		}
	}
	if !intact(paths[0], b.SHA256) {
		t.Fatal("extracted file does not match its hash")
	}
	entries, err := os.ReadDir(filepath.Dir(paths[0]))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != engineName {
		t.Fatalf("dir holds %v, want only %s", entries, engineName)
	}
}

func TestExtractReplacesMismatchByRename(t *testing.T) {
	base := t.TempDir()
	b := testBlob(t, fakeEngine)
	dir := filepath.Join(base, "0.1.0-"+b.SHA256[:8])
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	final := filepath.Join(dir, engineName)
	stale := []byte("#!/bin/sh\necho stale engine, maybe still running\n")
	if err := os.WriteFile(final, stale, 0o755); err != nil {
		t.Fatal(err)
	}
	// Hold the old file open, as a running engine holds its executable.
	old, err := os.Open(final)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = old.Close() }()
	oldIno, _ := inode(t, final)

	path, err := extract(context.Background(), base, b)
	if err != nil {
		t.Fatal(err)
	}
	newIno, _ := inode(t, path)
	if newIno == oldIno {
		t.Fatal("mismatching file was rewritten in place (same inode)")
	}
	if !intact(path, b.SHA256) {
		t.Fatal("replacement does not match its hash")
	}
	// The old inode still holds the old bytes: nothing wrote into it.
	got, err := io.ReadAll(old)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, stale) {
		t.Fatalf("old inode changed: %q", got)
	}
	assertNoTemps(t, dir)
}

func TestExtractReplacesNonExecutable(t *testing.T) {
	base := t.TempDir()
	b := testBlob(t, fakeEngine)
	path, err := extract(context.Background(), base, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := extract(context.Background(), base, b); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm()&0o111 != 0o111 {
		t.Fatalf("mode = %v, want executable", fi.Mode())
	}
}

func TestExtractHonoursEngineDirEnv(t *testing.T) {
	base := filepath.Join(t.TempDir(), "engines")
	t.Setenv(EngineDirEnv, base)
	got, err := BaseDir()
	if err != nil || got != base {
		t.Fatalf("BaseDir = %s, %v; want %s", got, err, base)
	}
	path, err := extract(context.Background(), got, testBlob(t, fakeEngine))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, base+string(filepath.Separator)) {
		t.Fatalf("path %s not under %s", path, base)
	}
}

func TestBaseDirDefaultsToUserCache(t *testing.T) {
	t.Setenv(EngineDirEnv, "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no user cache dir:", err)
	}
	got, err := BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cache, "bydlak", "engine"); got != want {
		t.Fatalf("BaseDir = %s, want %s", got, want)
	}
}

func TestExtractUnwritableCache(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })
	_, err := extract(context.Background(), filepath.Join(ro, "engine"), testBlob(t, fakeEngine))
	if err == nil {
		t.Fatal("extract into a read-only dir succeeded")
	}
	if !strings.Contains(err.Error(), "not writable") || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("error %q should say the cache is not writable and wrap a permission error", err)
	}
}

func TestExtractRejectsCorruptBlob(t *testing.T) {
	base := t.TempDir()
	b := testBlob(t, fakeEngine)
	b.SHA256 = strings.Repeat("0", 64)
	if _, err := extract(context.Background(), base, b); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("err = %v, want corrupt", err)
	}
	assertNoTemps(t, filepath.Join(base, "0.1.0-00000000"))
}

func TestExtractRejectsBadMetadata(t *testing.T) {
	for name, mut := range map[string]func(*Blob){
		"short sha":      func(b *Blob) { b.SHA256 = "abc" },
		"version escape": func(b *Blob) { b.Version = "../x" },
		"empty version":  func(b *Blob) { b.Version = "" },
		"other target":   func(b *Blob) { b.Target = "plan9/mips" },
	} {
		t.Run(name, func(t *testing.T) {
			b := testBlob(t, fakeEngine)
			mut(&b)
			if _, err := extract(context.Background(), t.TempDir(), b); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}
