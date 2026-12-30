package piwire

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/agent"
	"github.com/bydlak-ai/bydlak/internal/agent/pi"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/usageledger"
)

func TestEstimateCacheTiers(t *testing.T) {
	rate := UsageRate{Input: new(2.0), Output: new(5.0), CacheRead: new(0.5), CacheWrite: new(3.0)}
	usage := usageledger.Tokens{Input: 100, Output: 10, CacheRead: new(int64(40)), CacheWrite: new(int64(20))}
	if got := rate.estimate(&usage); got == nil || *got != 210 {
		t.Fatalf("expected 210 microdollars, got %v", got)
	}
	usage.CacheWrite = nil
	if got := rate.estimate(&usage); got != nil {
		t.Fatal("missing tier must leave cost unknown")
	}
	usage.CacheWrite = new(int64(61))
	if got := rate.estimate(&usage); got != nil {
		t.Fatal("tiers exceeding inclusive input must leave cost unknown")
	}
	flat := UsageRate{Input: rate.Input, Output: rate.Output}
	if got := flat.estimate(&usage); got == nil || *got != 250 {
		t.Fatal("flat pricing must retain inclusive input")
	}
}

func TestReportedMicroUSD(t *testing.T) {
	for _, tc := range []struct {
		cost core.ReportedCost
		want int64
	}{{core.ReportedCost{Unit: "openrouter_credit", Amount: "1.0000005"}, 1000001}, {core.ReportedCost{Unit: "openrouter_credit", Amount: "0"}, 0}, {core.ReportedCost{Unit: "openrouter_credit", Amount: "9.999999999999999e15"}, -1}, {core.ReportedCost{Amount: "1.99"}, -1}} {
		got := reportedMicroUSD(&tc.cost)
		if (got == nil) != (tc.want < 0) || got != nil && *got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
}

func TestGlobalUsageDelegateRetry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const secret = "fixture-secret-only"
	const prompt = "fixture-private-prompt"
	t.Setenv("TEST_USAGE_KEY", secret)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("missing fixture key")
		}
		if calls.Add(1) == 1 {
			http.Error(w, secret, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	cfg := Config{HasLLM: true, BaseURL: server.URL, KeyEnv: "TEST_USAGE_KEY", ProviderName: "openai", Model: "fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	a, b := t.TempDir(), t.TempDir()
	capture := cfg.openUsage(nil)
	if capture == nil {
		t.Fatal("ledger unavailable")
	}
	func() {
		defer capture.close()
		child, err := pi.NewAgent(pi.Options{Provider: cfg.NewProvider(), ProviderForRoot: func(root string, p ports.LLMProvider) ports.LLMProvider { return capture.wrap(p, repoUsageID(root)) }, Model: cfg.Model, Cwd: a, Store: fake.NewStore(), Clock: fake.NewClock(), RetryAttempts: 2}, func() core.SessionID { return "child" })
		if err != nil {
			t.Fatal(err)
		}
		res, err := child.Run(ctx, agent.Task{Instruction: prompt, Grant: agent.Grant{Env: agent.EnvironmentRef{Path: b}}}, nil)
		if err != nil || res.Text != "ok" {
			t.Fatalf("delegate: %+v %v", res, err)
		}
	}()
	p, closeUsage := cfg.MeterProvider(a, nil)
	chunks, err := p.Stream(ctx, core.LLMRequest{Model: cfg.Model, Messages: []core.Message{{Role: core.RoleUser, Content: prompt}}})
	if err != nil {
		t.Fatal(err)
	}
	for range chunks {
	}
	closeUsage()
	l, err := usageledger.Open(AgentConfigDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	for repo, want := range map[string]int64{repoUsageID(a): 1, repoUsageID(b): 2, "": 3} {
		rows, err := l.Report(ctx, usageledger.Query{Repo: repo})
		if err != nil || len(rows) != 1 {
			t.Fatalf("report: %v %v", rows, err)
		}
		r := rows[0]
		missing := int64(1)
		if want == 1 {
			missing = 0
		}
		if r.Attempts != want || r.MissingUsage != missing || r.Input != 7*(want-missing) || r.Output != 2*(want-missing) || r.UnknownCost != want || r.EstimatedMicroUSD != nil {
			t.Fatal(r)
		}
	}
	data, err := os.ReadFile(filepath.Join(AgentConfigDir(), "usage.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{secret, prompt} {
		if bytes.Contains(data, []byte(v)) {
			t.Fatal("private fixture text persisted")
		}
	}
}
