package piwire

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/managedskills"
)

func TestManagedSkillsHostStartup(t *testing.T) {
	home, checkout, other, source := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BYDLAK_SKILLS_AUTO_UPDATE", "true")
	t.Chdir(checkout)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for _, dir := range []string{checkout, other, source} {
		git(dir, "init", "-qb", "chosen")
	}
	root, err := managedskills.CheckoutRoot(ctx, checkout)
	must(err)
	otherRoot, err := managedskills.CheckoutRoot(ctx, other)
	must(err)
	doc := filepath.Join(source, "SKILL.md")
	commit := func(body string) string {
		t.Helper()
		must(os.WriteFile(doc, []byte(body), 0o600))
		git(source, "add", "SKILL.md")
		git(source, "commit", "-qm", "fixture")
		return git(source, "rev-parse", "HEAD")
	}
	rev1 := commit("first snapshot")
	cache, err := managedskills.OpenPrivate(AgentConfigDir(), true)
	must(err)
	t.Cleanup(func() { _ = cache.Close() })
	for _, item := range [][2]string{{root, "demo"}, {otherRoot, "other"}, {"", "pinned"}, {"", "global"}} {
		must(cache.Install(ctx, item[0], item[1], source, "chosen"))
	}
	must(cache.Pin(ctx, "", "pinned", true))
	store, err := OpenStore(filepath.Join(t.TempDir(), "sessions.db"))
	must(err)
	t.Cleanup(func() { _ = store.Close() })
	start := func() *Host {
		t.Helper()
		host, err := Assemble(HostConfig{Config: Config{Model: "fake"}, Store: store})
		must(err)
		return host
	}
	turnPrompt := func(host *Host, sid core.SessionID) string {
		t.Helper()
		conv, err := host.Engine.StartSession(ctx, sid)
		must(err)
		conv.Send(core.PromptIntent{Text: "hello"})
		_, err = engine.Drive(ctx, conv, nil)
		must(err)
		events, err := store.Events(ctx, sid)
		must(err)
		for _, event := range events {
			if c, ok := event.Payload.(core.ConfigPayload); ok {
				return c.SystemPrompt
			}
		}
		t.Fatal("turn did not record its system prompt")
		return ""
	}
	claim := func() []string {
		t.Helper()
		msgs, err := store.ClaimOutboxFor(ctx, "skills-test", core.PrincipalLocal, nil)
		must(err)
		var texts []string
		for _, msg := range msgs {
			texts = append(texts, msg.Text)
		}
		return texts
	}
	entry := func(scope, name string) managedskills.Entry {
		t.Helper()
		entries, err := cache.List(ctx, scope)
		must(err)
		for _, e := range entries {
			if e.Name == name && e.Scope == scope {
				return e
			}
		}
		t.Fatalf("missing %s in %q", name, scope)
		return managedskills.Entry{}
	}
	first := start()
	rev2 := commit("second snapshot")
	before := entry(root, "demo")
	prompt := turnPrompt(first, "fresh-task")
	first.Cleanup()
	if !strings.Contains(prompt, "first snapshot") || strings.Contains(prompt, "second snapshot") || entry(root, "demo") != before || len(claim()) != 0 {
		t.Fatal("new task checked or consumed the advancing branch")
	}
	t.Setenv("BYDLAK_SKILLS_AUTO_UPDATE", "false")
	disabled := start()
	disabled.Cleanup()
	if entry(root, "demo") != before || len(claim()) != 0 {
		t.Fatal("disabled startup checked or updated the skill")
	}
	t.Setenv("BYDLAK_SKILLS_AUTO_UPDATE", "true")
	second := start()
	prompt = turnPrompt(second, "after-restart")
	second.Cleanup()
	updated := entry(root, "demo")
	if updated.Revision != rev2 || !strings.Contains(prompt, "second snapshot") || entry("", "pinned").Revision != rev1 || entry("", "global").Revision != rev2 || entry(otherRoot, "other").Revision != rev1 {
		t.Fatal("startup did not update only the global and current checkout scopes")
	}
	notices := claim()
	if len(notices) != 2 || !strings.Contains(strings.Join(notices, "\n"), "Managed skill demo") || !strings.Contains(strings.Join(notices, "\n"), rev1+" → "+rev2+" at "+updated.Updated) {
		t.Fatalf("unexpected feed notices: %v", notices)
	}
	must(os.Rename(source, source+"-offline"))
	t.Cleanup(func() { _ = os.Rename(source+"-offline", source) })
	offline := start()
	defer offline.Cleanup()
	afterOffline := entry(root, "demo")
	if !strings.Contains(turnPrompt(offline, "offline"), "second snapshot") || afterOffline.Revision != rev2 || afterOffline.Updated != updated.Updated || afterOffline.Checked == updated.Checked || len(claim()) != 0 {
		t.Fatal("offline startup did not retain the last good revision")
	}
}
