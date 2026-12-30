//go:build codeintel

package pi

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/obs"
)

// U11 verification: against the real engine indexing this repository, an
// exploratory grep that matches nothing gets the automatic-help block, and
// the test prints the grep result as the agent sees it.
func TestRealAssistOnExploratoryGrep(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	root, _ = filepath.EvalSymlinks(root)
	o := Options{Cwd: root, CodeIntel: realSupervisor(t, root)}
	_, rt, err := o.buildForRoot(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Warm the engine up in another session, so the measured grep is not
	// paying for first-query start-up (and this session has not searched).
	warm := obs.With(context.Background(), obs.Correlation{SessionID: "warm", TurnID: 1})
	if res := rt.Dispatch(warm, core.ToolCall{ID: "w", Name: "search_code", Args: []byte(`{"query":"warm up"}`)}); res.IsError {
		t.Fatalf("warm-up search: %s", res.Content)
	}

	// The bracketed spaces keep this pattern from matching its own source.
	ctx := obs.With(context.Background(), obs.Correlation{SessionID: "s", TurnID: 1})
	res := rt.Dispatch(ctx, core.ToolCall{ID: "c", Name: "grep", Args: []byte(`{"pattern":"ignore[ ]file[ ]approval[ ]policy"}`)})
	t.Logf("grep result:\n%s\n\nDetails: %s", res.Content, res.Details)
	// Joined at run time so this file never holds the phrase itself.
	query := strings.Join([]string{"ignore", "file", "approval", "policy"}, " ")
	if !strings.HasPrefix(res.Content, "No matches found\n\n"+codeintel.AssistHeader("grep", query)+"\n<repository-data ") {
		t.Fatalf("no automatic help on an exploratory grep:\n%s", res.Content)
	}
	m := assistMarker(t, res.Details)
	if m == nil || len(m.Hits) == 0 || len(m.Hits) > codeintel.AssistMaxHits || m.Tokens > codeintel.AssistBudget {
		t.Fatalf("marker %+v", m)
	}
	found := false
	for _, h := range m.Hits {
		found = found || strings.HasPrefix(h, "internal/agent/pi/ignore_approval.go:")
	}
	if !found {
		t.Fatalf("ignore_approval.go not attached: %v", m.Hits)
	}
}
