package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/bydlak-ai/bydlak/internal/gatewayoauth"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/theme"
)

const defaultWebAddr = "127.0.0.1:8420"

const helpName = "bydlak"

type cliConfig struct {
	version   bool
	help      bool
	print     bool
	query     string
	prompt    string
	session   string
	continue_ bool
	model     string
	theme     string
	approve   bool
	once      bool
	serve     bool
	web       string
	webDist   string
	db        string
	workspace string
}

func parseCLI(args []string) (cliConfig, []string, error) {
	args = normalizeLongFlags(args)
	fs := flag.NewFlagSet(helpName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var cfg cliConfig
	fs.BoolVar(&cfg.version, "version", false, "")
	fs.BoolVar(&cfg.version, "v", false, "")
	fs.BoolVar(&cfg.help, "help", false, "")
	fs.BoolVar(&cfg.help, "h", false, "")
	fs.BoolVar(&cfg.print, "print", false, "")
	fs.BoolVar(&cfg.print, "p", false, "")
	fs.StringVar(&cfg.query, "query", "", "")
	fs.StringVar(&cfg.query, "q", "", "")
	fs.StringVar(&cfg.prompt, "prompt", "", "")
	fs.StringVar(&cfg.session, "session", "", "")
	fs.BoolVar(&cfg.continue_, "continue", false, "")
	fs.StringVar(&cfg.model, "model", "", "")
	fs.StringVar(&cfg.theme, "theme", "", "")
	fs.BoolVar(&cfg.approve, "approve", false, "")
	fs.BoolVar(&cfg.once, "once", false, "")
	fs.BoolVar(&cfg.serve, "serve", false, "")
	fs.StringVar(&cfg.web, "web", "", "")
	fs.StringVar(&cfg.webDist, "web-dist", "", "")
	fs.StringVar(&cfg.db, "db", piwire.DefaultDBPath(), "")
	fs.StringVar(&cfg.workspace, "workspace", "", "")

	if err := fs.Parse(args); err != nil {
		return cfg, nil, err
	}
	return cfg, fs.Args(), nil
}

func normalizeLongFlags(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if a == "--" {
			out = append(out, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			a = "-" + a[1:]
		}
		out = append(out, a)
	}
	return out
}

func dispatch(args []string) error {
	cfg, rest, err := parseCLI(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		printUsage(os.Stderr)
		return err
	}

	if cfg.version {
		fmt.Println(buildVersion())
		return nil
	}
	if cfg.help && len(rest) == 0 {
		printUsage(os.Stdout)
		return nil
	}
	if len(rest) > 0 && isCommand(rest[0]) {
		switch rest[0] {
		case "help":
			printCommandHelp(os.Stdout, rest[1:])
			return nil
		case "evidence":
			return runEvidence(cfg.workspace, args[len(args)-len(rest)+1:], os.Stdout, os.Stderr)
		case "ls":
			return runListSessions(cfg, rest[1:])
		case "usage":
			return runUsage(os.Stdout, piwire.AgentConfigDir(), rest[1:])
		case "skills":
			return runSkills(context.Background(), cfg.workspace, piwire.AgentConfigDir(), rest[1:], os.Stdout)
		case "inspect":
			return runInspect(cfg, rest[1:])
		case "resume":
			return runResume(cfg, rest[1:])
		case "export":
			return runExport(cfg, rest[1:])
		case "web":
			return runWebCommand(cfg, rest[1:])
		case "login":
			ctx, stop := interruptible()
			defer stop()
			return runLogin(ctx, os.Stdout, os.Stderr, rest[1:])
		case "update", "upgrade":
			return runUpgrade(rest[0], rest[1:])
		case "changelog":
			return runChangelog(rest[1:])
		case "search":
			ctx, stop := interruptible()
			defer stop()
			return runSearch(ctx, os.Stdout, cfg.workspace, rest[1:])
		case "index":
			ctx, stop := interruptible()
			defer stop()
			return runIndex(ctx, os.Stdout, cfg.workspace, piwire.AgentConfigDir(), rest[1:])
		case "mcp":
			// stdout carries the protocol; logs go to stderr.
			return runMCP(context.Background(), cfg.workspace, os.Stdin, os.Stdout, rest[1:])
		default:
			return fmt.Errorf("unknown command %q", rest[0])
		}
	}

	if cfg.workspace != "" {
		if err := os.Chdir(cfg.workspace); err != nil {
			return fmt.Errorf("workspace: %w", err)
		}
	}
	if cfg.model != "" {
		_ = os.Setenv("BYDLAK_MODEL", cfg.model)
	}
	if cfg.theme != "" {
		_ = os.Setenv("BYDLAK_THEME", cfg.theme)
		theme.Apply(cfg.theme)
	}

	if len(args) == 0 {
		return runWebCommand(cfg, nil)
	}
	if cfg.web == "" && !cfg.serve && firstNonEmpty(cfg.query, cfg.prompt) == "" &&
		len(rest) == 1 && isDirArg(rest[0]) {
		if err := os.Chdir(rest[0]); err != nil {
			return fmt.Errorf("open %s: %w", rest[0], err)
		}
		return runWeb(piwire.LoadConfig(), cfg.db, defaultWebAddr, cfg.webDist, cfg.approve)
	}

	task := firstNonEmpty(cfg.query, cfg.prompt)
	if tail := strings.TrimSpace(strings.Join(rest, " ")); tail != "" {
		if task == "" {
			task = tail
		} else {
			task = task + " " + tail
		}
	}

	session := cfg.session
	if cfg.continue_ && session == "" {
		id, err := latestSessionID(cfg.db)
		if err != nil {
			return err
		}
		if id == "" {
			return fmt.Errorf("no sessions to continue")
		}
		session = id
	}

	piCfg := piwire.LoadConfig()
	if cfg.web != "" {
		return runWeb(piCfg, cfg.db, cfg.web, cfg.webDist, cfg.approve)
	}
	return run(piCfg, cfg.serve, cfg.db, task, session, cfg.approve, cfg.once || cfg.print)
}

// isDirArg reports whether a positional argument should open the web door
// rooted there rather than be read as a prompt: "." / ".." or any path that
// already exists as a directory.
func isDirArg(s string) bool {
	if s == "." || s == ".." {
		return true
	}
	info, err := os.Stat(s)
	return err == nil && info.IsDir()
}

func isCommand(s string) bool {
	switch s {
	case "evidence", "usage", "inspect", "ls", "resume", "export", "help", "web", "login", "update", "upgrade", "changelog", "skills", "search", "index", "mcp":
		return true
	default:
		return false
	}
}

func runWebCommand(cfg cliConfig, args []string) error {
	fs := flag.NewFlagSet("web", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(normalizeLongFlags(args)); err != nil {
		return fmt.Errorf("web: %w", err)
	}

	addr := cfg.web
	if rest := fs.Args(); len(rest) > 0 {
		if len(rest) > 1 {
			return fmt.Errorf("web: unexpected argument %q", rest[1])
		}
		addr = rest[0]
	}
	if addr == "" {
		addr = defaultWebAddr
	}

	if cfg.workspace != "" {
		if err := os.Chdir(cfg.workspace); err != nil {
			return fmt.Errorf("workspace: %w", err)
		}
	}
	if cfg.model != "" {
		_ = os.Setenv("BYDLAK_MODEL", cfg.model)
	}
	if cfg.theme != "" {
		_ = os.Setenv("BYDLAK_THEME", cfg.theme)
		theme.Apply(cfg.theme)
	}
	return runWeb(piwire.LoadConfig(), cfg.db, addr, cfg.webDist, cfg.approve)
}

func latestSessionID(dbPath string) (string, error) {
	store, err := piwire.OpenStore(dbPath)
	if err != nil {
		return "", fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	sessions, err := store.ListSessions(ctx, 1)
	if err != nil {
		return "", err
	}
	if len(sessions) == 0 {
		return "", nil
	}
	return string(sessions[0].ID), nil
}

func runListSessions(cfg cliConfig, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("ls takes no arguments")
	}
	store, err := piwire.OpenStore(cfg.db)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() { _ = store.Close() }()
	sessions, err := store.ListSessions(context.Background(), 50)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		fmt.Println("No sessions yet.")
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "ID\tUPDATED\tTITLE")
	for _, s := range sessions {
		title := s.Title
		if title == "" {
			title = "(untitled)"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n",
			s.ID,
			s.UpdatedAt.Local().Format("2006-01-02 15:04"),
			title,
		)
	}
	return tw.Flush()
}

func runResume(cfg cliConfig, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("resume takes at most one session id")
	}
	session := ""
	if len(args) == 1 {
		session = args[0]
	} else {
		id, err := latestSessionID(cfg.db)
		if err != nil {
			return err
		}
		if id == "" {
			return fmt.Errorf("no sessions to resume")
		}
		session = id
	}
	if cfg.workspace != "" {
		if err := os.Chdir(cfg.workspace); err != nil {
			return fmt.Errorf("workspace: %w", err)
		}
	}
	if cfg.model != "" {
		_ = os.Setenv("BYDLAK_MODEL", cfg.model)
	}
	if cfg.theme != "" {
		_ = os.Setenv("BYDLAK_THEME", cfg.theme)
		theme.Apply(cfg.theme)
	}
	piCfg := piwire.LoadConfig()
	if cfg.web != "" {
		return runWeb(piCfg, cfg.db, cfg.web, cfg.webDist, cfg.approve)
	}
	return run(piCfg, cfg.serve, cfg.db, "", session, cfg.approve, cfg.once || cfg.print)
}

