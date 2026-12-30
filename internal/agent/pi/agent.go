package pi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bydlak-ai/bydlak/internal/agent"
	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/mind"
	"github.com/bydlak-ai/bydlak/internal/outbox"
	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/tool"
	"github.com/bydlak-ai/bydlak/internal/tool/coding"
	"github.com/bydlak-ai/bydlak/internal/tool/codingspec"
)

// Options configures the pi coding agent assembly. Provider, Store, Clock,
// Cwd, and Model are required; the rest take sensible defaults.
type Options struct {
	CompletionEvidence func(context.Context, string, core.CompletionScope) *core.CheckEvidence
	Provider           ports.LLMProvider
	// ProviderForRoot optionally scopes the provider to the checkout of each engine.
	ProviderForRoot func(root string, provider ports.LLMProvider) ports.LLMProvider
	// Store is the session store every engine this assembly builds writes to —
	// the top-level chat and each delegated child alike. It is one shared store,
	// not a per-session factory: children are kept distinct by their Owner /
	// SpawnedBy columns, so a sub-agent's transcript persists and replays like
	// any other session rather than vanishing into a throwaway store.
	Store          ports.SessionStore
	Clock          ports.Clock
	Cwd            string
	AgentDir       string // user-scope config dir for skills/prompts; "" disables user scope
	ManagedSkills  func(root string) []Skill
	Model          string
	Models         *ModelRegistry
	ContextWindow  func(context.Context, string) int
	Reasoning      core.ReasoningLevel
	CacheRetention core.CacheRetention
	// FallbackModels are tried in order, within a turn, after Model exhausts
	// its retries against a transient provider failure — the same-provider
	// model chain that keeps a long-running run alive when its primary is
	// overloaded. Threads into delegated children too (the cfg is shared), so
	// any session rides through an outage. Empty = no fallback.
	FallbackModels []string
	// RetryAttempts overrides how many times a turn re-issues a transient
	// provider failure per model before falling back; 0 takes the engine's
	// default.
	RetryAttempts int
	// RetryAfterOutput re-issues a call that failed after part of its answer
	// streamed; see engine.RetryPolicy.ResendAfterOutput.
	RetryAfterOutput bool
	// DistillModel, when set, runs the background distillers — the compaction
	// Summarizer here and the Mind curator (wired by the host) — on a cheaper,
	// faster model than the main agent. Distillation is template extraction,
	// so it never inherits the agent's reasoning level. Empty falls back to
	// Model.
	DistillModel string
	// SubagentModel, when set, names the model delegated children run on,
	// read per delegation. It is a hook rather than a string so the host can
	// back it with a live settings store — a change in the Settings tab
	// applies to the next delegate call without rebuilding the agent. Nil or
	// returning "" falls back to Model.
	SubagentModel func() string
	// Approval is nil by default, which leaves pi's full-privileges behavior
	// apart from the always-on ignore-file gate (IgnoreFileApprovalPolicy). A
	// user opts into gating writes/shell by supplying an ApprovalPolicy here;
	// it composes with the ignore-file gate and the strictest verdict wins.
	Approval      ports.ApprovalPolicy
	Observer      ports.Observer
	MaxIterations int
	// Mind, when set, is the agent's long-term memory, and it is the SELF's:
	// recall (read) is injected at turn start, curation distills the turn at
	// end, and the remember tool (write) is offered. Set only on the top
	// engine (which the scheduler's wakes reuse) — not on delegated children.
	// A child persists its own event log like any session, so recall could
	// anchor on it; the operations are withheld anyway because a child is the
	// agent's exposure to untrusted input and atoms are one global, unscoped
	// set — letting a child write would be a memory-poisoning surface.
	// Children contribute findings by returning results up to the self, which
	// decides what to remember. Atoms remain one global set; only the
	// read/write *operations* live at the self.
	Mind *mind.Mind
	// Plan, when set, is the agent's durable intent (internal/plan): the plan
	// tool joins the toolset and the forest is injected at each turn start.
	// Unlike Mind it threads into delegated children too — the forest is
	// shared, so a child sees and advances the same intent as its parent.
	Plan plan.Store
	// Outbox, when set, is the agent's voice to the user outside any open
	// conversation (internal/outbox): the notify tool joins the toolset.
	// Threads into children and scheduler-spawned executors alike — any
	// session may need to reach the user.
	Outbox outbox.Store
	// CodeIntel, when set, is the workspace's code intelligence engine. Every
	// toolset this assembly builds — the top-level session's and each
	// delegated child's — then has search_code, outline and find_symbol with
	// their prompt guidance, and its write, edit, undo and bash tell the
	// engine what changed. The host sets it only when codeintel.ToolsEnabled
	// holds at assembly (KTD12), so the tool list and prompt bytes are fixed
	// for the process whatever the engine's state does later.
	CodeIntel codeintel.Backend
	// AutoAssist reports the automatic-help switch (R23): when on, an
	// exploratory grep or find in a toolset with the search tools gets the
	// top search hits attached (KTD14). It is read on every grep and find, so
	// a Settings change applies to the next call. Nil means on.
	AutoAssist func() bool
	// assist is automatic help's per-session memory, shared by the toolsets
	// an engine builds and cleared through that engine's store when a
	// session's compression event is recorded. NewEngine and NewAgent set it;
	// nil (buildForRoot called directly) gives each toolset its own.
	assist *codeintel.AssistSessions
	// ExtraRuntimes are merged into the top-level toolset only (e.g. MCP servers).
	ExtraRuntimes []ports.ToolRuntime
	// ExtraTools, when set, is composed alongside the coding toolset for the
	// top-level session only (via NewEngine) — this is how the primary pi agent
	// gets the delegation tool (delegate) so it can spawn sub-agents. Delegated
	// children (NewAgent) get the pure coding toolset, which bounds delegation
	// depth.
	ExtraTools ports.ToolRuntime
}

