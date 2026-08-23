package managedskills

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func IsRemoteSource(src string) bool {
	u, err := url.Parse(src)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && !strings.ContainsAny(src, "\r\n\t")
}

func remoteSnapshot(ctx context.Context, src, ref string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "bydlak-skill-")
	if err != nil {
		return "", "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "HOME=" + dir}
	repo := filepath.Join(dir, "repo.git")
	init := exec.CommandContext(ctx, "git", "init", "--bare", "--template=", repo)
	init.Env = env
	if err := init.Run(); err != nil {
		return "", "", fmt.Errorf("initialize skill snapshot: %w", err)
	}
	git := gitRunner(ctx, repo, env)
	if _, err := git("check-ref-format", ref); err != nil {
		return "", "", fmt.Errorf("invalid skill branch: %w", err)
	}
	if _, err := git("-c", "http.followRedirects=false", "-c", "credential.helper=", "fetch", "--no-tags", "--no-recurse-submodules", "--depth=1", "--", src, ref+":refs/heads/snapshot"); err != nil {
		return "", "", fmt.Errorf("fetch skill branch: %w", err)
	}
	return readSnapshot(git, "refs/heads/snapshot")
}
