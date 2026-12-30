// Package codingspec declares pi's coding toolset: argument structs, handlers,
// and metadata, rooted at a working directory (a starting point, not a
// boundary — paths resolve anywhere, see tool.Resolve), except that paths the
// workspace's agent-ignore files block are refused or skipped (guard.go). It
// compiles standalone (no dependency on the generated schemas) so the schema
// generator can reflect the arg types without a bootstrap cycle. The assembler
// in package coding pairs each spec here with its generated schema.
//
// This is the Go port of pi's coding-agent tools. Each handler reproduces pi's
// model-facing output faithfully — the result text is itself part of pi's
// intelligence. Deliberate divergences are documented where they live: edit's
// matcher, errors, and result snippet (editdiff.go, edit.go) and bash's
// background jobs (job.go) extend pi rather than port it.
package codingspec

import (
	"github.com/bydlak-ai/bydlak/internal/browser"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

// InspectSpecs is an explicit capability list, independent of parallel-safety metadata.
// Like Specs, its tools enforce root's agent-ignore files (see guardFor).
func InspectSpecs(root string) []tool.Spec {
	return []tool.Spec{lsSpec(root), readSpec(root, newReadLedger()), findSpec(root), grepSpec(root, true)}
}

// Specs returns the coding tool specs with handlers bound to root (the session's
// working directory). The generator passes "" because it only reflects ArgSample
// types; the assembler passes the real cwd.
func Specs(root string) []tool.Spec { return SpecsWith(root, nil) }

// SpecsWith is Specs with a change notifier: after write, edit and an undo
// apply it hears the changed paths, after bash a rescan hint (KTD15). A nil
// notifier sends nothing.
func SpecsWith(root string, changes ChangeNotifier) []tool.Spec {
	// One agent-ignore policy per workspace root (ADR-0043): every tool bound
	// to root, here, in InspectSpecs, in delegated children and in bydlak mcp,
	// gets its guard from guardFor(root), which hands out one shared pathGuard
	// per root, so they all refuse and skip the same paths.
	//
	// One ledger per toolset: the top-level session and each delegated child
	// assemble their own Specs, so none shares another's read history. The
	// ledger's memory is scoped to the current turn (see readLedger.reconcile).
	ledger := newReadLedger()
	// One job supervisor per toolset, but the job table itself is the shared
	// per-workspace directory on disk (see job.go), so a delegated child or a
	// restarted bydlak sees the same jobs.
	jobs := newJobSupervisor(root)
	// One checkpointer per toolset: it snapshots the workspace to a git ref
	// before the first mutation of each turn, so undo has a restore point.
	cp := newCheckpointer(root)
	// One browser per workspace: a real Chromium, launched lazily on first use
	// and torn down after idle (browser.idleTimeout), so a session that never
	// browses pays nothing and one that goes quiet leaks no process. Headless
	// by default, with a persistent profile and per-tab live panels (the
	// "Browser" panels ARE the windows); BYDLAK_BROWSER_HEADFUL additionally
	// opens a real window. Policy lives in browser.ConfigFor. Shared across
	// toolsets: the persistent profile admits one Chrome, so every session in
	// the workspace looks through the same browser (and the same live panels)
	// rather than racing for the profile lock.
	br := browser.Shared(browser.ConfigFor(root))
	return []tool.Spec{
		lsSpec(root),
		readSpec(root, ledger),
		findSpec(root),
		grepSpec(root, false),
		withChangeNotice(writeSpec(root, ledger, cp), changes, pathArg(root)),
		withChangeNotice(editSpec(root, ledger, cp), changes, pathArg(root)),
		withChangeNotice(bashSpec(root, jobs, cp), changes, rescanHint),
		awaitSpec(jobs),
		jobsSpec(jobs),
		fetchSpec(),
		browserSpec(root, br),
		showSpec(root),
		uiSpec(),
		changesSpec(cp),
		withChangeNotice(undoSpec(cp), changes, undoPaths(cp)),
	}
}
