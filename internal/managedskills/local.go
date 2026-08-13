package managedskills

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var localGitEnv = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1"}

// CheckoutRoot identifies a checkout, not a shared repository or branch, so
// linked worktrees can have independent installs.
func CheckoutRoot(ctx context.Context, dir string) (string, error) {
	c := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "-C", dir, "rev-parse", "--show-toplevel")
	c.Env = localGitEnv
	out, err := c.Output()
	if err != nil {
		return "", err
	}
	root := strings.TrimSuffix(string(out), "\n")
	if !filepath.IsAbs(root) {
		return "", errors.New("expected an absolute checkout root")
	}
	return filepath.EvalSymlinks(root)
}

// OpenPrivate finds the host's store outside the checkout. Only explicit
// installs should create it; launches without installs need no skills state.
func OpenPrivate(agentDir string, create bool) (*Store, error) {
	if !filepath.IsAbs(agentDir) {
		return nil, errors.New("managed skills require an absolute agent config directory")
	}
	path := filepath.Join(agentDir, "managed-skills.db")
	if create {
		if err := os.MkdirAll(agentDir, 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			if err := f.Close(); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("managed skills database must be a regular file")
	}
	return Open(path)
}
