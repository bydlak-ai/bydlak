package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type checkEvidence struct {
	Status  string   `json:"status"`
	Tree    string   `json:"tree,omitempty"`
	Command []string `json:"command,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

func evidenceGit(dir string, args ...string) ([]byte, error) {
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

func evidenceTree(root string) (string, error) {
	h := sha256.New()
	for _, args := range [][]string{{"rev-parse", "--verify", "HEAD"}, {"ls-files", "--stage", "-z"}} {
		b, e := evidenceGit(root, args...)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(h, "%d:", len(b))
		h.Write(b)
	}
	names, e := evidenceGit(root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if e != nil {
		return "", e
	}
	for _, name := range bytes.Split(names, []byte{0}) {
		if len(name) == 0 {
			continue
		}
		path := filepath.Join(root, string(name))
		info, e := os.Lstat(path)
		fmt.Fprintf(h, "%d:%s", len(name), name)
		if errors.Is(e, os.ErrNotExist) {
			fmt.Fprint(h, "missing;")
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
		f.Close()
		if e != nil {
			return "", e
		}
		fmt.Fprintf(h, "%o:%x;", info.Mode(), content.Sum(nil))
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func evidenceResult(dir string, argv []string, log io.Writer) (r checkEvidence, err error) {
	gitpath, e := evidenceGit(dir, "rev-parse", "--absolute-git-dir")
	if e != nil {
		return r, e
	}
	loc := filepath.Join(strings.TrimSuffix(string(gitpath), "\n"), "bydlak-check-v1.json")
	root, e := evidenceGit(dir, "rev-parse", "--show-toplevel")
	if e != nil {
		return r, e
	}
	dir = strings.TrimSuffix(string(root), "\n")
	tree, e := evidenceTree(dir)
	if e != nil {
		return r, e
	}
	r = checkEvidence{Status: "not checked", Tree: tree}
	if len(argv) == 0 {
		b, e := os.ReadFile(loc)
		if errors.Is(e, os.ErrNotExist) {
			return r, nil
		}
		if e != nil {
			return r, e
		}
		var prev checkEvidence
		if e = json.Unmarshal(b, &prev); e != nil {
			return r, e
		}
		if prev.Tree != tree {
			r.Reason = "tree changed since check"
			return r, nil
		}
		switch prev.Status {
		case "passed", "failed", "blocked", "not checked":
			return prev, nil
		}
		return r, fmt.Errorf("invalid evidence status")
	}
	r.Command = argv
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = dir
	c.Stdout = log
	c.Stderr = log
	e = c.Run()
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
	after, e := evidenceTree(dir)
	if e != nil {
		return r, e
	}
	if after != tree {
		r.Tree = after
		r.Status = "not checked"
		r.Reason = "tree changed during check"
	}
	f, e := os.CreateTemp(filepath.Dir(loc), ".bydlak-check-*")
	if e != nil {
		return r, e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(r)
	ce := f.Close()
	if e != nil {
		return r, e
	}
	if ce != nil {
		return r, ce
	}
	return r, os.Rename(f.Name(), loc)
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
	r, e := evidenceResult(dir, args, log)
	if e != nil {
		r = checkEvidence{Status: "blocked", Reason: e.Error()}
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
