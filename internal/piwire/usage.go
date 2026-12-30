package piwire

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/modelcatalog"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/usageledger"
)

const usageWriteTimeout = 2 * time.Second

// MeterProvider equips the one-shot engine with the same capture as the host.
func (c Config) MeterProvider(root string, logger *slog.Logger) (ports.LLMProvider, func()) {
	p := c.NewProvider()
	capture := c.openUsage(logger)
	return capture.wrap(p, repoUsageID(root)), capture.close
}

type usageCapture struct {
	ledger   *usageledger.Ledger
	logger   *slog.Logger
	endpoint string
	rates    map[string]UsageRate
}

func (c Config) openUsage(logger *slog.Logger) *usageCapture {
	if !c.HasLLM {
		return nil
	}
	ledger, err := usageledger.Open(AgentConfigDir())
	if err != nil {
		if logger != nil {
			logger.Warn("usage ledger unavailable")
		}
		return nil
	}
	return &usageCapture{ledger: ledger, logger: logger, endpoint: endpointUsageID(c.BaseURL), rates: c.UsageRates[modelcatalog.EndpointID(c.BaseURL)]}
}

func (c *usageCapture) close() {
	if c != nil {
		_ = c.ledger.Close()
	}
}

func endpointUsageID(base string) string {
	if id := modelcatalog.EndpointID(base); id != "" {
		return fmt.Sprintf("endpoint:%x", sha256.Sum256([]byte(id)))
	}
	return "endpoint:unknown"
}

var usageLabel = regexp.MustCompile(`^[a-zA-Z0-9_./:+-]{1,512}$`)

func modelUsageID(model string) string {
	if model == "" {
		return "model:unknown"
	}
	if usageLabel.MatchString(model) && !strings.Contains(model, "://") && !strings.HasPrefix(model, "model:") {
		return model
	}
	return fmt.Sprintf("model:%x", sha256.Sum256([]byte(model)))
}

func repoUsageID(root string) string {
	if root == "" {
		return "repo:unknown"
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--show-toplevel").Output(); err == nil {
		root = strings.TrimSuffix(string(out), "\n")
	}
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical
	}
	if absolute, err := filepath.Abs(root); err == nil {
		root = absolute
	}
	name := filepath.Base(root)
	if !usageLabel.MatchString(name) || name == "." || name == "/" {
		name = "workspace"
	}
	return fmt.Sprintf("%s:%x", name, sha256.Sum256([]byte(root)))
}

func (c *usageCapture) wrap(p ports.LLMProvider, repo string) ports.LLMProvider {
	if c == nil {
		return p
	}
	return meteredProvider{LLMProvider: p, capture: c, repo: repo}
}

func (c *usageCapture) attempt(repo, model string) usageledger.Event {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return usageledger.Event{ID: fmt.Sprintf("attempt:%x", id), At: time.Now(), Repo: repo, Model: modelUsageID(model), Endpoint: c.endpoint}
}

func (c *usageCapture) record(event usageledger.Event, begin bool) {
	ctx, cancel := context.WithTimeout(context.Background(), usageWriteTimeout)
	defer cancel()
	write := c.ledger.Finish
	if begin {
		write = c.ledger.Begin
	}
	if _, err := write(ctx, event); err != nil && c.logger != nil {
		c.logger.Warn("usage ledger could not record provider attempt", "attempt", event.ID)
	}
}

type UsageRate struct {
	Input      *float64 `json:"input_usd_per_million"`
	Output     *float64 `json:"output_usd_per_million"`
	CacheRead  *float64 `json:"cache_read_usd_per_million"`
	CacheWrite *float64 `json:"cache_write_usd_per_million"`
}

