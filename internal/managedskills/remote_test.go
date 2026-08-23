package managedskills

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteSkillLifecycle(t *testing.T) {
	ctx := t.Context()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	src, tools := t.TempDir(), t.TempDir()
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, realGit, append([]string{"-C", src, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	git("init", "-qb", "chosen")
	commit := func(body string) {
		write(filepath.Join(src, "SKILL.md"), body, 0600)
		git("add", "SKILL.md")
		git("commit", "-qm", "fixture")
	}
	commit("first")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	const remote = "https://example.invalid/skills.git"
	write(filepath.Join(tools, "git"), "#!/bin/bash\nargs=(\"$@\")\nfor i in \"${!args[@]}\"; do\n if [[ ${args[i]} == "+quote(remote)+" ]]; then\n  [[ $GIT_ALLOW_PROTOCOL == https && $GIT_CONFIG_GLOBAL == /dev/null && $GIT_TERMINAL_PROMPT == 0 ]] || exit 99\n  args[i]="+quote("file://"+src)+"\n  export GIT_ALLOW_PROTOCOL=file\n fi\ndone\nexec "+quote(realGit)+" \"${args[@]}\"\n", 0700)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	store, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.Install(ctx, "", "fixture", remote, "chosen"); err != nil {
		t.Fatal(err)
	}
	read := func() Entry {
		items, err := store.List(ctx, "")
		if err != nil || len(items) != 1 {
			t.Fatalf("list: %+v %v", items, err)
		}
		return items[0]
	}
	first := read()
	if first.Instructions != "first" || first.Source != remote {
		t.Fatal(first)
	}
	commit("second")
	if got := read(); got.Revision != first.Revision {
		t.Fatal("cache read fetched a revision")
	}
	updates, err := store.CheckStartup(ctx, "")
	if err != nil || len(updates) != 1 {
		t.Fatalf("update: %+v %v", updates, err)
	}
	second := read()
	if second.Revision == first.Revision || second.Instructions != "second" {
		t.Fatal(second)
	}
	if err := os.Rename(src, src+"-offline"); err != nil {
		t.Fatal(err)
	}
	if updates, err = store.CheckStartup(ctx, ""); err == nil || len(updates) != 0 {
		t.Fatalf("offline: %+v %v", updates, err)
	}
	if got := read(); got.Revision != second.Revision || got.Updated != second.Updated {
		t.Fatal(got)
	}
}

func TestRemoteSkillSourceRestrictions(t *testing.T) {
	for _, src := range []string{"http://example.test/skill", "ssh://example.test/skill", "file:///tmp/skill", "https://key@example.test/skill", "https://example.test/skill?token=key", "https://example.test/skill#frag", "https://example.test/skill?"} {
		if IsRemoteSource(src) {
			t.Errorf("accepted %q", src)
		}
	}
}