func printCommandHelp(w io.Writer, args []string) {
	if len(args) == 0 {
		printUsage(w)
		return
	}
	switch args[0] {
	case "skills":
		printSkillsHelp(w)
	case "usage":
		printSection(w, "Usage:", usageSyntax)
	case "inspect":
		printSection(w, "Usage:", "  bydlak [--workspace dir] inspect [prompt...] (or pipe a prompt on stdin)")
	case "web":
		printSection(w, "Usage:", "  bydlak web [addr]")
		printSection(w, "Serve the local web UI (default: "+defaultWebAddr+").", "")
	case "login":
		printSection(w, "Usage:", "  "+loginSyntax)
		printSection(w, "Sign in to Bydlak Cloud (or another tyci-llm-gateway deployment) using OAuth 2.0 Device Authorization. Tokens are stored encrypted in the local secret vault and refreshed automatically.", "")
		_, _ = fmt.Fprintln(w)
		printSection(w, "Options:", "")
		printHelpFlag(w, "--endpoint <url>", "OpenAI-compatible gateway URL (default: "+gatewayoauth.DefaultEndpoint+")")
		printHelpFlag(w, "--issuer <url>", "OIDC realm issuer URL (default: "+gatewayoauth.DefaultIssuer+")")
		printHelpFlag(w, "--client-id <id>", "OAuth public client ID (default: "+gatewayoauth.DefaultClientID+")")
		printHelpFlag(w, "--label <name>", "Provider display name (default: "+gatewayoauth.DefaultLabel+")")
		printHelpFlag(w, "--no-browser", "Print the sign-in URL without launching a browser")
	case "update":
		printSection(w, "Usage:", "  bydlak update [--to <path>]")
		printSection(w, "Install the latest release, even inside a source checkout.", "")
	case "upgrade":
		printSection(w, "Usage:", "  bydlak upgrade [--from <path|url>] [--to <path>]")
		printSection(w, "Replace the running bydlak binary with a newer one; a serving instance hot-swaps it at its next idle moment. Inside an bydlak source checkout this builds the checkout; elsewhere it downloads the latest release and prints its notes. --from installs a binary you supply instead.", "")
		_, _ = fmt.Fprintln(w)
		printSection(w, "Options:", "")
		printHelpFlag(w, "--from <path|url>", "Install this binary (local file or http(s) URL; .tar.gz unpacked) instead of downloading the latest release")
		printHelpFlag(w, "--to <path>", "Binary to replace (default: BYDLAK_EXE from a serving instance, else this executable)")
	case "changelog":
		printSection(w, "Usage:", "  bydlak changelog [version]")
		printSection(w, "Print a release's notes (the latest by default, or a specific tag like v0.1.1). Fetched from GitHub releases — what changed, since the binary carries no local changelog.", "")
	case "search":
		printSection(w, "Usage:", "  "+searchSyntax)
		printSection(w, "Search the workspace's code index with the ranking the agent's search_code gets, and print its result (or JSON hits with --json). Waits up to --wait (default 10s) for indexing to finish, then answers with what is indexed. Agent-ignore files apply as they do to the agent.", "")
	case "index":
		printSection(w, "Usage:", "  "+indexSyntax)
		printSection(w, "Show the workspace's code index status, delete its cache (--all: every workspace's), or turn indexing on or off for this folder in your user settings. purge refuses a cache a running Bydlak is writing unless --force.", "")
	case "mcp":
		printSection(w, "Usage:", "  "+mcpSyntax)
		printSection(w, "Serve search_code, outline and find_symbol for the current directory's code index over MCP on stdio, for other agent harnesses. Search only: no tool writes or runs commands, and agent-ignore files apply.", "")
	case "ls":
		printSection(w, "Usage:", "  bydlak ls")
		printSection(w, "List resumable chat sessions from the local store.", "")
	case "resume":
		printSection(w, "Usage:", "  bydlak resume [session-id]")
		printSection(w, "Resume a session. Without an id, opens the most recent chat.", "")
	case "export":
		printSection(w, "Usage:", "  bydlak export [--all] [--messages] [session-id...]")
		printSection(w, "Export session trajectories as JSONL on stdout.", "")
		_, _ = fmt.Fprintln(w)
		printSection(w, "Options:", "")
		printHelpFlag(w, "--all", "Export every session in the store (including machine-spawned runs)")
		printHelpFlag(w, "--messages", "Render each session as one provider-facing conversation (system prompt, tools, and messages) instead of raw events")
	default:
		_, _ = fmt.Fprintf(w, "Unknown command %q\n\n", args[0])
		printUsage(w)
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintf(w, "Usage: %s [options] [command] [prompt...]\n\n", helpName)
	_, _ = fmt.Fprintln(w, "Start the Bydlak coding agent (no arguments: serve the local web UI)")
	_, _ = fmt.Fprintln(w)
	printSection(w, "Arguments:", "")
	_, _ = fmt.Fprintln(w, "  prompt                       Initial prompt for the agent")
	_, _ = fmt.Fprintln(w, "  .|<dir>                      Serve the local web UI in this directory")
	_, _ = fmt.Fprintln(w)
	printSection(w, "Options:", "")
	flags := []helpFlag{
		{"-v, --version", "Output the version number"},
		{"-h, --help", "Display help for command"},
		{"-p, --print", "Print responses to stdout (for scripts or non-interactive use). Reads stdin when no prompt is given (default: false)"},
		{"-q, --query <text>", "Initial prompt for a one-shot run"},
		{"--prompt <text>", "Alias for --query"},
		{"--session <id>", "Resume an existing session"},
		{"--continue", "Resume the most recent session (default: false)"},
		{"--model <model>", "Model override (default: BYDLAK_MODEL or provider default)"},
		{"--theme <name>", "Color theme: dark or light (default: BYDLAK_THEME or dark)"},
		{"--approve", "Gate write/edit/bash tools behind y/N confirmation (default: false)"},
		{"--once", "Exit after one turn instead of prompting for follow-ups (default: false)"},
		{"--serve", "Serve the control seam over stdio (JSON lines) (default: false)"},
		{"--web <addr>", "Serve the web gateway on loopback (e.g. 127.0.0.1:8420)"},
		{"--web-dist <path>", "Built web UI directory to serve alongside --web"},
		{"--db <path>", fmt.Sprintf("SQLite session store (default: %s)", piwire.DefaultDBPath())},
		{"--workspace <path>", "Working directory for the agent (default: current directory)"},
	}
	for _, f := range flags {
		printHelpFlag(w, f.name, f.desc)
	}
	_, _ = fmt.Fprintln(w)
	printSection(w, "Commands:", "")
	commands := []helpFlag{
		{"inspect [prompt...]", "Inspect with read-only tools in a fresh, one-shot session"},
		{"web [addr]", "Serve the local web UI"},
		{"login [options]", "Sign in to Bydlak Cloud / LLM gateway via OAuth device flow"},
		{"update", "Install the latest release"},
		{"upgrade", "Update the running bydlak in place (source, latest release, or --from a supplied binary); hot-swaps at idle"},
		{"changelog", "Show a release's notes (latest or a given version)"},
		{"search <query>", "Search the code index, ranked as the agent's search_code (--json, --budget, --path)"},
		{"index <command>", "Code index: status, purge [--all], on, off"},
		{"mcp", "Serve the code search tools over MCP on stdio for other harnesses"},
		{"ls", "List resumable chat sessions"},
		{"usage [options]", "Report global usage across workspaces (JSON)"},
		{"skills [command]", "Manage explicitly installed local Git skills"},
		{"resume [id]", "Resume a session (latest when id is omitted)"},
		{"export [id...]", "Export session trajectories as JSONL (--all, --messages)"},
		{"help [command]", "Display help for command"},
	}
	for _, c := range commands {
		printHelpFlag(w, c.name, c.desc)
	}
	_, _ = fmt.Fprintln(w)
	printSection(w, "Environment:", "")
	envs := []helpFlag{
		{"BYDLAK_OPENROUTER_API_KEY", "OpenRouter API key (default onboarding path)"},
		{"BYDLAK_PROVIDER", "LLM provider: openai, anthropic, or google"},
		{"BYDLAK_MODEL", "Model id for the selected provider"},
		{"BYDLAK_THEME", "Color theme: dark or light"},
		{"BYDLAK_OPENAI_API_KEY", "OpenAI-compatible API key"},
		{"BYDLAK_ANTHROPIC_API_KEY", "Anthropic API key"},
		{"BYDLAK_GOOGLE_API_KEY", "Google API key"},
	}
	for _, e := range envs {
		printHelpFlag(w, e.name, e.desc)
	}
}

type helpFlag struct {
	name, desc string
}

const helpNameWidth = 30

func printSection(w io.Writer, title, body string) {
	if title != "" {
		_, _ = fmt.Fprintln(w, title)
	}
	if body != "" {
		_, _ = fmt.Fprintln(w, body)
	}
}

func printHelpFlag(w io.Writer, name, desc string) {
	lines := wrapHelp(desc, 72-helpNameWidth)
	if len(lines) == 0 {
		_, _ = fmt.Fprintf(w, "  %-*s\n", helpNameWidth, name)
		return
	}
	_, _ = fmt.Fprintf(w, "  %-*s %s\n", helpNameWidth, name, lines[0])
	for _, ln := range lines[1:] {
		_, _ = fmt.Fprintf(w, "  %-*s %s\n", helpNameWidth, "", ln)
	}
}

func wrapHelp(text string, width int) []string {
	if width < 16 {
		width = 16
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	var b strings.Builder
	for _, word := range words {
		if b.Len() == 0 {
			b.WriteString(word)
			continue
		}
		if b.Len()+1+len(word) > width {
			lines = append(lines, b.String())
			b.Reset()
			b.WriteString(word)
			continue
		}
		b.WriteByte(' ')
		b.WriteString(word)
	}
	if b.Len() > 0 {
		lines = append(lines, b.String())
	}
	return lines
}
