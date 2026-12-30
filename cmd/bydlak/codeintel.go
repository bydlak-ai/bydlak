package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/mcp"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/settings"
	"github.com/bydlak-ai/bydlak/internal/tool"
	"github.com/bydlak-ai/bydlak/internal/tool/codingspec"
)

const (
	searchSyntax = "bydlak search <query> [--json] [--budget N] [--path P] [--wait D]"
	indexSyntax  = "bydlak index status [--wait D] | purge [--all] [--force] | on | off"
	mcpSyntax    = "bydlak mcp [--wait D]"

	// defaultIndexWait is how long search and index status wait for the
	// engine to finish indexing before answering with what it has.
	defaultIndexWait = 10 * time.Second
)

// indexEngine is what the CLI needs from a workspace's engine.
// *codeintel.Supervisor implements it; tests substitute fakes.
type indexEngine interface {
	codeintel.Backend
	Status(ctx context.Context) (codeintel.EngineStatus, error)
	Close()
}

// openIndex starts (or joins) the engine for the workspace at dir under the
// user's index settings, like a Bydlak host does. Its engine takes the
// writer lock when it is free and runs read-only when another process holds
// it (KTD6), so the CLI never needs to talk to a running host.
var openIndex = func(dir string) indexEngine {
	return piwire.StartCodeIntel(dir, piwire.NewLogger())
}

