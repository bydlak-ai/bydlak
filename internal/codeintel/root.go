package codeintel

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/bydlak-ai/bydlak/internal/settings"
)

// Reasons the index is off for a folder.
const (
	ReasonDisabled       = "indexing is turned off"
	ReasonFolderDisabled = "indexing is turned off for this folder"
	ReasonNotGit         = "not a git repository"
)

// IndexRoot decides where, if anywhere, the workspace opened at dir is indexed
// (R5). It returns the root to index, or "" and the reason indexing is off.
//
//   - The global switch off turns indexing off everywhere.
//   - Inside a git work tree the root is the git toplevel, unless the
//     per-folder switch for that toplevel is off.
//   - Outside one, indexing is off unless AllFolders or the per-folder switch
//     for dir is on; then the root is dir itself.
func IndexRoot(dir string, cfg settings.CodeIntel) (root, reason string, err error) {
	if !cfg.IndexingEnabled() {
		return "", ReasonDisabled, nil
	}
	abs, err := workspaceDir(dir)
	if err != nil {
		return "", "", err
	}
	if top, ok := gitToplevel(abs); ok {
		if on, set := cfg.Folder(top); set && !on {
			return "", ReasonFolderDisabled, nil
		}
		return top, "", nil
	}
	on, set := cfg.Folder(abs)
	switch {
	case set && !on:
		return "", ReasonFolderDisabled, nil
	case set && on, cfg.AllFolders:
		return abs, "", nil
	}
	return "", ReasonNotGit, nil
}

// workspaceDir is dir made absolute with symlinks resolved, so one folder always
// maps to one engine, one cache directory and one settings key.
func workspaceDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("index root %s: %w", dir, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("index root %s: %w", dir, err)
	}
	return resolved, nil
}

// gitToplevel walks up from dir to the nearest directory holding a .git entry:
// a directory in a normal clone, a file in a linked worktree or submodule. It
// does not run git, so it works without git installed.
func gitToplevel(dir string) (string, bool) {
	for d := dir; ; {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d, true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

// RootKey is the short hash naming root's index cache directory.
func RootKey(root string) string {
	return settings.FolderKey(root)[:16]
}

// CacheDir is the index cache directory for root:
// <user cache>/bydlak/index/<sha16 of root>.
func CacheDir(root string) (string, error) {
	base, err := IndexCacheBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, RootKey(root)), nil
}