// projectContextFiles is the set of AGENTS.md-style files auto-loaded into the
// system prompt, matching pi's default context files.
var projectContextFiles = []string{"AGENTS.md", "CLAUDE.md"}

func (o Options) models() *ModelRegistry {
	if o.Models != nil {
		return o.Models
	}
	return DefaultModelRegistry()
}

// DistillerModel is the model background distillation runs on: DistillModel
// when set, otherwise the main model. It is the one home for that fallback;
// hosts wiring other distillers (the Mind curator) call it rather than
// restating the rule.
func (o Options) DistillerModel() string {
	if o.DistillModel != "" {
		return o.DistillModel
	}
	return o.Model
}

// buildForRoot assembles the coding config and tool registry rooted at a
// specific working directory. The tools' path base, the prompt's cwd, and the
// auto-loaded context files/skills all derive from root, so a delegated child
// granted a different repo (Grant.Env.Path) genuinely operates there.
func (o Options) buildForRoot(root string, skills []Skill) (engine.Config, ports.ToolRuntime, error) {
	var rt ports.ToolRuntime
	// The index covers one workspace: a toolset rooted outside it (a child
	// granted another repo) gets no search tools and sends no change notices.
	ci := o.CodeIntel
	if ci != nil && !codeintel.Covers(ci, root) {
		ci = nil
	}
	var changes codingspec.ChangeNotifier
	if ci != nil {
		changes = ci
	}
	reg, err := coding.NewRuntimeWith(root, changes)
	if err != nil {
		return engine.Config{}, nil, err
	}
	rt = reg
	infos := codingspec.PromptInfosFor(ci != nil)
	// Subsystem tools (search, plan, notify) join one extras registry so the
	// toolset is composed once however many subsystems are wired.
	extras := tool.New()
	if ci != nil {
		// Hits are re-filtered through this root's agent-ignore guard, so a
		// file ignored after it was indexed never reaches the agent.
		opts := codeintel.ToolOptions{Root: root, Check: codingspec.AgentIgnoreCheck(root)}
		if err := codeintel.RegisterTools(extras, ci, opts); err != nil {
			return engine.Config{}, nil, err
		}
		for _, p := range codeintel.PromptInfos() {
			infos = append(infos, codingspec.ToolPromptInfo(p))
		}
	}
	if o.Plan != nil {
		if err := plan.RegisterTool(extras, o.Plan); err != nil {
			return engine.Config{}, nil, err
		}
		infos = append(infos, plan.PromptInfo())
	}
	if o.Outbox != nil {
		if err := outbox.RegisterTool(extras, o.Outbox); err != nil {
			return engine.Config{}, nil, err
		}
		infos = append(infos, outbox.PromptInfo())
	}
	if o.Mind != nil {
		// The explicit write half of memory — universal across sessions
		// (atoms are one global set), so a delegated child can remember too.
		if err := mind.RegisterRememberTool(extras, o.Mind); err != nil {
			return engine.Config{}, nil, err
		}
		infos = append(infos, mind.RememberPromptInfo())
	}
	if len(extras.Schemas()) > 0 {
		rt = tool.Multi(reg, extras)
	}
	assistOpts := codeintel.AssistOptions{Root: root, Check: codingspec.AgentIgnoreCheck(root), Enabled: o.AutoAssist}
	if ci != nil {
		// Automatic help wraps the whole toolset: it sees search_code calls
		// (their queries and hits) as well as grep and find.
		rt = codeintel.Assist(rt, ci, o.assist, assistOpts)
	}
	promptOpts := PromptOptions{
		Now:          time.Now(),
		Cwd:          root,
		Tools:        infos,
		ContextFiles: loadContextFiles(root),
		Skills:       skills,
	}
	maxIter := o.MaxIterations
	if maxIter == 0 {
		maxIter = 50
	}
	cfg := engine.Config{
		Model:          o.Model,
		SystemPrompt:   BuildSystemPrompt(promptOpts),
		CodingProfile:  codingProfile(promptOpts),
		MaxIterations:  maxIter,
		Reasoning:      o.Reasoning,
		CacheRetention: o.CacheRetention,
		FallbackModels: o.FallbackModels,
		Retry:          engine.RetryPolicy{MaxAttempts: o.RetryAttempts, ResendAfterOutput: o.RetryAfterOutput},
		// Slash commands expand at projection, never in the log: every host
		// (CLI, TUI, serve, web) gets them by construction, and the persisted
		// transcript keeps exactly what the user typed.
		ExpandUser:    TemplateExpander(root, o.AgentDir),
		PromptContext: promptContext(root, o.AgentDir, skills),
	}
	if ci != nil {
		lookup := codeintel.InitialEvidence(ci, o.assist, assistOpts)
		cfg.InitialEvidence = func(ctx context.Context, id core.SessionID, text string) string {
			if !wantsEvidence(text) {
				return ""
			}
			return lookup(ctx, id, text)
		}
		cfg.ProjectTools = codeintel.SearchContext
	}
	return cfg, rt, nil
}

