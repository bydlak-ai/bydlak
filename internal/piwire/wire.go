package piwire

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bydlak-ai/bydlak/internal/agent"
	"github.com/bydlak-ai/bydlak/internal/agent/pi"
	"github.com/bydlak-ai/bydlak/internal/ask"
	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/extension"
	"github.com/bydlak-ai/bydlak/internal/extension/builtin"
	"github.com/bydlak-ai/bydlak/internal/mcp"
	"github.com/bydlak-ai/bydlak/internal/mind"
	"github.com/bydlak-ai/bydlak/internal/obs"
	"github.com/bydlak-ai/bydlak/internal/outbox"
	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/recall"
	"github.com/bydlak-ai/bydlak/internal/setmodel"
	"github.com/bydlak-ai/bydlak/internal/settings"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

// HostConfig wires a pi session host. Config carries the resolved environment
// (provider, model; see LoadConfig); Store and Observer are required for
// production. Delegated children share that same durable Store — their
// transcripts persist and replay like any session; only memory (Mind) stays
// the self's.
type HostConfig struct {
	CompletionEvidence func(context.Context, string, core.CompletionScope) *core.CheckEvidence
	Config             Config
	Store              ports.SessionStore
	Observer           ports.Observer
	Approve            bool
	// Logger receives background diagnostics (e.g. memory curation failures). It
	// MUST write to a sink that won't corrupt the frontend — leave nil when
	// stderr is the transcript to discard them.
	Logger *slog.Logger
}

// Host bundles the assembled engine with a cleanup hook for MCP subprocesses,
// plus the store and logger seams its optional organs (the plan scheduler)
// attach through.
type Host struct {
	Engine  *engine.Engine
	Cleanup func()
	// Settings is the durable host preference file (the Settings tab's
	// agent-behavior knobs, e.g. the subagent model). Nil when the agent
	// config dir is unavailable or the file is unreadable — the host runs on
	// defaults and the gateway's settings routes stay disabled.
	Settings     *settings.Store
	ModelCatalog setmodel.Catalog
	Skills       []pi.Skill
	// CodeIntel supervises the workspace's code intelligence engine. Never
	// nil: when indexing is off (settings, no git repository, or a build
	// without the engine) it reports the off state and why.
	CodeIntel *codeintel.Supervisor

	store   ports.SessionStore
	logger  *slog.Logger
	approve bool
	usage   *usageCapture
	repo    string
}

// ReclaimOrphanedRuns retires machine-spawned sessions (delegated children and
// scheduler wakes) that a crash left flagged active, so they stop showing as
// perpetually-live runs in the activity feed. It is a startup pass the caller
// runs while holding the directory lock — the previous owner is gone, so any
// still-active run is an orphan (see sqlite.Store.ReclaimOrphanedRuns). A no-op
// when the store does not track sessions this way (the in-memory fake).
func (h *Host) ReclaimOrphanedRuns(ctx context.Context) (int, error) {
	r, ok := h.store.(interface {
		ReclaimOrphanedRuns(context.Context) (int, error)
	})
	if !ok {
		return 0, nil
	}
	return r.ReclaimOrphanedRuns(ctx)
}