func (r UsageRate) estimate(t *usageledger.Tokens) *int64 {
	if t == nil || t.InputUnknown || t.OutputUnknown || t.Input < 0 || t.Output < 0 || !validUsageRate(r.Input) || !validUsageRate(r.Output) {
		return nil
	}
	remaining := t.Input
	cost := float64(t.Output) * *r.Output
	for _, tier := range []struct {
		tokens *int64
		rate   *float64
	}{{t.CacheRead, r.CacheRead}, {t.CacheWrite, r.CacheWrite}} {
		if tier.rate == nil {
			continue
		}
		if !validUsageRate(tier.rate) || tier.tokens == nil || *tier.tokens < 0 || *tier.tokens > remaining {
			return nil
		}
		remaining -= *tier.tokens
		cost += float64(*tier.tokens) * *tier.rate
	}
	n := math.Round(cost + float64(remaining)**r.Input)
	if math.IsNaN(n) || n < 0 || n >= math.MaxInt64 {
		return nil
	}
	return new(int64(n))
}

func validUsageRate(rate *float64) bool {
	return rate != nil && *rate >= 0 && !math.IsInf(*rate, 0)
}

// OpenRouter credits are USD-denominated; purchase fees are separate (openrouter.ai/docs/faq).
func reportedMicroUSD(cost *core.ReportedCost) *int64 {
	if cost == nil || cost.Unit != "openrouter_credit" {
		return nil
	}
	s := cost.Amount.String()
	if len(s) > 256 || strings.HasPrefix(s, "-") {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || f > 1e13 {
		return nil
	}
	if f < 1e-8 {
		return new(int64(0))
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	r.Mul(r, big.NewRat(1000000, 1))
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Quo(r.Num(), r.Denom())
	if !n.IsInt64() {
		return nil
	}
	return new(n.Int64())
}

func ledgerTokens(r *core.ReportedUsage) *usageledger.Tokens {
	count := func(p *int) *int64 {
		if p == nil || *p < 0 {
			return nil
		}
		return new(int64(*p))
	}
	sum := func(base *int, extras ...*int) (int64, bool) {
		if base == nil || *base < 0 {
			return 0, true
		}
		n := int64(*base)
		for _, p := range extras {
			if p != nil {
				if *p < 0 || int64(*p) > math.MaxInt64-n {
					return 0, true
				}
				n += int64(*p)
			}
		}
		return n, false
	}
	t := &usageledger.Tokens{CacheRead: count(r.CacheReadTokens), CacheWrite: count(r.CacheWriteTokens), Reasoning: count(r.ReasoningTokens)}
	t.Input, t.InputUnknown = sum(r.PromptTokens, r.ToolUsePromptTokens)
	if r.UncachedPromptTokens != nil {
		t.Input, t.InputUnknown = sum(r.UncachedPromptTokens, r.CacheReadTokens, r.CacheWriteTokens)
	}
	t.Output, t.OutputUnknown = sum(r.CompletionTokens)
	if r.CandidateTokens != nil {
		t.Output, t.OutputUnknown = sum(r.CandidateTokens, r.ReasoningTokens)
	}
	return t
}

type meteredProvider struct {
	ports.LLMProvider
	capture *usageCapture
	repo    string
}

func (p meteredProvider) Stream(ctx context.Context, req core.LLMRequest) (<-chan core.LLMChunk, error) {
	event := p.capture.attempt(p.repo, req.Model)
	p.capture.record(event, true)
	chunks, err := p.LLMProvider.Stream(ctx, req)
	if err != nil {
		p.capture.record(event, false)
		return chunks, err
	}
	out := make(chan core.LLMChunk)
	go func() {
		defer close(out)
		for ch := range chunks {
			if ch.Usage != nil && ch.Usage.Reported != nil {
				event.Usage = ledgerTokens(ch.Usage.Reported)
				event.ReportedMicroUSD = reportedMicroUSD(ch.Usage.Reported.Cost)
				if ch.Usage.Reported.Cost == nil {
					event.EstimatedMicroUSD = p.capture.rates[req.Model].estimate(event.Usage)
				} else {
					event.EstimatedMicroUSD = nil
				}
			}
			if ch.Done || ch.Err != nil {
				p.capture.record(event, false)
				select {
				case out <- ch:
				case <-ctx.Done():
				}
				return
			}
			select {
			case out <- ch:
			case <-ctx.Done():
			}
		}
		p.capture.record(event, false)
	}()
	return out, nil
}