// awaitIndex waits until the engine is ready, has stopped for good (off or
// failed), or wait has passed, and returns the state then. With usable it
// also stops as soon as the engine answers calls (indexing).
func awaitIndex(ctx context.Context, e codeintel.Backend, wait time.Duration, usable bool) codeintel.State {
	deadline := time.Now().Add(wait)
	for {
		st := e.State()
		switch {
		case st.Phase == codeintel.PhaseReady, st.Phase == codeintel.PhaseOff, st.Phase == codeintel.PhaseFailed,
			usable && st.Usable(), time.Now().After(deadline), ctx.Err() != nil:
			return st
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// indexUnavailable explains why the workspace's code index cannot answer.
func indexUnavailable(dir string, st codeintel.State, wait time.Duration) error {
	switch st.Phase {
	case codeintel.PhaseOff:
		msg := "code search is off for " + dir + ": " + st.Reason
		switch st.Reason {
		case codeintel.ReasonFolderDisabled:
			msg += " (turn it back on with `bydlak index on`)"
		case codeintel.ReasonNotGit:
			msg += " (indexing starts only inside a git repository; `bydlak index on` indexes this folder anyway)"
		case codeintel.ReasonDisabled:
			msg += " (the global code intelligence setting is off)"
		case codeintel.ReasonNoEngine:
			msg += " (this bydlak binary has no code intelligence engine)"
		}
		return errors.New(msg)
	case codeintel.PhaseStarting, codeintel.PhaseDegraded:
		return fmt.Errorf("the code index engine did not start within %s; try again or pass a longer --wait", wait)
	default:
		why := string(st.Phase)
		if st.Reason != "" {
			why += ": " + st.Reason
		}
		if st.Report != "" {
			return fmt.Errorf("the code index is unavailable (%s). %s\n\n%s", why, codeintel.IssueHint, st.Report)
		}
		return fmt.Errorf("the code index is unavailable (%s)", why)
	}
}

// parseInterspersed parses fs's flags wherever they appear among args and
// returns the positional arguments in order.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		// flag stops at the first positional argument, or after "--".
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			return append(pos, rest...), nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

func absDir(dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", abs)
	}
	return abs, nil
}

// searchRuntime is the search-only toolset bound to root: search_code,
// outline and find_symbol, with hits re-filtered through root's agent-ignore
// guard exactly as the agent's toolset does (ADR-0043). It holds nothing that
// writes, runs commands or needs an approval.
func searchRuntime(root string, b codeintel.Backend) (*tool.Registry, error) {
	reg := tool.New()
	if err := codeintel.RegisterTools(reg, b, codeintel.ToolOptions{Root: root, Check: codingspec.AgentIgnoreCheck(root)}); err != nil {
		return nil, err
	}
	for _, s := range reg.Schemas() {
		if !s.ReadOnly {
			return nil, fmt.Errorf("search runtime: %s is not read-only", s.Name)
		}
	}
	return reg, nil
}

// searchOutput is `bydlak search --json`.
type searchOutput struct {
	Query    string                `json:"query"`
	Root     string                `json:"root,omitempty"`
	State    string                `json:"state"`
	Coverage *float64              `json:"coverage,omitempty"`
	Files    int                   `json:"files"`
	Hits     []codeintel.SearchHit `json:"hits"`
}

func runSearch(ctx context.Context, w io.Writer, dir string, args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "")
	budget := fs.Int("budget", 0, "")
	path := fs.String("path", "", "")
	wait := fs.Duration("wait", defaultIndexWait, "")
	pos, err := parseInterspersed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(w, searchSyntax)
		return err
	} else if err != nil {
		return fmt.Errorf("search: %w\nusage: %s", err, searchSyntax)
	}
	query := strings.TrimSpace(strings.Join(pos, " "))
	if query == "" {
		return errors.New("search: missing query\nusage: " + searchSyntax)
	}
	if *budget < 0 {
		return errors.New("search: --budget must be positive")
	}
	root, err := absDir(dir)
	if err != nil {
		return err
	}
	e := openIndex(root)
	defer e.Close()
	st := awaitIndex(ctx, e, *wait, false)
	if !st.Usable() {
		return indexUnavailable(root, st, *wait)
	}
	reg, err := searchRuntime(root, e)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(codeintel.SearchArgs{Query: query, Path: *path, Budget: *budget})
	if err != nil {
		return err
	}
	res := reg.Dispatch(ctx, core.ToolCall{ID: "cli", Name: "search_code", Args: raw})
	if res.IsError {
		return errors.New(res.Content)
	}
	if !*asJSON {
		_, err = fmt.Fprintln(w, res.Content)
		return err
	}
	st = e.State()
	out := searchOutput{Query: query, Root: st.Root, State: string(st.Phase), Files: st.Progress.Files, Hits: codeintel.ParseSearchHits(res.Content)}
	if out.Hits == nil {
		out.Hits = []codeintel.SearchHit{}
	}
	if es, err := e.Status(ctx); err == nil {
		out.State, out.Files, out.Coverage = string(es.State), es.Files, &es.Coverage
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(out)
}

func runIndex(ctx context.Context, w io.Writer, dir, agentDir string, args []string) error {
	if len(args) == 0 {
		return errors.New("index: missing subcommand\nusage: " + indexSyntax)
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		_, err := fmt.Fprintln(w, indexSyntax)
		return err
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("index "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wait := fs.Duration("wait", defaultIndexWait, "")
	all := fs.Bool("all", false, "")
	force := fs.Bool("force", false, "")
	pos, err := parseInterspersed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(w, indexSyntax)
		return err
	} else if err != nil {
		return fmt.Errorf("index %s: %w\nusage: %s", sub, err, indexSyntax)
	}
	if len(pos) > 0 {
		return fmt.Errorf("index %s: unexpected argument %q\nusage: %s", sub, pos[0], indexSyntax)
	}
	allowed := map[string][]string{"status": {"wait"}, "purge": {"all", "force"}, "on": nil, "off": nil}
	flags, ok := allowed[sub]
	if !ok {
		return fmt.Errorf("index: unknown subcommand %q\nusage: %s", sub, indexSyntax)
	}
	var bad error
	fs.Visit(func(f *flag.Flag) {
		if bad == nil && !slices.Contains(flags, f.Name) {
			bad = fmt.Errorf("index %s: --%s does not apply\nusage: %s", sub, f.Name, indexSyntax)
		}
	})
	if bad != nil {
		return bad
	}
	abs, err := absDir(dir)
	if err != nil {
		return err
	}
	switch sub {
	case "status":
		return indexStatus(ctx, w, abs, *wait)
	case "purge":
		if *all {
			return purgeAll(w, *force)
		}
		return purgeOne(w, abs, *force)
	default:
		return setFolderIndexing(w, abs, agentDir, sub == "on")
	}
}

func indexStatus(ctx context.Context, w io.Writer, dir string, wait time.Duration) error {
	folder, err := codeintel.WorkspaceFolder(dir)
	if err != nil {
		return err
	}
	cacheDir, _ := codeintel.CacheDir(folder)
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%-14s %s\n", k+":", v) }
	e := openIndex(dir)
	defer e.Close()
	st := awaitIndex(ctx, e, wait, false)
	root := st.Root
	if root == "" {
		root = folder
	}
	row("Workspace", root)
	if !st.Usable() {
		state := string(st.Phase)
		if st.Reason != "" {
			state += " (" + st.Reason + ")"
		} else if st.Phase == codeintel.PhaseStarting {
			state += fmt.Sprintf(" (the engine did not answer within %s)", wait)
		}
		row("State", state)
		row("Cache", cacheSummary(cacheDir, ""))
		if st.Report != "" {
			_, _ = fmt.Fprintf(w, "\n%s\n\n%s\n", codeintel.IssueHint, st.Report)
		}
		return nil
	}
	es, err := e.Status(ctx)
	if err != nil {
		return fmt.Errorf("index status: %w", err)
	}
	row("State", string(es.State))
	if es.State != codeintel.PhaseReady {
		row("Progress", fmt.Sprintf("%d of %d files", es.Progress.Done, es.Progress.Total))
	}
	row("Coverage", fmt.Sprintf("%g%%", es.Coverage))
	files := fmt.Sprint(es.Files)
	if es.SkippedFiles > 0 {
		files += fmt.Sprintf(" (%d skipped)", es.SkippedFiles)
	}
	row("Files", files)
	row("Chunks", fmt.Sprintf("%d (%d embedded)", es.Chunks, es.Embedded))
	row("Languages", languageSummary(es.Languages))
	refresh := "never"
	if es.LastRefresh > 0 {
		at := time.Unix(es.LastRefresh, 0)
		refresh = at.Local().Format("2006-01-02 15:04:05") + " (" + time.Since(at).Round(time.Second).String() + " ago)"
	}
	if es.Stale {
		refresh += ", changes pending"
	}
	row("Last refresh", refresh)
	row("Secrets", fmt.Sprintf("%d skipped", es.SkippedSecrets))
	row("Cache", cacheSummary(cacheDir, es.Cache))
	return nil
}

func languageSummary(langs map[string]int) string {
	if len(langs) == 0 {
		return "none"
	}
	names := slices.SortedFunc(maps.Keys(langs), func(a, b string) int {
		if langs[a] != langs[b] {
			return langs[b] - langs[a]
		}
		return strings.Compare(a, b)
	})
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = fmt.Sprintf("%s %d", n, langs[n])
	}
	return strings.Join(parts, ", ")
}

func cacheSummary(dir string, mode codeintel.CacheMode) string {
	if dir == "" {
		return "none"
	}
	switch mode {
	case codeintel.CacheReadOnly:
		return dir + " (read-only: another Bydlak process writes it)"
	case codeintel.CacheReadWrite:
		return dir + " (read-write)"
	case codeintel.CacheOff:
		return "off"
	}
	if _, err := os.Stat(dir); err != nil {
		return dir + " (not created)"
	}
	return dir
}

const lockedHint = "Stop that Bydlak (or the bydlak mcp/search using it) and run this again, or pass --force to delete it anyway: the running engine keeps serving from memory, cannot save its index until it restarts, and rebuilds it then."

func purgeOne(w io.Writer, dir string, force bool) error {
	folder, err := codeintel.WorkspaceFolder(dir)
	if err != nil {
		return err
	}
	cacheDir, err := codeintel.CacheDir(folder)
	if err != nil {
		return err
	}
	removed, err := codeintel.PurgeCache(cacheDir, force)
	if errors.Is(err, codeintel.ErrWriterLocked) {
		return fmt.Errorf("index purge: the index cache for %s (%s) is in use by a running Bydlak that holds its writer lock. %s", folder, cacheDir, lockedHint)
	}
	if err != nil {
		return fmt.Errorf("index purge: %w", err)
	}
	if !removed {
		_, err = fmt.Fprintf(w, "No index cache for %s.\n", folder)
		return err
	}
	_, err = fmt.Fprintf(w, "Removed the index cache for %s (%s).\n", folder, cacheDir)
	return err
}

func purgeAll(w io.Writer, force bool) error {
	base, err := codeintel.IndexCacheBase()
	if err != nil {
		return err
	}
	removed, busy, err := codeintel.PurgeAllCaches(force)
	if err != nil {
		return fmt.Errorf("index purge --all: %w", err)
	}
	if _, err := fmt.Fprintf(w, "Removed %d index cache(s) under %s.\n", len(removed), base); err != nil {
		return err
	}
	if len(busy) > 0 {
		return fmt.Errorf("index purge --all: kept %d cache(s) in use by a running Bydlak that holds the writer lock: %s. %s", len(busy), strings.Join(busy, ", "), lockedHint)
	}
	return nil
}

// setFolderIndexing writes the per-folder switch to the user's settings,
// never to the repo (R5). The folder is the git toplevel inside a
// repository, the key IndexRoot reads.
func setFolderIndexing(w io.Writer, dir, agentDir string, on bool) error {
	if agentDir == "" {
		return errors.New("index: no user config directory for settings")
	}
	folder, err := codeintel.WorkspaceFolder(dir)
	if err != nil {
		return err
	}
	path := filepath.Join(agentDir, "settings.json")
	prefs, err := settings.Open(path)
	if err != nil {
		return err
	}
	if err := prefs.SetCodeIntelFolder(folder, &on); err != nil {
		return err
	}
	word := "off"
	if on {
		word = "on"
	}
	if _, err := fmt.Fprintf(w, "Indexing is %s for %s (saved in %s).\n", word, folder, path); err != nil {
		return err
	}
	if on && !prefs.Get().CodeIntel.IndexingEnabled() {
		_, _ = fmt.Fprintln(w, "Indexing is turned off globally, so this takes effect once it is turned back on.")
	}
	_, err = fmt.Fprintln(w, "A running Bydlak keeps its current engine and tools; restart Bydlak to apply this.")
	return err
}

// waitingBackend lets calls that arrive soon after launch wait for the
// engine to finish starting and indexing (revalidating a cached index takes
// a moment too), up to a deadline: an MCP client often calls right after
// launching the server. After the deadline calls answer at once, with
// partial results while indexing goes on.
type waitingBackend struct {
	indexEngine
	until time.Time
}

func (b waitingBackend) State() codeintel.State {
	st := b.indexEngine.State()
	if left := time.Until(b.until); left > 0 && st.Phase != codeintel.PhaseReady {
		st = awaitIndex(context.Background(), b.indexEngine, left, false)
	}
	return st
}

// runMCP serves search_code, outline and find_symbol for the workspace at dir
// over MCP on r and w (R27, F4). The toolset is search-only and read-only, so
// no call can need an approval and no approver is wired.
func runMCP(ctx context.Context, dir string, r io.Reader, w io.Writer, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	wait := fs.Duration("wait", defaultIndexWait, "")
	pos, err := parseInterspersed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(w, mcpSyntax)
		return err
	} else if err != nil {
		return fmt.Errorf("mcp: %w\nusage: %s", err, mcpSyntax)
	}
	if len(pos) > 0 {
		return fmt.Errorf("mcp: unexpected argument %q\nusage: %s", pos[0], mcpSyntax)
	}
	root, err := absDir(dir)
	if err != nil {
		return err
	}
	e := openIndex(root)
	defer e.Close()
	if st := e.State(); st.Phase == codeintel.PhaseOff {
		return indexUnavailable(root, st, *wait)
	}
	rt, err := searchRuntime(root, waitingBackend{indexEngine: e, until: time.Now().Add(*wait)})
	if err != nil {
		return err
	}
	return mcp.Serve(ctx, rt, r, w)
}

// interruptible is ctx cancelled on SIGINT or SIGTERM, so a waiting command
// stops its engine on the way out.
func interruptible() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}
