package plan

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const MissionRefVerifier = "local-bare-ref"

var missionOID = regexp.MustCompile(`^[0-9a-f]{40}$`)
var missionBranch = regexp.MustCompile(`^refs/heads/[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

type MissionRefUpdate struct {
	Repository, Ref, Before, After string
}

func MissionRefSubject(p MissionRefUpdate) string {
	return p.Repository + ":" + p.Ref + ":" + p.Before + ":" + p.After
}

func validateMissionRef(c MissionCriterion) error {
	p := c.Publish
	if p == nil {
		return nil
	}
	if c.Create != nil || !filepath.IsAbs(p.Repository) || filepath.Clean(p.Repository) != p.Repository || !missionBranch.MatchString(p.Ref) || !missionOID.MatchString(p.Before) || !missionOID.MatchString(p.After) || p.Before == p.After || c.Verifier != MissionRefVerifier || c.Subject != MissionRefSubject(*p) {
		return fmt.Errorf("publication requires a canonical local bare repository, exact branch and distinct full before/after commit IDs")
	}
	return nil
}

func observeMissionRef(ctx context.Context, p MissionRefUpdate, issue bool) (bool, string) {
	real, err := filepath.EvalSymlinks(p.Repository)
	if err != nil || real != p.Repository {
		return false, "publication repository is unavailable or not canonical"
	}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"--git-dir", p.Repository, "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false"}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0"}
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	bare, err := git("rev-parse", "--is-bare-repository")
	if err != nil || bare != "true" {
		return false, "publication target is not a local bare repository"
	}
	if _, err := git("symbolic-ref", "-q", p.Ref); err == nil {
		return false, "publication refuses a symbolic branch"
	}
	current, err := git("show-ref", "--verify", "--hash", p.Ref)
	if err != nil {
		return false, "could not verify publication branch"
	}
	if current == p.After {
		return true, ""
	}
	if !issue || current != p.Before {
		return false, "publication tip differs from receipt; no ref was changed"
	}
	kind, err := git("cat-file", "-t", p.After)
	if err != nil || kind != "commit" {
		return false, "authorized commit must already be present in the bare repository"
	}
	if _, err := git("merge-base", "--is-ancestor", p.Before, p.After); err != nil {
		return false, "publication is not a verified fast-forward"
	}
	if _, err := git("update-ref", "--no-deref", p.Ref, p.After, p.Before); err != nil {
		return false, "publication ref changed or update failed; inspect before retrying"
	}
	current, err = git("show-ref", "--verify", "--hash", p.Ref)
	if err != nil || current != p.After {
		return false, "could not verify the updated publication tip"
	}
	return true, ""
}
