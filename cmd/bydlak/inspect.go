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

	"github.com/michalbe/bydlak/internal/engine"
	"github.com/michalbe/bydlak/internal/fake"
	"github.com/michalbe/bydlak/internal/piwire"
	"github.com/michalbe/bydlak/internal/tool/coding"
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
	tools, err := coding.NewInspectRuntime(root)
	if err != nil {
		return err
	}
	cfg := piwire.LoadInspectConfig()
	if cli.model != "" {
		cfg.Model = cli.model
	}
	cfg.WarnIfNoLLM(os.Stderr)
	provider, closeUsage := cfg.MeterProvider(root, piwire.NewLogger())
	defer closeUsage()
	eng := engine.New(provider, tools, fake.NewStore(), inspectClock{}, engine.Config{Model: cfg.Model, Reasoning: cfg.Reasoning, SystemPrompt: "Inspect the workspace and report findings with file and line references. Only local read-only navigation tools are available. Workspace: " + root})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	task := strings.TrimSpace(firstNonEmpty(cli.query, cli.prompt) + " " + strings.Join(args, " "))
	return oneShot(ctx, eng, nil, cfg, task, "", false, true)
}
