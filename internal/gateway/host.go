package gateway

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// hostJSON is the static context the shell shows: where this host works, on
// which branch, and which build it is. Each field is omitted when unknown, so
// the UI leaves it out instead of guessing.
type hostJSON struct {
	Workspace string `json:"workspace,omitempty"` // Root, with $HOME shortened to ~
	Branch    string `json:"branch,omitempty"`    // current git branch; "" outside a repo or on a detached HEAD
	Version   string `json:"version,omitempty"`
}

// handleHost reads the branch on each request: it changes under a running host
// whenever someone checks out another branch, and the call is cheap.
func (s *Server) handleHost(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	out := hostJSON{Version: s.Version}
	if s.Root != "" {
		out.Workspace = shortenHome(s.Root)
		out.Branch = gitBranch(r.Context(), s.Root)
	}
	writeJSON(w, out)
}

func gitBranch(ctx context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(string(raw))
	if branch == "HEAD" { // detached: there is no branch to name
		return ""
	}
	return branch
}

func shortenHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rest)
	}
	return path
}