// Assemble builds the top-level pi engine with delegation tools, memory, MCP, and
// built-in extensions registered on the returned router.
func Assemble(cfg HostConfig) (*Host, error) {
	cwd, _ := os.Getwd()
	agentDir := AgentConfigDir()

	mcpCfg, err := mcp.LoadConfig(cfg.Config.MCPConfigJSON, cwd, agentDir)
	if err != nil {
		return nil, fmt.Errorf("mcp config: %w", err)
	}
	mcpMgr, err := mcp.Connect(context.Background(), mcpCfg)
	if err != nil {
		return nil, fmt.Errorf("mcp connect: %w", err)
	}

	extReg := tool.New()
	extHost := extension.NewHost(extReg)
	if err := extHost.Load(builtin.All()...); err != nil {
		mcpMgr.Close()
		return nil, fmt.Errorf("load extensions: %w", err)
	}

	var extraRT []ports.ToolRuntime
	if len(mcpMgr.Runtimes()) > 0 {
		extraRT = append(extraRT, mcpMgr.Runtimes()...)
	}
	if len(extReg.Schemas()) > 0 {
		extraRT = append(extraRT, extReg)
	}

	// Durable host preferences (the Settings tab's agent knobs). A missing or
	// unreadable file is non-fatal: the host runs on defaults, and the web
	// door's settings surface stays disabled rather than blocking assembly.
	var prefs *settings.Store
	if agentDir != "" {
		st, err := settings.Open(filepath.Join(agentDir, "settings.json"))
		if err != nil && cfg.Logger != nil {
			cfg.Logger.Warn("host settings unavailable", "err", err)
		}
		prefs = st
	}

	capture := cfg.Config.openUsage(cfg.Logger)
	assembled := false
	defer func() {
		if !assembled {
			capture.close()
		}
	}()
	var catalog setmodel.Catalog
	if cfg.Config.ModelsURL() != "" {
		catalog = cachedCatalog(cfg.Config.ModelCatalog)
	}
	piOpts := pi.Options{
		CompletionEvidence: cfg.CompletionEvidence,
		Provider:           cfg.Config.NewProvider(),
		ManagedSkills:      startupSkills(cwd, agentDir, cfg.Store, cfg.Logger),
		// The top-level chat and every delegated child share the one durable
		// store, so a sub-agent's transcript replays like any other session
		// (see Options.Store).
		Store:            cfg.Store,
		Clock:            sysClock{},
		Cwd:              cwd,
		AgentDir:         agentDir,
		Model:            cfg.Config.Model,
		Models:           pi.SeededModelRegistry(),
		ContextWindow:    cfg.Config.contextWindow(catalog),
		DistillModel:     cfg.Config.DistillModel,
		Reasoning:        cfg.Config.Reasoning,
		CacheRetention:   core.CacheShort,
		FallbackModels:   cfg.Config.FallbackModels,
		RetryAttempts:    cfg.Config.RetryAttempts,
		RetryAfterOutput: cfg.Config.RetryAfterOutput,
		ExtraRuntimes:    extraRT,
	}
	// Code intelligence starts in the background and never blocks assembly.
	// Its state now decides, once for the process, whether every session and
	// delegated child gets the search tools and their guidance (KTD12).
	codeIntel := startCodeIntel(cwd, prefs, cfg.Logger)
	defer func() {
		if !assembled {
			codeIntel.Close()
		}
	}()
	if codeintel.ToolsEnabled(codeIntel) {
		piOpts.CodeIntel = codeIntel
	}
	var repo string
	if capture != nil {
		repo = repoUsageID(cwd)
		piOpts.ProviderForRoot = func(root string, provider ports.LLMProvider) ports.LLMProvider {
			if root == cwd {
				return capture.wrap(provider, repo)
			}
			return capture.wrap(provider, repoUsageID(root))
		}
	}
	if prefs != nil {
		// A live hook, not a snapshot: each delegation reads the latest saved
		// preference, so a Settings-tab change applies without reassembly.
		piOpts.SubagentModel = prefs.SubagentModel
		// Read on every grep and find, so turning automatic help off in
		// Settings applies to the next call.
		piOpts.AutoAssist = func() bool { return prefs.Get().CodeIntel.AutoAssistEnabled() }
	}
	if cfg.Approve {
		piOpts.Approval = pi.CodingApprovalPolicy{}
	}
	// Durable intent: when the store backs the plan forest (SQLite, not the
	// in-memory fake), every session — top-level and delegated children alike —
	// gets the plan tool and the per-turn forest injection. Set before
	// pi.Register so children inherit it: one forest in one DB is what makes
	// intent survive any session and coordinate all of them.
	if ps, ok := cfg.Store.(plan.Store); ok {
		piOpts.Plan = ps
	}
	// Durable voice: same condition and same reasoning — any session
	// (including scheduler-spawned executors) may need to reach the user
	// outside an open conversation, so notify rides wherever the store can
	// hold an outbox.
	if os, ok := cfg.Store.(outbox.Store); ok {
		piOpts.Outbox = os
	}

	// Long-term memory, when the durable store backs atoms (SQLite, not the
	// in-memory fake) and a real LLM can curate. It is the SELF's: recall,
	// curation, and the remember tool are wired only on the top engine (which
	// the scheduler's wakes reuse), not on delegated children. A child now
	// persists its events to the same store, so recall could anchor — but
	// memory writes deliberately stay at the self: a child is the agent's
	// exposure to untrusted input (arbitrary repos, web pages), and atoms are
	// one global, unscoped set, so letting a child curate or remember would be
	// a memory-poisoning surface. Children pass findings up via results; the
	// self decides what to remember. Created here (before pi.Register) only so
	// it can be Closed on an early return.
	var theMind *mind.Mind
	if as, ok := cfg.Store.(mind.Store); ok && cfg.Config.HasLLM {
		// The curator runs on the same distill model as the compaction
		// summarizer: one tier for everything the agent does in the background.
		theMind = mind.New(as, capture.wrap(piOpts.Provider, repo), piOpts.DistillerModel(), cfg.Logger)
	}

	router := agent.NewRouter()
	if err := pi.Register(router, piOpts, NewSessionID); err != nil {
		if theMind != nil {
			theMind.Close()
		}
		mcpMgr.Close()
		return nil, fmt.Errorf("register pi: %w", err)
	}
	// Tools for the top-level session only: delegation (which bounds nesting)
	// and ask (a question needs the user watching this conversation — a
	// delegated child or scheduler wake has no one to answer).
	topTools := tool.New()
	if err := agent.RegisterDelegate(topTools, router); err != nil {
		if theMind != nil {
			theMind.Close()
		}
		mcpMgr.Close()
		return nil, fmt.Errorf("register delegate: %w", err)
	}
	if err := ask.RegisterTool(topTools); err != nil {
		if theMind != nil {
			theMind.Close()
		}
		mcpMgr.Close()
		return nil, fmt.Errorf("register ask: %w", err)
	}
	// set_model: the agent's own model switch. Tools are composed before the
	// engine exists, so deliver late-binds through topEngine — set right
	// after pi.NewEngine below, strictly before any session can run a turn.
	var topEngine *engine.Engine
	deliver := func(id core.SessionID, in core.Intent) bool {
		if topEngine == nil {
			return false
		}
		return topEngine.Deliver(id, in)
	}
	var setDefault func(string) error
	if prefs != nil {
		setDefault = prefs.SetDefaultModel
	}
	if err := setmodel.RegisterTool(topTools, deliver, setDefault, catalog); err != nil {
		if theMind != nil {
			theMind.Close()
		}
		mcpMgr.Close()
		return nil, fmt.Errorf("register set_model: %w", err)
	}
	// sessions: read the agent's other chats and autonomous runs. Wired only
	// when the durable store backs them (SQLite, not the in-memory fake) — a
	// fake has no cross-session history to recall. The reader spawns through
	// the same router as delegate, so a review's big transcript lands in the
	// sub-agent's context and only its digest returns to the calling chat.
	if st, ok := cfg.Store.(*sqlite.Store); ok {
		reader := func(ctx context.Context, instruction string) (string, string, error) {
			ag, err := router.Resolve("")
			if err != nil {
				return "", "", err
			}
			c, _ := obs.From(ctx)
			res, err := ag.Run(ctx, agent.Task{
				Instruction: instruction,
				Owner:       core.SessionID(c.SessionID),
				SpawnedBy:   "review",
				// The reader's prompt is assembled from raw transcript text,
				// which can carry content the agent ingested from untrusted
				// sources. Confine it to read-only tools so an injected
				// instruction can never turn a review into a write or a shell
				// command — the surface that matters since sessions rides the
				// top engine the scheduler's unattended wakes reuse. An empty
				// allowlist would mean "no restriction" (tool.Filter), i.e. the
				// full toolset, so this list must stay non-empty.
				Grant: agent.Grant{Tools: []string{"read", "ls", "find", "grep"}},
			}, engine.Relay(ctx))
			if err != nil {
				return "", "", err
			}
			return res.Text, res.ChildSession, nil
		}
		if err := recall.RegisterTool(topTools, recallStore{st}, reader); err != nil {
			if theMind != nil {
				theMind.Close()
			}
			mcpMgr.Close()
			return nil, fmt.Errorf("register sessions: %w", err)
		}
	}

	topOpts := piOpts
	topOpts.Observer = cfg.Observer
	topOpts.ExtraTools = topTools
	// Memory is the self's: recall, curation, and the remember tool wire on the
	// top engine only (the scheduler's wakes reuse it). Children get none.
	topOpts.Mind = theMind

	eng, skills, err := pi.NewEngine(topOpts)
	if err != nil {
		if theMind != nil {
			theMind.Close()
		}
		mcpMgr.Close()
		return nil, fmt.Errorf("build pi engine: %w", err)
	}
	topEngine = eng

	cleanup := func() {
		codeIntel.Close()
		if theMind != nil {
			theMind.Close()
		}
		mcpMgr.Close()
		capture.close()
	}
	assembled = true
	return &Host{
		Engine: eng, Cleanup: cleanup, Settings: prefs, ModelCatalog: catalog, Skills: skills, CodeIntel: codeIntel,
		store: cfg.Store, logger: cfg.Logger, approve: cfg.Approve, usage: capture, repo: repo,
	}, nil
}