// engineOptions returns the engine options for sessions rooted at root:
// compaction policy, summarizer, approval, observer, and the turn-start
// context injectors — memory recall when a Mind is attached, the plan forest
// when a plan store is attached, and the workspace's background-job table
// always (jobs are part of the coding toolset, so every session that can
// start one can see them).
func (o Options) engineOptions(root string, rt ports.ToolRuntime) []engine.Option {
	models := o.models()
	policy := func(ctx context.Context, model string) ports.ContextPolicy {
		if o.ContextWindow != nil {
			if window := o.ContextWindow(ctx, model); window > 0 {
				return CompactionPolicy{ContextWindow: window}
			}
		}
		return CompactionPolicy{ContextWindow: models.Get(model).ContextWindow}
	}
	summ := Summarizer{Provider: o.Provider, Model: o.DistillerModel()}
	opts := []engine.Option{engine.WithModelContextPolicy(policy, summ)}
	if o.Mind != nil {
		// Recall at turn start, curate at turn end — the self's memory loop.
		// o.Mind is set only on the self (top engine + the wakes that reuse
		// it), so this never wires for a child: memory's read/write operations
		// stay at the self even though a child's event log now persists too.
		opts = append(opts, engine.WithContextInjector(o.Mind.Recall), engine.WithTurnEnd(o.Mind.Curate))
	}
	if o.Plan != nil {
		opts = append(opts, engine.WithContextInjector(plan.Injector(o.Plan)))
	}
	opts = append(opts, engine.WithContextInjector(jobsInjector(root)))
	// The ignore-file gate is always on (KTD10); -approve's coding policy, when
	// set, composes with it and the strictest verdict wins.
	opts = append(opts, engine.WithApproval(composeApproval(o.Approval, IgnoreFileApprovalPolicy{Tools: rt})))
	if o.Observer != nil {
		opts = append(opts, engine.WithObserver(o.Observer))
	}
	return opts
}

