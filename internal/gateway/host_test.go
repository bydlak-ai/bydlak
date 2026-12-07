package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func getHost(t *testing.T, s *Server) hostJSON {
	t.Helper()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/api/host")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	var out hostJSON
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHostReportsWorkspaceBranchAndVersion(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "code", "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "trunk")
	git("-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "--allow-empty", "-m", "init")

	got := getHost(t, &Server{Root: root, Version: "v1.2.3"})
	if got.Workspace != "~/code/repo" || got.Branch != "trunk" || got.Version != "v1.2.3" {
		t.Fatalf("host = %+v", got)
	}

	git("checkout", "-q", "-b", "feature")
	if got := getHost(t, &Server{Root: root}); got.Branch != "feature" || got.Version != "" {
		t.Fatalf("branch is read per request and unknown version is omitted: %+v", got)
	}

	git("checkout", "-q", "--detach")
	if got := getHost(t, &Server{Root: root}); got.Branch != "" {
		t.Fatalf("detached HEAD names no branch: %+v", got)
	}
}

func TestHostOutsideARepoOmitsBranch(t *testing.T) {
	got := getHost(t, &Server{Root: t.TempDir()})
	if got.Branch != "" || got.Workspace == "" {
		t.Fatalf("host = %+v", got)
	}
	if got := getHost(t, &Server{}); got != (hostJSON{}) {
		t.Fatalf("no root, no version: %+v", got)
	}
}
