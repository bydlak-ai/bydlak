package codingspec

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

type UndoArgs struct {
	Path  string `json:"path,omitempty" desc:"Select the repository owning this path. Defaults to the working directory."`
	Apply string `json:"apply,omitempty" desc:"Omit to preview. To apply, pass the exact token from the preview."`
}

type undoJournal struct {
	commit, token string
	entries       map[string]undoEntry
}

type undoEntry struct {
	before   []byte
	created  bool
	after    [32]byte
	info     os.FileInfo
	index    string
	conflict bool
}

func undoSpec(cp *checkpointer) tool.Spec {
	spec := tool.NewSpec("undo", "Preview reversal of this session's recorded write/edit operations in one repository. Review the paths before applying with the returned token. Conflicts block the entire plan. Never resets the index or sweeps untracked files. Shell changes and old checkpoints without ownership records are not reverted.", false, cp.restore)
	// Undo's arguments name no file, so its footprint stays unbounded for
	// scheduling. An apply token additionally reports the files its plan
	// restores, which is how the ignore-file approval gate (KTD10) sees that
	// an undo would rewrite an ignore file.
	return tool.WithAccess(spec, func(a UndoArgs) core.AccessSet {
		return core.AccessSet{Unknown: true, Writes: cp.planPaths(a.Apply)}
	})
}

// planPaths reports the files the undo plan behind an apply token would
// restore or remove: every journal entry of the repository whose current
// token it is. Tokens are random and replaced on every recorded mutation, so
// a token names exactly one plan; an empty, stale or unknown token reports
// nothing (the handler refuses it as stale anyway).
func (c *checkpointer) planPaths(token string) []string {
	if token == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, j := range c.journal {
		if j != nil && j.token == token {
			return slices.Sorted(maps.Keys(j.entries))
		}
	}
	return nil
}

func (c *checkpointer) indexEntry(ctx context.Context, repo, path string) (string, error) {
	rel, err := filepath.Rel(repo, path)
	if err != nil || !filepath.IsLocal(rel) || strings.EqualFold(strings.Split(rel, string(filepath.Separator))[0], ".git") {
		return "", fmt.Errorf("not a worktree file")
	}
	return c.git(ctx, repo, nil, "--literal-pathspecs", "ls-files", "--stage", "-z", "--", rel)
}

// Track immediate preimages, not a diff of the shared checkout. A later write
// cannot absorb an intervening user's edit into an earlier undo operation.
func (c *checkpointer) prepareWrite(ctx context.Context, abs string, after []byte) func() bool {
	repo, ok := c.repoForTarget(ctx, abs)
	if !ok || !c.ensureRepo(ctx, repo) {
		return nil
	}
	path := tool.ResourceKey(abs)
	info, err := os.Lstat(abs)
	created := os.IsNotExist(err)
	if !created && (err != nil || !info.Mode().IsRegular()) {
		return nil
	}
	idx, err := c.indexEntry(ctx, repo, path)
	if err != nil {
		return nil
	}
	var before []byte
	if !created {
		before, err = os.ReadFile(path)
		if err != nil {
			return nil
		}
	}
	c.mu.Lock()
	j := c.journal[repo]
	c.mu.Unlock()
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if j == nil || c.journal[repo] != j {
			return false
		}
		e, seen := j.entries[path]
		if !seen {
			e = undoEntry{before: before, created: created, index: idx}
		} else if created || !os.SameFile(e.info, info) || e.info.Mode() != info.Mode() || e.after != sha256.Sum256(before) || e.index != idx {
			e.conflict = true
		}
		post, err := os.Lstat(path)
		if err != nil || !post.Mode().IsRegular() || (!created && !os.SameFile(info, post)) {
			e.conflict = true
		}
		e.info = post
		e.after = sha256.Sum256(after)
		j.entries[path] = e
		j.token = rand.Text()
		return !e.conflict
	}
}

