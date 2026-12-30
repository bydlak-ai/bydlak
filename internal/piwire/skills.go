package piwire

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/bydlak-ai/bydlak/internal/agent/pi"
	"github.com/bydlak-ai/bydlak/internal/managedskills"
	"github.com/bydlak-ai/bydlak/internal/outbox"
)

func startupSkills(cwd, agentDir string, sessionStore any, logger *slog.Logger) func(string) []pi.Skill {
	if agentDir == "" {
		return nil
	}
	warn := func(message string, err error) {
		if logger != nil {
			logger.Warn(message, "err", err)
		}
	}
	store, err := managedskills.OpenPrivate(agentDir, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		warn("managed skills store unavailable", err)
		return nil
	}
	defer func() { _ = store.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	scope, _ := managedskills.CheckoutRoot(ctx, cwd)
	enabled, parseErr := strconv.ParseBool(os.Getenv("BYDLAK_SKILLS_AUTO_UPDATE"))
	if parseErr != nil || enabled {
		updates, err := store.CheckStartup(ctx, scope)
		if err != nil {
			warn("managed skills startup check incomplete; keeping cached revisions", err)
		}
		for _, update := range updates {
			where := "global"
			if update.Scope != "" {
				where = fmt.Sprintf("checkout:%q", update.Scope)
			}
			text := fmt.Sprintf("Managed skill %s (%s) updated: %s → %s at %s", update.Name, where, update.OldRevision, update.Revision, update.Updated)
			if feed, ok := sessionStore.(outbox.Store); ok {
				if err := feed.Notify(context.Background(), text, ""); err != nil {
					warn("managed skill update notice not queued", err)
				}
			}
			if logger != nil {
				logger.Info(text)
			}
		}
	}
	cancel()
	entries, err := store.Cached(context.Background())
	if err != nil {
		warn("managed skills cache unavailable", err)
		return nil
	}
	return pi.ManagedSkillsSnapshot(cwd, scope, entries)
}