// StartCodeIntel is startCodeIntel for hosts that assemble their own toolset
// (bydlak inspect): the user's index settings, read from the agent config
// dir, decide whether the engine for cwd runs. The caller Closes it.
func StartCodeIntel(cwd string, logger *slog.Logger) *codeintel.Supervisor {
	var prefs *settings.Store
	if dir := AgentConfigDir(); dir != "" {
		prefs, _ = settings.Open(filepath.Join(dir, "settings.json"))
	}
	return startCodeIntel(cwd, prefs, logger)
}

// startCodeIntel starts the workspace's code intelligence engine in the
// background under the user's index settings (R5). It never blocks or fails
// assembly: an engine problem only shows in the supervisor's state, and agent
// turns carry on with grep, read and find (R3).
func startCodeIntel(cwd string, prefs *settings.Store, logger *slog.Logger) *codeintel.Supervisor {
	var cfg settings.CodeIntel
	if prefs != nil {
		cfg = prefs.Get().CodeIntel
	}
	return codeintel.ForWorkspace(cwd, cfg, logger)
}

type sysClock struct{}

func (sysClock) Now() time.Time { return time.Now() }

// recallStore adapts the concrete SQLite store to recall.Store, mapping the
// store's RecentSession rows into the tool's sqlite-free SessionInfo. Events
// passes straight through (the signatures already match).
type recallStore struct{ s *sqlite.Store }

