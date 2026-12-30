//go:build codeintel

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/piwire"
	"github.com/bydlak-ai/bydlak/internal/tool/coding"
)

// realFixture is fixtureRepo with a little more code, indexed by the real
// embedded engine; it returns the repo and its started engine.
func realFixture(t *testing.T) (string, *codeintel.Supervisor) {
	t.Helper()
	isolate(t)
	repo := fixtureRepo(t)
	more := map[string]string{
		"pkg/client.go": "package pkg\n\n// Client sends requests and retries failures with backoff.\ntype Client struct{ retries int }\n\n// Do sends one request, retrying up to MaxRetries times.\nfunc (c *Client) Do() error { return nil }\n",
		"README.md":     "# fixture\n\nRetries are configured in pkg/retry.go.\n",
	}
	for name, body := range more {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sup := piwire.StartCodeIntel(repo, nil)
	t.Cleanup(sup.Close)
	deadline := time.Now().Add(60 * time.Second)
	for sup.State().Phase != codeintel.PhaseReady {
		if time.Now().After(deadline) {
			t.Fatalf("engine not ready: %+v", sup.State())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return repo, sup
}

// With the real engine, bydlak search --json lists search_code's hits for the
// same query in the same order, and the blocked secret/ never shows.
func TestSearchCLIRealEngine(t *testing.T) {
	repo, sup := realFixture(t)
	const query = "where are retries configured"
	rt, err := coding.NewInspectRuntime(repo, sup)
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(codeintel.SearchArgs{Query: query})
	res := rt.Dispatch(t.Context(), core.ToolCall{ID: "a", Name: "search_code", Args: args})
	if res.IsError {
		t.Fatal(res.Content)
	}
	agent := codeintel.ParseSearchHits(res.Content)
	if len(agent) == 0 {
		t.Fatalf("no hits:\n%s", res.Content)
	}

	var text, js bytes.Buffer
	if err := runSearch(t.Context(), &text, repo, []string{query}); err != nil {
		t.Fatal(err)
	}
	if err := runSearch(t.Context(), &js, repo, []string{query, "--json"}); err != nil {
		t.Fatal(err)
	}
	var got searchOutput
	if err := json.Unmarshal(js.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, js.String())
	}
	if !slices.Equal(got.Hits, agent) {
		t.Fatalf("CLI hits %+v\nsearch_code hits %+v", got.Hits, agent)
	}
	if got.State != "ready" || got.Coverage == nil || *got.Coverage != 100 {
		t.Fatalf("json header %+v", got)
	}
	for _, out := range []string{text.String(), js.String(), res.Content} {
		if strings.Contains(out, "retry_token") || strings.Contains(out, "s3cr3t") {
			t.Fatalf("blocked file in output:\n%s", out)
		}
	}
	t.Logf("bydlak search %q:\n%s", query, text.String())
	t.Logf("bydlak search %q --json:\n%s", query, js.String())
}

func TestIndexStatusRealEngine(t *testing.T) {
	repo, _ := realFixture(t)
	var out bytes.Buffer
	if err := runIndex(t.Context(), &out, repo, piwire.AgentConfigDir(), []string{"status"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"State:         ready", "Files:         ", "Chunks:        ", "Languages:     ", "go ", "Last refresh:  2", "Coverage:      100%", "Cache:         ", "(read-write)"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status lacks %q:\n%s", want, out.String())
		}
	}
	t.Logf("bydlak index status:\n%s", out.String())
}

// F4 with the real engine: an MCP client lists the three tools and a
// search_code call returns hits without the blocked secret/.
func TestMCPRealEngine(t *testing.T) {
	repo, _ := realFixture(t)
	c, closeClient, done := mcpClient(t, repo)
	defer func() {
		closeClient()
		if err := <-done; err != nil {
			t.Logf("mcp server: %v", err)
		}
	}()
	tools, err := c.ListTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools {
		names = append(names, tl.Name)
	}
	if !slices.Equal(names, []string{"search_code", "outline", "find_symbol"}) {
		t.Fatalf("tools %v", names)
	}
	text, isErr, err := c.CallTool(t.Context(), "search_code", json.RawMessage(`{"query":"retry token"}`))
	if err != nil || isErr || !strings.Contains(text, "pkg/") || strings.Contains(text, "retry_token") || strings.Contains(text, "s3cr3t") {
		t.Fatalf("search_code over mcp: %q %v %v", text, isErr, err)
	}
	text, isErr, err = c.CallTool(t.Context(), "find_symbol", json.RawMessage(`{"name":"Client"}`))
	if err != nil || isErr || !strings.Contains(text, "pkg/client.go") {
		t.Fatalf("find_symbol over mcp: %q %v %v", text, isErr, err)
	}
}

// A second engine for a workspace whose writer lock a running engine holds
// runs read-only (KTD6), status says so, and purge refuses the held cache
// until --force.
func TestIndexReadOnlyAndPurgeLockRealEngine(t *testing.T) {
	repo, _ := realFixture(t)
	other := codeintel.New(codeintel.Options{Root: repo})
	other.Start()
	defer other.Close()
	deadline := time.Now().Add(60 * time.Second)
	for other.State().Phase != codeintel.PhaseReady {
		if time.Now().After(deadline) {
			t.Fatalf("second engine not ready: %+v", other.State())
		}
		time.Sleep(20 * time.Millisecond)
	}
	useIndex(t, keepOpen{other})
	var out bytes.Buffer
	if err := runIndex(t.Context(), &out, repo, "", []string{"status"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "read-only: another Bydlak process writes it") {
		t.Fatalf("second engine status:\n%s", out.String())
	}
	err := runIndex(t.Context(), &out, repo, "", []string{"purge"})
	if err == nil || !strings.Contains(err.Error(), "writer lock") {
		t.Fatalf("purge while the engine holds the lock: %v", err)
	}
	t.Logf("purge refused: %v", err)
	cache, _ := codeintel.CacheDir(repo)
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("cache gone after a refused purge: %v", err)
	}
}

// keepOpen lets a test hand runIndex an engine it closes itself.
type keepOpen struct{ *codeintel.Supervisor }

func (keepOpen) Close() {}
