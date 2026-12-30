package codingspec

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
)

// errWalkStop aborts a walkTree early without error (e.g. a result limit hit).
var errWalkStop = errors.New("walk stopped")

// walkTree is the one gitignore-aware traversal behind find and grep's native
// fallback: a deterministic sorted DFS under root calling fn for every
// non-ignored entry with its absolute path, slash-separated root-relative
// path, and directory flag. .git directories are always skipped, symlinks are
// visited but never followed, unreadable directories are skipped, and
// .gitignore files above root (up to the enclosing repo root) are honored.
// fn may return errWalkStop to end the walk cleanly.
//
// Entries blocked by agent-ignore files (see pathGuard) are skipped like
// ignored ones, and a symlink whose target is blocked is skipped too. A
// directory's agent-ignore files are read only when its listing contains
// one, so a tree without them pays no extra syscalls. g may be nil.
func walkTree(ctx context.Context, g *pathGuard, root string, fn func(abs, rel string, isDir bool) error) error {
	m := &ignoreMatcher{}
	loadAncestorIgnores(m, root)
	// The block matcher works on canonical paths, as the Policy does; cdir
	// tracks dir's canonical spelling alongside it.
	canonRoot := canonPath(root)
	bm := g.matcherAbove(canonRoot)

	var walk func(dir, cdir, rel string) error
	walk = func(dir, cdir, rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if m.push(dir) {
			defer m.pop()
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			return nil // unreadable directories are skipped, not fatal
		}
		sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
		if g != nil && hasBlockFile(ents) && bm.pushDir(cdir, entryNames(ents)) {
			defer bm.pop()
		}
		for _, e := range ents {
			name := e.Name()
			isDir := e.IsDir()
			if name == ".git" && isDir {
				continue
			}
			abs := filepath.Join(dir, name)
			childRel := name
			if rel != "" {
				childRel = rel + "/" + name
			}
			if m.ignored(abs, isDir) {
				continue
			}
			cabs := filepath.Join(cdir, name)
			if bm.active() && bm.blocked(cabs, isDir) {
				continue
			}
			if e.Type()&fs.ModeSymlink != 0 && g.blocked(abs) {
				continue
			}
			if err := fn(abs, childRel, isDir); err != nil {
				return err
			}
			if isDir {
				if err := walk(abs, cabs, childRel); err != nil {
					return err
				}
			}
		}
		return nil
	}
	err := walk(root, canonRoot, "")
	if errors.Is(err, errWalkStop) {
		return nil
	}
	return err
}

// hasBlockFile reports whether a directory listing contains an agent-ignore
// file.
func hasBlockFile(ents []os.DirEntry) bool {
	for _, e := range ents {
		if !e.IsDir() && isBlockFileName(e.Name()) {
			return true
		}
	}
	return false
}

// isBlockFileName reports whether name is an agent-ignore file name. Case is
// ignored: on a case-insensitive volume (the macOS default) `.CursorIgnore`
// is the same file as `.cursorignore`, and the policy reads it as such.
func isBlockFileName(name string) bool {
	return slices.ContainsFunc(codeintel.BlockFiles, func(b string) bool { return strings.EqualFold(b, name) })
}

func entryNames(ents []os.DirEntry) []string {
	names := make([]string, len(ents))
	for i, e := range ents {
		names[i] = e.Name()
	}
	return names
}
