package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/bydlak-ai/bydlak/internal/core"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

type checkEvidence = core.CheckEvidence

var packagePath = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

func targetedGoCheck(root string, paths []string) []string {
	if len(paths) == 0 || len(paths) > 32 {
		return nil
	}
	if info, err := os.Lstat(filepath.Join(root, "go.mod")); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	var packages []string
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || resolved != filepath.Clean(path) {
			return nil
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || !filepath.IsLocal(rel) || filepath.Ext(rel) != ".go" || !packagePath.MatchString(rel) {
			return nil
		}
		pkg := filepath.Dir(rel)
		if pkg != "." {
			pkg = "./" + pkg
		}
		if strings.Contains(pkg, "...") {
			return nil
		}
		packages = append(packages, pkg)
	}
	slices.Sort(packages)
	return append([]string{"go", "test", "-count=1", "-timeout=60s"}, slices.Compact(packages)...)
}

func completionCapture(command, trustedRoot string) func(context.Context, string, core.CompletionScope) *core.CheckEvidence {
	var argv []string
	invalid := command != "" && (json.Unmarshal([]byte(command), &argv) != nil || len(argv) == 0 || argv[0] == "")
	return func(ctx context.Context, dir string, scope core.CompletionScope) *core.CheckEvidence {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		var r checkEvidence
		switch {
		case invalid:
			r = blockedEvidence(errors.New("BYDLAK_COMPLETION_CHECK must be a non-empty JSON argument array"))
		case len(argv) == 0 && (trustedRoot == "" || len(scope.Paths) == 0):
			r = readCheckEvidence(ctx, dir)
		default:
			root, err := evidenceGit(ctx, dir, "rev-parse", "--show-toplevel")
			canonical := strings.TrimSuffix(string(root), "\n")
			cwd, e := filepath.EvalSymlinks(dir)
			trusted, te := filepath.EvalSymlinks(trustedRoot)
			if err != nil || e != nil || te != nil || !filepath.IsAbs(trustedRoot) || trusted != canonical || cwd != canonical {
				r = blockedEvidence(errors.New("automatic checks require the explicitly trusted Git root"))
				break
			}
			args := argv
			if len(args) == 0 {
				args = targetedGoCheck(canonical, scope.Paths)
				if len(args) == 0 {
					r = readCheckEvidence(ctx, dir)
					break
				}
			}
			quoted := make([]string, len(args))
			for i, a := range args {
				quoted[i] = "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
			}
			if scope.AllowCommand == nil || !scope.AllowCommand(strings.Join(quoted, " ")) {
				r = blockedEvidence(errors.New("command not allowed unattended"))
				break
			}
			r, err = recordCheckEvidence(ctx, dir, args, io.Discard)
			if err != nil {
				r = blockedEvidence(err)
			}
		}
		return &r
	}
}

func evidenceGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	c.Dir = dir
	c.Env = append(c.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

func evidenceTree(ctx context.Context, root string) (string, error) {
	h := sha256.New()
	for _, args := range [][]string{{"rev-parse", "--verify", "HEAD"}, {"ls-files", "--stage", "-z"}} {
		b, e := evidenceGit(ctx, root, args...)
		if e != nil {
			return "", e
		}
		_, _ = fmt.Fprintf(h, "%d:", len(b))
		h.Write(b)
	}
	names, e := evidenceGit(ctx, root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if e != nil {
		return "", e
	}
	for _, name := range bytes.Split(names, []byte{0}) {
		if len(name) == 0 {
			continue
		}
		if e := ctx.Err(); e != nil {
			return "", e
		}
		path := filepath.Join(root, string(name))
		info, e := os.Lstat(path)
		_, _ = fmt.Fprintf(h, "%d:%s", len(name), name)
		if errors.Is(e, os.ErrNotExist) {
			_, _ = fmt.Fprint(h, "missing;")
			continue
		}
		if e != nil {
			return "", e
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("unsupported file type: %q", name)
		}
		f, e := os.Open(path)
		if e != nil {
			return "", e
		}
		content := sha256.New()
		_, e = io.Copy(content, f)
		_ = f.Close()
		if e != nil {
			return "", e
		}
		_, _ = fmt.Fprintf(h, "%o:%x;", info.Mode(), content.Sum(nil))
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

type evidenceSnapshot struct {
	root, location, tree string
}

func snapshotEvidence(ctx context.Context, dir string) (evidenceSnapshot, error) {
	gitpath, e := evidenceGit(ctx, dir, "rev-parse", "--absolute-git-dir")
	if e != nil {
		return evidenceSnapshot{}, e
	}
	root, e := evidenceGit(ctx, dir, "rev-parse", "--show-toplevel")
	if e != nil {
		return evidenceSnapshot{}, e
	}
	s := evidenceSnapshot{
		root:     strings.TrimSuffix(string(root), "\n"),
		location: filepath.Join(strings.TrimSuffix(string(gitpath), "\n"), "bydlak-check-v1.json"),
	}
	s.tree, e = evidenceTree(ctx, s.root)
	return s, e
}

func readCheckEvidence(ctx context.Context, dir string) checkEvidence {
	s, e := snapshotEvidence(ctx, dir)
	if e != nil {
		return blockedEvidence(e)
	}
	r := checkEvidence{Status: "not checked", Tree: s.tree}
	b, e := os.ReadFile(s.location)
	if errors.Is(e, os.ErrNotExist) {
		return r
	}
	if e != nil {
		return blockedEvidence(e)
	}
	var prev checkEvidence
	if e := json.Unmarshal(b, &prev); e != nil {
		return blockedEvidence(e)
	}
	if prev.Tree != s.tree {
		r.Reason = "tree changed since check"
		return r
	}
	switch prev.Status {
	case "passed", "failed", "blocked", "not checked":
		return prev
	default:
		return blockedEvidence(errors.New("invalid evidence status"))
	}
}

func blockedEvidence(err error) checkEvidence {
	return checkEvidence{Status: "blocked", Reason: err.Error()}
}

func recordCheckEvidence(ctx context.Context, dir string, argv []string, log io.Writer) (r checkEvidence, err error) {
	s, e := snapshotEvidence(ctx, dir)
	if e != nil {
		return r, e
	}
	r = checkEvidence{Tree: s.tree, Command: argv}
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = time.Second
	c.Dir = s.root
	c.Stdout = log
	c.Stderr = log
	e = c.Run()
	if ctx.Err() != nil {
		r.Status = "blocked"
		r.Reason = ctx.Err().Error()
		return r, nil
	}
	var exit *exec.ExitError
	switch {
	case e == nil:
		r.Status = "passed"
	case errors.As(e, &exit) && exit.ExitCode() >= 0:
		r.Status = "failed"
		r.Reason = e.Error()
	default:
		r.Status = "blocked"
		r.Reason = e.Error()
	}
	after, e := evidenceTree(ctx, s.root)
	if e != nil {
		return r, e
	}
	if after != s.tree {
		r.Tree = after
		r.Status = "not checked"
		r.Reason = "tree changed during check"
	}
	f, e := os.CreateTemp(filepath.Dir(s.location), ".bydlak-check-*")
	if e != nil {
		return r, e
	}
	defer func() { _ = os.Remove(f.Name()) }()
	e = json.NewEncoder(f).Encode(r)
	ce := f.Close()
	if e != nil {
		return r, e
	}
	if ce != nil {
		return r, ce
	}
	return r, os.Rename(f.Name(), s.location)
}

func runEvidence(dir string, args []string, out, log io.Writer) error {
	machine := len(args) > 0 && args[0] == "--json"
	if machine {
		args = args[1:]
	}
	if len(args) > 0 {
		if args[0] != "--" || len(args) < 2 {
			return errors.New("usage: bydlak evidence [--json] [-- COMMAND ARG...]")
		}
		args = args[1:]
	}
	var r checkEvidence
	var e error
	if len(args) == 0 {
		r = readCheckEvidence(context.Background(), dir)
	} else {
		r, e = recordCheckEvidence(context.Background(), dir, args, log)
		if e != nil {
			r = blockedEvidence(e)
		}
	}
	if machine {
		e = json.NewEncoder(out).Encode(r)
	} else {
		_, e = fmt.Fprintf(out, "Check: %s\nTree: %s\nCommand: %q\nReason: %s\n", r.Status, r.Tree, r.Command, r.Reason)
	}
	if e != nil {
		return e
	}
	if r.Status != "passed" {
		return fmt.Errorf("check: %s", r.Status)
	}
	return nil
}
