package codeintel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/bydlak-ai/bydlak/internal/settings"
)

// writerLockFile is the engine's writer lock inside a workspace cache
// directory (KTD6). The engine takes it with flock, as this file does.
const writerLockFile = "writer.lock"

// ErrWriterLocked is returned by PurgeCache for a cache whose writer lock a
// running engine holds.
var ErrWriterLocked = errors.New("index cache is in use by a running Bydlak (its writer lock is held)")

// IndexCacheBase is the directory holding every workspace's index cache:
// <user cache>/bydlak/index.
func IndexCacheBase() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no user cache directory for the index: %w", err)
	}
	return filepath.Join(cache, "bydlak", "index"), nil
}

// WorkspaceFolder is the folder the per-folder switch and the cache are keyed
// by for the workspace opened at dir: the git toplevel inside a repository,
// otherwise dir itself, absolute with symlinks resolved. It ignores every
// switch, so it names the folder even while indexing is off for it.
func WorkspaceFolder(dir string) (string, error) {
	root, _, err := IndexRoot(dir, settings.CodeIntel{AllFolders: true})
	return root, err
}

// PurgeCache deletes one workspace cache directory. Unless force is set it
// refuses with ErrWriterLocked while an engine holds the writer lock, and it
// holds that lock itself while deleting so no engine starts writing there
// meanwhile (the engine's own eviction does the same, KTD16). It reports
// whether there was anything to delete.
func PurgeCache(dir string, force bool) (bool, error) {
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if !force {
		f, err := os.OpenFile(filepath.Join(dir, writerLockFile), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return false, err
		}
		defer func() { _ = f.Close() }()
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return false, ErrWriterLocked
			}
			return false, fmt.Errorf("lock %s: %w", dir, err)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, err
	}
	return true, nil
}

// PurgeAllCaches deletes every workspace cache under IndexCacheBase. Without
// force it skips the ones whose writer lock is held and returns them as
// busy; removed lists the deleted directories.
func PurgeAllCaches(force bool) (removed, busy []string, err error) {
	base, err := IndexCacheBase()
	if err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var errs []error
	for _, e := range entries {
		dir := filepath.Join(base, e.Name())
		if !e.IsDir() {
			if rerr := os.Remove(dir); rerr != nil {
				errs = append(errs, rerr)
			}
			continue
		}
		ok, perr := PurgeCache(dir, force)
		switch {
		case errors.Is(perr, ErrWriterLocked):
			busy = append(busy, dir)
		case perr != nil:
			errs = append(errs, perr)
		case ok:
			removed = append(removed, dir)
		}
	}
	return removed, busy, errors.Join(errs...)
}
