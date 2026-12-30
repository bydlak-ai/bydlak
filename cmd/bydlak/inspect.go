package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/tool/coding"
)

type inspectClock struct{}

func (inspectClock) Now() time.Time { return time.Now() }

func runInspect(cli cliConfig, args []string) error {
	if cli.serve || cli.web != "" || cli.session != "" || cli.continue_ || cli.approve {
		return fmt.Errorf("inspect requires a new one-shot session; web, serve, resume and approval are unavailable")
	}
	root, err := filepath.Abs(cli.workspace)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("inspect workspace is not a directory: %s", root)
	}
	// The code index for root, when indexing is on for it: inspect gets the
	// read-only search tools too. It indexes in the background.
	search := piwire.StartCodeIntel(root, piwire.NewLogger())
	defer search.Close()
	tools, err := coding.NewInspectRuntime(root, search)
	if err != nil {
		return err
	}
	prompt := "Inspect the workspace and report findings with file and line references. Only local read-only navigation tools are available."
	if codeintel.ToolsEnabled(search) {
		prompt += " To find code, use search_code each time you look for something; use find_symbol for a definition you can name, and grep only to list every occurrence of an exact string."
	}
	cfg := piwire.LoadInspectConfig()
	if cli.model != "" {
		cfg.Model = cli.model
	}
	cfg.WarnIfNoLLM(os.Stderr)
	provider, closeUsage := cfg.MeterProvider(root, piwire.NewLogger())
	defer closeUsage()
	eng := engine.New(provider, tools, fake.NewStore(), inspectClock{}, engine.Config{Model: cfg.Model, Reasoning: cfg.Reasoning, SystemPrompt: prompt + " Workspace: " + root})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	task := strings.TrimSpace(firstNonEmpty(cli.query, cli.prompt) + " " + strings.Join(args, " "))
	return oneShot(ctx, eng, nil, cfg, task, "", false, true)
}
