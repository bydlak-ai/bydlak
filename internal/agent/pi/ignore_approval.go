package pi

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/ports"
)

// IgnoreFileApprovalPolicy is the always-on gate on the agent changing an
// ignore file (R17, KTD10). A write, edit or undo whose target's basename, at
// any depth, is an agent-ignore file (codeintel.BlockFiles) or an index-only
// file (codeintel.IndexFiles) waits for the developer's approval when a human
// can answer this session (ports.HumanApproverPresent), and is denied at once
// everywhere else: scheduler wakes, missions, delegated children, unattended
// one-shot runs and any session whose door declared nothing.
//
// Undo's arguments name no file, so for undo the policy reads the files the
// apply token's plan restores from the tool runtime's access footprint
// (ports.AccessOf), which the undo tool fills from its checkpointer.
type IgnoreFileApprovalPolicy struct {
	// Tools is the runtime the calls dispatch to; nil checks write and edit
	// by their path argument only.
	Tools ports.ToolRuntime
}

var _ ports.ContextApprovalPolicy = IgnoreFileApprovalPolicy{}

// ignoreGatedTools are the tools that can create, change, delete or restore a
// file by name.
var ignoreGatedTools = map[string]bool{"write": true, "edit": true, "undo": true}

// Requires answers for callers without a context: an ignore-file target
// always requires approval.
func (p IgnoreFileApprovalPolicy) Requires(call core.ToolCall) (string, bool) {
	name, ok := p.ignoreTarget(call)
	if !ok {
		return "", false
	}
	return askReason(call.Name, name), true
}

// Decide asks when a human can answer and denies otherwise.
func (p IgnoreFileApprovalPolicy) Decide(ctx context.Context, call core.ToolCall) ports.ApprovalVerdict {
	name, ok := p.ignoreTarget(call)
	if !ok {
		return ports.ApprovalVerdict{}
	}
	if ports.HumanApproverPresent(ctx) {
		return ports.ApprovalVerdict{Decision: ports.ApprovalAsk, Reason: askReason(call.Name, name)}
	}
	return ports.ApprovalVerdict{Decision: ports.ApprovalDeny, Reason: denyReason(call.Name, name)}
}

func askReason(tool, name string) string {
	return "the " + tool + " tool would change " + name + ", an ignore file that controls what the agent can see"
}

func denyReason(tool, name string) string {
	return "denied: the " + tool + " tool would change " + name + ", an ignore file that controls what the agent can see. " +
		"A developer must approve this change, and nobody can approve it in this session. " +
		"Do not retry it here; ask the developer to make or approve the change, and continue with the rest of the task."
}

// ignoreTarget returns the basename of the first ignore file the call would
// write, if any.
func (p IgnoreFileApprovalPolicy) ignoreTarget(call core.ToolCall) (string, bool) {
	if !ignoreGatedTools[call.Name] {
		return "", false
	}
	var targets []string
	if call.Name != "undo" {
		var a struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(call.Args, &a) == nil && a.Path != "" {
			targets = append(targets, a.Path)
		}
	}
	if p.Tools != nil {
		targets = append(targets, ports.AccessOf(p.Tools, call).Writes...)
	}
	for _, t := range targets {
		if name, ok := ignoreFileName(t); ok {
			return name, true
		}
	}
	return "", false
}

// ignoreFileName reports whether path's basename is an agent-ignore or
// index-only file name. The match ignores case: on a case-insensitive file
// system `.AgentIgnore` is the same file.
func ignoreFileName(path string) (string, bool) {
	base := filepath.Base(filepath.Clean(strings.TrimRight(path, `/\`)))
	match := func(n string) bool { return strings.EqualFold(n, base) }
	if slices.ContainsFunc(codeintel.BlockFiles, match) || slices.ContainsFunc(codeintel.IndexFiles, match) {
		return base, true
	}
	return "", false
}

// strictestApproval combines approval policies: each is consulted and the
// strictest verdict wins (deny over ask over allow), so a call is asked about
// at most once however many policies want to ask.
type strictestApproval []ports.ApprovalPolicy

var _ ports.ContextApprovalPolicy = strictestApproval(nil)

// composeApproval returns the strictest-wins combination of the non-nil
// policies, the single policy itself when only one is given, or nil.
func composeApproval(policies ...ports.ApprovalPolicy) ports.ApprovalPolicy {
	var ps strictestApproval
	for _, p := range policies {
		if p != nil {
			ps = append(ps, p)
		}
	}
	switch len(ps) {
	case 0:
		return nil
	case 1:
		return ps[0]
	}
	return ps
}

func (s strictestApproval) Requires(call core.ToolCall) (string, bool) {
	var reasons []string
	for _, p := range s {
		if reason, required := p.Requires(call); required {
			reasons = append(reasons, reason)
		}
	}
	return strings.Join(reasons, "; "), len(reasons) > 0
}

func (s strictestApproval) Decide(ctx context.Context, call core.ToolCall) ports.ApprovalVerdict {
	var out ports.ApprovalVerdict
	var reasons []string
	for _, p := range s {
		v := ports.DecideApproval(ctx, p, call)
		switch {
		case v.Decision > out.Decision:
			out.Decision = v.Decision
			reasons = []string{v.Reason}
		case v.Decision == out.Decision && v.Decision != ports.ApprovalAllow:
			reasons = append(reasons, v.Reason)
		}
	}
	if out.Decision == ports.ApprovalDeny {
		// A deny's reason is the agent's instruction; keep only the first.
		out.Reason = reasons[0]
		return out
	}
	out.Reason = strings.Join(slices.DeleteFunc(reasons, func(r string) bool { return r == "" }), "; ")
	return out
}