func (c *checkpointer) restore(ctx context.Context, a UndoArgs) (string, error) {
	repo, err := c.repoForArg(ctx, a.Path)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	j := c.journal[repo]
	if j == nil || len(j.entries) == 0 {
		c.mu.Unlock()
		return "", fmt.Errorf("no attributed write/edit operations to undo in %s; no files changed", repo)
	}
	paths := slices.Sorted(maps.Keys(j.entries))
	token := j.token
	c.mu.Unlock()
	// Writers acquire the file lock before the checkpointer lock.
	for _, path := range paths {
		unlock := lockMutation(path)
		defer unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ref, err := c.git(ctx, repo, nil, "rev-parse", "--verify", c.sessionRef(ctx))
	if err != nil || strings.TrimSpace(ref) != j.commit || c.journal[repo] != j || token != j.token || (a.Apply != "" && a.Apply != token) {
		return "", fmt.Errorf("stale undo plan; preview again")
	}
	var plan strings.Builder
	conflicts := false
	// Undo never writes into a path an agent-ignore file blocks (ADR-0043):
	// such an entry is refused and left in the journal, and the rest of the
	// plan proceeds. It can only exist when the ignore file appeared after
	// the write, because write and edit refuse blocked paths.
	excluded := map[string]error{}
	for _, path := range paths {
		if err := c.guard.check(path, path); err != nil {
			excluded[path] = err
		}
	}
	for _, path := range paths {
		if err, ok := excluded[path]; ok {
			fmt.Fprintf(&plan, "skip %q: %v; undo will not restore it\n", path, err)
			continue
		}
		e := j.entries[path]
		err := c.checkUndoPath(ctx, repo, path, e, false)
		action := "restore previous bytes"
		if e.created {
			action = "remove created file"
		}
		if err != nil {
			action = "CONFLICT"
			conflicts = true
		}
		fmt.Fprintf(&plan, "%s %q\n", action, path)
	}
	if conflicts {
		return "", fmt.Errorf("undo blocked; no files changed:\n%s", plan.String())
	}
	if a.Apply == "" {
		return plan.String() + "Apply token: " + token, nil
	}
	for _, path := range paths {
		if _, ok := excluded[path]; ok {
			continue
		}
		e := j.entries[path]
		err = c.checkUndoPath(ctx, repo, path, e, true)
		if err != nil {
			return "", fmt.Errorf("undo stopped at %q; earlier paths may have been restored: %w", path, err)
		}
		delete(j.entries, path)
		j.token = rand.Text()
	}
	return "Applied undo:\n" + plan.String(), nil
}

// Verify through the same file descriptor used for writing. Do not truncate or
// recreate a path on open: another process may have replaced it since preview.
func (c *checkpointer) checkUndoPath(ctx context.Context, repo, path string, e undoEntry, apply bool) error {
	idx, err := c.indexEntry(ctx, repo, path)
	if err != nil {
		return err
	}
	conflict := fmt.Errorf("conflicting change at %q", path)
	if e.conflict || idx != e.index || tool.ResourceKey(path) != path {
		return conflict
	}
	info, err := os.Lstat(path)
	if err != nil || !os.SameFile(e.info, info) || e.info.Mode() != info.Mode() {
		return conflict
	}
	flag := os.O_RDONLY
	if apply && !e.created {
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(path, flag, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err = f.Stat()
	if err != nil || !os.SameFile(e.info, info) || e.info.Mode() != info.Mode() {
		return conflict
	}
	if !e.created {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Nlink != 1 {
			return conflict
		}
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if !slices.Equal(h.Sum(nil), e.after[:]) {
		return conflict
	}
	if !apply {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.created {
		info, err = os.Lstat(path)
		if err != nil || !os.SameFile(e.info, info) {
			return conflict
		}
		return os.Remove(path)
	}
	if _, err := f.WriteAt(e.before, 0); err != nil {
		return err
	}
	return f.Truncate(int64(len(e.before)))
}

func (c *checkpointer) repoForArg(ctx context.Context, path string) (string, error) {
	target := c.root
	if strings.TrimSpace(path) != "" {
		abs, err := tool.Resolve(c.root, path)
		if err != nil {
			return "", err
		}
		target = abs
	}
	if repo, ok := c.repoForTarget(ctx, target); ok {
		return repo, nil
	}
	return "", fmt.Errorf("%s is not inside a git repository", target)
}