func (r recallStore) Events(ctx context.Context, id core.SessionID) ([]core.Event, error) {
	return r.s.Events(ctx, id)
}

func (r recallStore) RecentSessions(ctx context.Context, limit int) ([]recall.SessionInfo, error) {
	rows, err := r.s.RecentSessions(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]recall.SessionInfo, len(rows))
	for i, row := range rows {
		out[i] = recall.SessionInfo{
			ID:        row.ID,
			Kind:      row.Kind,
			Title:     row.Title,
			Status:    row.Status,
			UpdatedAt: row.UpdatedAt,
		}
	}
	return out, nil
}

// DefaultDBPath is the agent's brain — sessions, mind (atoms), plans, and
// callbacks — scoped to one directory at <cwd>/.bydlak/sessions.db. Two sibling
// directories are two separate minds that do not know about each other: the
// path is relative, resolved against the working directory the agent opens in
// (after any --workspace / `bydlak <dir>` chdir), so the brain always belongs to
// the directory it runs in. Merging brains across directories is a future
// capability, not a default.
func DefaultDBPath() string {
	return filepath.Join(".bydlak", "sessions.db")
}

// OpenStore opens the SQLite session store, creating the parent directory if
// needed so a fresh install does not fail on first run.
func OpenStore(path string) (*sqlite.Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create store dir: %w", err)
	}
	return sqlite.Open(path)
}

func NewSessionID() core.SessionID {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return core.SessionID(fmt.Sprintf("sess-%d-%s", time.Now().UnixNano(), hex.EncodeToString(b[:])))
}

func AgentConfigDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".config", "bydlak")
	}
	return ""
}

func NewLogger() *slog.Logger {
	return newConsoleLogger(os.Stderr, os.Getenv("BYDLAK_LOG_LEVEL"))
}

func newConsoleLogger(w io.Writer, configured string) *slog.Logger {
	level := slog.LevelWarn
	if configured = strings.TrimSpace(configured); configured != "" {
		var requested slog.Level
		if requested.UnmarshalText([]byte(configured)) == nil {
			level = requested
		}
	}
	return slog.New(obs.NewRedactingHandler(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})))
}

// NewQuietLogger routes diagnostics (tool traces, memory-curation failures) to a
// debug file under the agent config dir instead of the console, so an
// interactive one-shot run shows only its rendered transcript. Observability is
// preserved — tail ~/.config/bydlak/bydlak.log — without corrupting the frontend.
// If no log file can be opened it discards, since polluting stdout/stderr is
// worse than losing best-effort diagnostics.
func NewQuietLogger() *slog.Logger {
	discard := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	dir := AgentConfigDir()
	if dir == "" {
		return discard
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return discard
	}
	f, err := os.OpenFile(filepath.Join(dir, "bydlak.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return discard
	}
	return slog.New(obs.NewRedactingHandler(slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelInfo})))
}
