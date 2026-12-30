package providerkit

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/core"
)

// MergeUsage keeps the last reported value for each field of a cumulative
// response, without adding snapshots or overwriting counts with omissions.
func MergeUsage(dst *core.ReportedUsage, src core.ReportedUsage) {
	for _, pair := range []struct {
		dst **int
		src *int
	}{
		{&dst.PromptTokens, src.PromptTokens},
		{&dst.CompletionTokens, src.CompletionTokens},
		{&dst.TotalTokens, src.TotalTokens},
		{&dst.CacheReadTokens, src.CacheReadTokens},
		{&dst.CacheWriteTokens, src.CacheWriteTokens},
		{&dst.ReasoningTokens, src.ReasoningTokens},
		{&dst.UncachedPromptTokens, src.UncachedPromptTokens},
		{&dst.CandidateTokens, src.CandidateTokens},
		{&dst.ToolUsePromptTokens, src.ToolUsePromptTokens},
	} {
		if pair.src != nil && *pair.src >= 0 {
			*pair.dst = pair.src
		}
	}
	if src.Cost != nil {
		dst.Cost = src.Cost
	}
}

func UsageFromReport(r core.ReportedUsage) *core.Usage {
	if r == (core.ReportedUsage{}) {
		return nil
	}
	return &core.Usage{
		PromptTokens:       Value(r.PromptTokens),
		CompletionTokens:   Value(r.CompletionTokens),
		TotalTokens:        Value(r.TotalTokens),
		CachedPromptTokens: Value(r.CacheReadTokens),
		Reported:           &r,
	}
}

func Value(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func ReportedCost(raw json.RawMessage, baseURL string) *core.ReportedCost {
	value := strings.TrimSpace(string(raw))
	if value == "" || value[0] < '0' || value[0] > '9' || !json.Valid([]byte(value)) {
		return nil
	}
	cost := &core.ReportedCost{Amount: json.Number(value)}
	if u, err := url.Parse(baseURL); err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), "openrouter.ai") {
		cost.Unit = "openrouter_credit"
	}
	return cost
}
