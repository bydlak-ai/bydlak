package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/bydlak-ai/bydlak/internal/managedskills"
)

func printSkillsHelp(w io.Writer) {
	_, _ = fmt.Fprintln(w, `Usage:
  bydlak [--workspace dir] skills list
  bydlak [--workspace dir] skills install [--global] --branch <branch> <name> <checkout-or-https-url>
  bydlak [--workspace dir] skills {pin|unpin|rollback} [--global] <name>

Without --global, changes apply only to the current Git checkout. Source
paths are relative to the invocation directory. Public HTTPS Git URLs are
also supported. Only the selected branch's committed root SKILL.md is read;
no checkout changes, submodules, or hooks.
List shows cached managed revisions, including shadowed global installs.
Rollback restores the previous revision and pins it. Set
BYDLAK_SKILLS_AUTO_UPDATE=false to skip startup checks.`)
}

func runSkills(ctx context.Context, workspace, agentDir string, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printSkillsHelp(out)
		return nil
	}
	command := args[0]
	fs := flag.NewFlagSet("skills "+command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var global bool
	var branch string
	switch command {
	case "list":
	case "install", "pin", "unpin", "rollback":
		fs.BoolVar(&global, "global", false, "")
		if command == "install" {
			fs.StringVar(&branch, "branch", "", "")
		}
	default:
		return fmt.Errorf("skills: unknown command %q", command)
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printSkillsHelp(out)
			return nil
		}
		return fmt.Errorf("skills %s: %w", command, err)
	}
	rest := fs.Args()
	var source string
	switch command {
	case "list":
		if len(rest) != 0 {
			return errors.New("skills list: expected no arguments")
		}
	case "install":
		if branch == "" || len(rest) != 2 || rest[1] == "" {
			return errors.New("skills install: expected --branch <branch> <name> <checkout-or-https-url>")
		}
		if managedskills.IsRemoteSource(rest[1]) {
			source = rest[1]
		} else {
			if strings.Contains(rest[1], "://") {
				return errors.New("skills install: expected a checkout path or public HTTPS URL without credentials, query, or fragment")
			}
			var err error
			source, err = filepath.Abs(rest[1])
			if err != nil {
				return err
			}
		}
	default:
		if len(rest) != 1 {
			return fmt.Errorf("skills %s: expected <name>", command)
		}
	}
	var scope string
	if !global {
		if workspace == "" {
			workspace = "."
		}
		info, err := os.Stat(workspace)
		if err != nil {
			return fmt.Errorf("skills workspace: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("skills workspace: %q is not a directory", workspace)
		}
		scope, err = managedskills.CheckoutRoot(ctx, workspace)
		if err != nil && command != "list" {
			return fmt.Errorf("skills %s: not in a Git checkout; select --global for global scope: %w", command, err)
		}
	}
	store, err := managedskills.OpenPrivate(agentDir, command == "install")
	if command == "list" && errors.Is(err, os.ErrNotExist) {
		return printSkillList(out, nil)
	}
	if err != nil {
		return fmt.Errorf("managed skills store: %w", err)
	}
	defer func() { _ = store.Close() }()
	switch command {
	case "list":
		entries, err := store.List(ctx, scope)
		if err != nil {
			return err
		}
		return printSkillList(out, entries)
	case "install":
		return store.Install(ctx, scope, rest[0], source, branch)
	case "pin", "unpin":
		return store.Pin(ctx, scope, rest[0], command == "pin")
	case "rollback":
		return store.Rollback(ctx, scope, rest[0])
	}
	return nil
}

func printSkillList(out io.Writer, entries []managedskills.Entry) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tSTATUS\tSCOPE\tSOURCE\tBRANCH\tREVISION\tPINNED\tLAST CHECK\tLAST UPDATE")
	seen := map[string]bool{}
	for _, entry := range entries {
		status := "effective"
		if seen[entry.Name] {
			status = "shadowed"
		}
		seen[entry.Name] = true
		scope := "global"
		if entry.Scope != "" {
			scope = fmt.Sprintf("checkout:%q", entry.Scope)
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%q\t%s\t%s\t%t\t%s\t%s\n", entry.Name, status, scope, entry.Source, entry.Branch, entry.Revision, entry.Pinned, entry.Checked, entry.Updated)
	}
	return w.Flush()
}