// jobsInjector surfaces the workspace's background-job table at the start of
// each turn, so the model re-grounds on running and recently-finished jobs
// without spending a tool call — including jobs that survived an bydlak
// restart, since the table is derived from the shared job directories
// (ADR-0032).
//
// It implements ADR-0015's only-append-when-changed discipline: a session is
// re-injected only when its rendered table differs from what it was last
// shown, and a session that has never had jobs is never told "(no background
// jobs)" — the empty table is injected only to supersede a previous table.
func jobsInjector(root string) func(context.Context, core.SessionID) ([]core.Segment, error) {
	var mu sync.Mutex
	last := map[core.SessionID]string{}
	return func(_ context.Context, sid core.SessionID) ([]core.Segment, error) {
		content := codingspec.JobsContext(root)
		mu.Lock()
		defer mu.Unlock()
		prev, seen := last[sid]
		if content == prev || (!seen && content == codingspec.NoJobsContext) {
			return nil, nil
		}
		last[sid] = content
		return []core.Segment{{Source: core.SourceJobs, Content: content}}, nil
	}
}

// NewEngine builds a coding-configured engine for the top-level pi session: the
// coding toolset, the assembled prompt, project context, skills, the pi
// compaction policy and summarizer, reasoning and cache hints, and the
// ignore-file approval gate (otherwise full privileges; opt into gating via
// Options.Approval).
func NewEngine(o Options) (*engine.Engine, []Skill, error) {
	if o.ProviderForRoot != nil {
		o.Provider = o.ProviderForRoot(o.Cwd, o.Provider)
	}
	o = o.withAssist()
	skills := o.skillsForRoot(o.Cwd)
	cfg, reg, err := o.buildForRoot(o.Cwd, skills)
	if err != nil {
		return nil, nil, err
	}
	if o.MaxIterations == 0 {
		cfg.StepWindowExtensions = 3
	}
	if store, ok := o.Plan.(plan.ChatPlanReader); ok {
		cfg.ChatMission = func(ctx context.Context, id core.SessionID, root int64) (string, string, error) {
			return plan.ChatContinuation(ctx, store, string(id), plan.NodeID(root))
		}
	}
	if o.CompletionEvidence != nil {
		cfg.CompletionEvidence = func(ctx context.Context, s core.CompletionScope) *core.CheckEvidence {
			return o.CompletionEvidence(ctx, o.Cwd, s)
		}
	}
	rt := ports.ToolRuntime(reg)
	if len(o.ExtraRuntimes) > 0 {
		rts := append([]ports.ToolRuntime{reg}, o.ExtraRuntimes...)
		rt = tool.Multi(rts...)
	}
	if o.ExtraTools != nil {
		// Compose delegation tools onto the coding (+ MCP/extension) toolset.
		rt = tool.Multi(rt, o.ExtraTools)
	}
	return engine.New(o.Provider, rt, o.Store, o.Clock, cfg, o.engineOptions(o.Cwd, rt)...), skills, nil
}

