package codeintel

import (
	"context"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bydlak-ai/bydlak/internal/core"
)

func impactEvidence(b Backend, sessions *AssistSessions, opts AssistOptions) func(context.Context, core.SessionID, string, string) string {
	return boundedEvidence(sessions, opts, "change impact", func(ctx context.Context, path, symbol string) []assistHit {
		if !token.IsIdentifier(symbol) || !strings.HasSuffix(path, ".go") {
			return nil
		}
		root, err := filepath.EvalSymlinks(opts.Root)
		if err != nil {
			return nil
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		abs, err := filepath.EvalSymlinks(path)
		if err != nil || abs != filepath.Clean(path) || !within(abs, root) {
			return nil
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || (opts.Check != nil && opts.Check(rel, abs) != nil) || NewPolicy(root).Classify(abs).Class != Allowed {
			return nil
		}
		return impactCandidates(rel, symbol, initialHits(ctx, b, opts, symbol))
	})
}

func impactCandidates(edited, symbol string, hits []assistHit) []assistHit {
	call := regexp.MustCompile(`\b` + regexp.QuoteMeta(symbol) + `\s*\(`)
	seen := map[string]bool{}
	var result []assistHit
	for _, h := range hits {
		i := strings.LastIndexByte(h.key, ':')
		if i < 0 {
			continue
		}
		path := h.key[:i]
		if path == edited || filepath.Ext(path) != ".go" {
			continue
		}
		references := false
		for _, line := range h.body {
			if call.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "func "+symbol+"(") {
				references = true
				break
			}
		}
		kind := ""
		switch {
		case strings.HasSuffix(path, "_test.go"):
			if references || path == strings.TrimSuffix(edited, ".go")+"_test.go" {
				kind = "related test"
			}
		case references:
			kind = "possible caller"
		case filepath.Dir(path) == filepath.Dir(edited):
			kind = "sibling file"
		}
		if kind != "" && !seen[kind] {
			seen[kind] = true
			h.rest += " [" + kind + "]"
			result = append(result, h)
		}
	}
	return result
}
