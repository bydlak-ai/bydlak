package plan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissionPublicationChecksAndRecoversExactRef(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "target.git")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid"}
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("git %v: %v: %s", args, e, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(root, "init", "--bare", "--object-format=sha1", repo)
	tree := git(repo, "mktree")
	before := git(repo, "commit-tree", tree, "-m", "before")
	after := git(repo, "commit-tree", tree, "-p", before, "-m", "after")
	ref := "refs/heads/main"
	git(repo, "update-ref", "--create-reflog", ref, before)
	p := MissionRefUpdate{Repository: repo, Ref: ref, Before: before, After: after}
	if ok, _ := observeMissionRef(ctx, p, false); ok {
		t.Fatal("unissued update passed verification")
	}
	if ok, why := observeMissionRef(ctx, p, true); !ok {
		t.Fatal(why)
	}
	if ok, why := observeMissionRef(ctx, p, false); !ok {
		t.Fatal(why)
	}
	if ok, why := observeMissionRef(ctx, p, true); !ok {
		t.Fatal(why)
	}
	if got := strings.Fields(git(repo, "reflog", "show", "--format=%H", ref)); len(got) != 2 || got[0] != after || got[1] != before {
		t.Fatalf("unexpected updates %v", got)
	}
	p.Before, p.After = after, before
	if ok, _ := observeMissionRef(ctx, p, true); ok {
		t.Fatal("accepted history rewrite")
	}
	if got := git(repo, "rev-parse", ref); got != after {
		t.Fatalf("ref changed to %s", got)
	}
}
