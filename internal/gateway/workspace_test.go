package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkspacePortIndependentRestore(t *testing.T) {
	start := func(root string) *httptest.Server { return httptest.NewServer((&Server{Root: root}).Handler()) }
	request := func(s *httptest.Server, method, key, body string, status int) (string, string) {
		t.Helper()
		req, err := http.NewRequest(method, s.URL+"/api/workspace", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Workspace-Key", key)
		res, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		out, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s: %d %s (%v)", method, res.StatusCode, out, err)
		}
		return res.Header.Get("X-Workspace-Key"), string(out)
	}
	roots := []string{t.TempDir(), t.TempDir()}
	servers := []*httptest.Server{start(roots[0]), start(roots[1])}
	var keys [2]string
	layouts := []string{`{"version":1,"layout":{"tabs":[{"key":1}],"focusedPane":1}}`, `{"version":1,"layout":{"tabs":[{"key":2}],"focusedPane":2}}`}
	for i, s := range servers {
		keys[i], _ = request(s, "GET", "", "", 204)
		request(s, "PUT", keys[i], layouts[i], 204)
		s.Close()
	}
	for i := 1; i >= 0; i-- {
		s := start(roots[i])
		defer s.Close()
		request(s, "PUT", keys[1-i], layouts[1-i], 409)
		request(s, "PUT", keys[i], "{", 400)
		request(s, "PUT", keys[i], strings.Repeat("x", workspaceLimit+1), 413)
		key, body := request(s, "GET", "", "", 200)
		if key != keys[i] || body != layouts[i] {
			t.Fatalf("wrong layout after restart: %q, %q", key, body)
		}
	}
}