// NewAgent builds the pi coding agent as an BydlakAgent. Each delegation gets its
// own engine sharing the prepared coding registry and prompt; a grant's tool
// allowlist filters the child's toolset and its iteration budget overrides
// MaxIterations.
func NewAgent(o Options, newID func() core.SessionID) (*agent.BydlakAgent, error) {
	// One automatic-help memory for every child: each child is its own
	// session, so it starts with its own shown set.
	o = o.withAssist()
	// Validate the build-time root up front so a misconfigured host fails at
	// registration, not on first delegation.
	if _, _, err := o.buildForRoot(o.Cwd, o.skillsForRoot(o.Cwd)); err != nil {
		return nil, err
	}
	factory := func(g agent.Grant) (*engine.Engine, error) {
		// Honor Grant.Env.Path: a child granted a repo runs rooted there (its own
		// path base, prompt cwd, context files), not in the parent's cwd. Empty
		// falls back to the build-time cwd.
		root := o.Cwd
		if g.Env.Path != "" {
			abs, err := validateGrantRoot(o.Cwd, g.Env.Path)
			if err != nil {
				return nil, err
			}
			root = abs
		}
		child := o
		if o.ProviderForRoot != nil {
			child.Provider = o.ProviderForRoot(root, o.Provider)
		}
		childCfg, childReg, err := child.buildForRoot(root, child.skillsForRoot(root))
		if err != nil {
			return nil, err
		}
		// The subagent model, read per delegation so a settings change made
		// since assembly applies to this child. Empty keeps the main model.
		if o.SubagentModel != nil {
			if m := o.SubagentModel(); m != "" {
				childCfg.Model = m
			}
		}
		childCfg.CodingProfile = nil
		if len(g.Tools) > 0 {
			known := map[string]bool{}
			for _, s := range childReg.Schemas() {
				known[s.Name] = true
			}
			for _, name := range g.Tools {
				if !known[name] {
					return nil, fmt.Errorf("grant tool %q is not available to delegated agents", name)
				}
			}
		}
		if g.Budget.MaxIterations > 0 {
			childCfg.MaxIterations = g.Budget.MaxIterations
		}
		childReg = tool.Filter(childReg, g.Tools)
		// Options are per-root: a child granted a different repo gets that
		// repo's background-job table injected, matching where its tools run.
		// Per-model too: the compaction policy budgets against the child's
		// actual model, which may differ from the parent's.
		return engine.New(child.Provider, childReg, child.Store, child.Clock, childCfg, child.engineOptions(root, childReg)...), nil
	}
	return agent.NewBydlakAgent(factory, newID), nil
}

// withAssist gives o automatic-help memory and has its store report each
// session's compression to it, so hits shown before a compaction can be
// attached again. Without code intelligence it returns o unchanged.
func (o Options) withAssist() Options {
	if o.CodeIntel == nil {
		return o
	}
	o.assist = codeintel.NewAssistSessions()
	o.Store = o.assist.WatchStore(o.Store)
	return o
}

// validateGrantRoot resolves a delegated repo path against the host cwd (the
// same tool.Resolve the file tools use: relative joins to the host root, an
// absolute path is taken as given) and confirms it is an existing directory. It
// does not confine the child to the host tree — a child may be granted any repo
// on the machine, matching bydlak's unrestricted default (see tool.Resolve). The
// existence check stays so a typo'd or missing grant fails loudly at build time
// rather than running the child in the wrong place.
func validateGrantRoot(hostRoot, path string) (string, error) {
	abs, err := tool.Resolve(hostRoot, path)
	if err != nil {
		return "", fmt.Errorf("repo path %q: %w", path, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("repo path %q: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("repo path %q is not a directory", path)
	}
	return abs, nil
}

// Register adds the pi coding agent to a router under the backend name "pi", so
// it is reachable via delegate.
func Register(router *agent.Router, o Options, newID func() core.SessionID) error {
	ag, err := NewAgent(o, newID)
	if err != nil {
		return err
	}
	router.Register("pi", ag)
	return nil
}

func loadContextFiles(cwd string) []ContextFile {
	var out []ContextFile
	for _, name := range projectContextFiles {
		if b, err := os.ReadFile(filepath.Join(cwd, name)); err == nil {
			out = append(out, ContextFile{Path: name, Content: string(b)})
		}
	}
	return out
}
