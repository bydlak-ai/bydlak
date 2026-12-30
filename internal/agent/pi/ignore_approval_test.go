package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/agent"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/ports"
	"github.com/bydlak-ai/bydlak/internal/tool"
	"github.com/bydlak-ai/bydlak/internal/tool/coding"
)

// step is one scripted tool call; it sees the previous tool result so a step
// can lift the undo apply token out of a preview.
type step func(last string) (name string, args any)

// stepProvider issues one scripted tool call per model request until the
// script runs out, then answers "done".
type stepProvider struct{ steps []step }

func (stepProvider) Name() string                     { return "steps" }
func (stepProvider) Capabilities() ports.Capabilities { return ports.Capabilities{Tools: true} }

func (p stepProvider) Stream(_ context.Context, req core.LLMRequest) (<-chan core.LLMChunk, error) {
	out := make(chan core.LLMChunk, 2)
	defer close(out)
	n, last := 0, ""
	for _, m := range req.Messages {
		if m.Role == core.RoleTool {
			n++
			last = m.Content
		}
	}
	if n < len(p.steps) {
		name, args := p.steps[n](last)
		raw, _ := json.Marshal(args)
		out <- core.LLMChunk{ToolCalls: []core.ToolCall{{ID: fmt.Sprintf("c%d", n), Name: name, Args: raw}}}
	} else {
		out <- core.LLMChunk{ContentDelta: "done"}
	}
	out <- core.LLMChunk{Done: true, Usage: &core.Usage{TotalTokens: 1}}
	return out, nil
}

func call(name string, args any) step {
	return func(string) (string, any) { return name, args }
}

var applyToken = regexp.MustCompile(`Apply token: (\S+)`)

// applyUndo applies the token the previous undo preview returned.
func applyUndo(last string) (string, any) {
	m := applyToken.FindStringSubmatch(last)
	if m == nil {
		return "undo", map[string]string{"apply": "missing-token"}
	}
	return "undo", map[string]string{"apply": m[1]}
}

// gitRoot is a fresh git repository, so undo has a checkpoint to work with.
func gitRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, b, err)
		}
	}
	return root
}

func codingTools(t *testing.T, root string) *tool.Registry {
	t.Helper()
	reg, err := coding.NewRuntime(root)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// gateEngine is a coding engine with the approval wiring engineOptions uses:
// the always-on ignore-file gate, composed with the -approve policy when set.
func gateEngine(t *testing.T, root string, approve bool, steps ...step) *engine.Engine {
	t.Helper()
	reg := codingTools(t, root)
	var coding ports.ApprovalPolicy
	if approve {
		coding = CodingApprovalPolicy{}
	}
	return engine.New(stepProvider{steps: steps}, reg, fake.NewStore(), fake.NewClock(),
		engine.Config{Model: "steps", MaxIterations: 20},
		engine.WithApproval(composeApproval(coding, IgnoreFileApprovalPolicy{Tools: reg})))
}

// turnLog is what one turn showed its doors.
type turnLog struct {
	approvals []core.ApprovalRequest
	results   []string
	final     string
}

// runTurn sends a prompt and drives the turn to completion, answering each
// ApprovalRequest with answer. It fails if the turn never completes.
func runTurn(t *testing.T, conv *engine.Conversation, answer bool) turnLog {
	t.Helper()
	var log turnLog
	conv.Send(core.PromptIntent{Text: "go"})
	timeout := time.After(10 * time.Second)
	for {
		select {
		case env := <-conv.Events():
			if env.Depth > 0 {
				continue
			}
			switch e := env.Event.(type) {
			case core.ApprovalRequest:
				log.approvals = append(log.approvals, e)
				conv.Send(core.ApprovalResponseIntent{RequestID: e.RequestID, Approved: answer})
			case core.ToolFinished:
				log.results = append(log.results, e.Result.Content)
			case core.TurnComplete:
				log.final = e.FinalResponse
				return log
			case core.Interrupted, core.ErrorEvent:
				t.Fatalf("turn ended abnormally: %T %+v", e, e)
			}
		case <-timeout:
			t.Fatalf("turn never completed; so far %+v", log)
		}
	}
}

func startSession(t *testing.T, eng *engine.Engine, interactive bool) *engine.Conversation {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conv, err := eng.StartSession(ctx, core.SessionID("s-"+t.Name()))
	if err != nil {
		t.Fatal(err)
	}
	if interactive {
		conv.DeclareHumanApprover()
	}
	return conv
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const askedDeveloper = "A developer must approve this change"

// Covers AE5: in an interactive session, edit .bydlakignore waits for
// approval and applies only once approved; a denial leaves it unchanged.
func TestIgnoreGateInteractiveEditAsks(t *testing.T) {
	for _, approve := range []bool{true, false} {
		t.Run(fmt.Sprintf("approved=%v", approve), func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, ".bydlakignore")
			if err := os.WriteFile(path, []byte("secrets/\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			eng := gateEngine(t, root, false, call("edit", map[string]any{
				"path": ".bydlakignore", "edits": []map[string]string{{"oldText": "secrets/", "newText": "nothing/"}},
			}))
			log := runTurn(t, startSession(t, eng, true), approve)
			if len(log.approvals) != 1 || !strings.Contains(log.approvals[0].Reason, ".bydlakignore") {
				t.Fatalf("want one approval request naming the file, got %+v", log.approvals)
			}
			want := "secrets/\n"
			if approve {
				want = "nothing/\n"
			}
			if got := readFile(t, path); got != want {
				t.Fatalf(".bydlakignore = %q, want %q (results %v)", got, want, log.results)
			}
			if log.final != "done" {
				t.Fatalf("turn should complete: %+v", log)
			}
		})
	}
}

// Writing a new nested agent-ignore file asks too, at any depth.
func TestIgnoreGateNestedWriteAsks(t *testing.T) {
	root := t.TempDir()
	eng := gateEngine(t, root, false, call("write", map[string]string{"path": "sub/dir/.agentignore", "content": "*\n"}))
	log := runTurn(t, startSession(t, eng, true), false)
	if len(log.approvals) != 1 {
		t.Fatalf("want one approval request, got %+v", log.approvals)
	}
	if _, err := os.Stat(filepath.Join(root, "sub", "dir", ".agentignore")); !os.IsNotExist(err) {
		t.Fatalf("denied write must not create the file: %v", err)
	}
}

// An undo whose apply token would restore .cursorignore asks; an undo of
// ordinary files does not.
func TestIgnoreGateUndo(t *testing.T) {
	t.Run("ignore file", func(t *testing.T) {
		root := gitRoot(t)
		eng := gateEngine(t, root, false,
			call("write", map[string]string{"path": ".cursorignore", "content": "x\n"}),
			call("undo", map[string]string{}),
			applyUndo,
		)
		log := runTurn(t, startSession(t, eng, true), true)
		if len(log.approvals) != 2 || log.approvals[1].Call.Name != "undo" || !strings.Contains(log.approvals[1].Reason, ".cursorignore") {
			t.Fatalf("want the write and the undo apply asked, got %+v (results %v)", log.approvals, log.results)
		}
		if _, err := os.Stat(filepath.Join(root, ".cursorignore")); !os.IsNotExist(err) {
			t.Fatalf("approved undo should remove the created file: %v; results %v", err, log.results)
		}
	})
	t.Run("ordinary file", func(t *testing.T) {
		root := gitRoot(t)
		eng := gateEngine(t, root, false,
			call("write", map[string]string{"path": "README.md", "content": "x\n"}),
			call("undo", map[string]string{}),
			applyUndo,
		)
		log := runTurn(t, startSession(t, eng, true), true)
		if len(log.approvals) != 0 {
			t.Fatalf("undo of an ordinary file needs no approval: %+v", log.approvals)
		}
		if !strings.HasPrefix(log.results[2], "Applied undo") {
			t.Fatalf("undo should apply: %v", log.results)
		}
	})
}

// The undo lookup itself: the token's plan names the files it restores, and
// a stale or unknown token names none.
func TestIgnoreGateUndoPolicyLookup(t *testing.T) {
	root := gitRoot(t)
	reg := codingTools(t, root)
	ctx := context.Background()
	dispatch := func(name string, args any) string {
		raw, _ := json.Marshal(args)
		res := reg.Dispatch(ctx, core.ToolCall{ID: name, Name: name, Args: raw})
		if res.IsError {
			t.Fatalf("%s: %s", name, res.Content)
		}
		return res.Content
	}
	dispatch("write", map[string]string{"path": "a/.cursorignore", "content": "x\n"})
	token := applyToken.FindStringSubmatch(dispatch("undo", map[string]string{}))[1]
	policy := IgnoreFileApprovalPolicy{Tools: reg}
	undo := func(tok string) core.ToolCall {
		raw, _ := json.Marshal(map[string]string{"apply": tok})
		return core.ToolCall{ID: "u", Name: "undo", Args: raw}
	}
	human := ports.WithHumanApprover(ctx, true)
	if v := policy.Decide(human, undo(token)); v.Decision != ports.ApprovalAsk {
		t.Fatalf("undo restoring .cursorignore should ask: %+v", v)
	}
	if v := policy.Decide(ctx, undo(token)); v.Decision != ports.ApprovalDeny {
		t.Fatalf("unattended undo restoring .cursorignore should be denied: %+v", v)
	}
	for _, tok := range []string{"", "stale"} {
		if v := policy.Decide(human, undo(tok)); v.Decision != ports.ApprovalAllow {
			t.Fatalf("undo %q names no plan: %+v", tok, v)
		}
	}
}

// Covers AE9: an unattended session (a scheduler wake declares no human) is
// denied at once with the ask-the-developer message, never asks, keeps the
// existing file byte-identical, and the turn continues.
func TestIgnoreGateUnattendedDenies(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%v", existing), func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "sub", ".agentignore")
			before := "keep/\n"
			if existing {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			eng := gateEngine(t, root, false,
				call("write", map[string]string{"path": "sub/.agentignore", "content": "*\n"}),
				call("write", map[string]string{"path": "notes.txt", "content": "after\n"}),
			)
			log := runTurn(t, startSession(t, eng, false), true)
			if len(log.approvals) != 0 {
				t.Fatalf("unattended session must not ask: %+v", log.approvals)
			}
			if len(log.results) != 2 || !strings.Contains(log.results[0], askedDeveloper) {
				t.Fatalf("want the deny message then the next call: %v", log.results)
			}
			if log.final != "done" || readFile(t, filepath.Join(root, "notes.txt")) != "after\n" {
				t.Fatalf("turn should continue past the deny: %+v", log)
			}
			if existing {
				if got := readFile(t, path); got != before {
					t.Fatalf("ignore file changed: %q", got)
				}
			} else if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("ignore file must stay absent: %v", err)
			}
		})
	}
}

// A delegated child of an interactive session is denied, while its parent
// session still asks for the same change.
func TestIgnoreGateDelegatedChildDenied(t *testing.T) {
	root := t.TempDir()
	write := call("write", map[string]string{"path": ".agentignore", "content": "*\n"})
	child := agent.NewBydlakAgent(func(agent.Grant) (*engine.Engine, error) {
		return gateEngine(t, root, false, write), nil
	}, func() core.SessionID { return "child" })

	// The child runs inside the parent's tool call, whose context declares
	// the parent's human; the child must not inherit it.
	parentCtx, cancel := context.WithTimeout(ports.WithHumanApprover(context.Background(), true), 10*time.Second)
	defer cancel()
	var childApprovals atomic.Int32
	res, err := child.Run(parentCtx, agent.Task{Instruction: "go", SpawnedBy: "delegate"}, func(env core.Envelope) {
		if _, ok := env.Event.(core.ApprovalRequest); ok {
			childApprovals.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if childApprovals.Load() != 0 || res.Text != "done" {
		t.Fatalf("child should be denied without asking: approvals=%d res=%+v", childApprovals.Load(), res)
	}
	if _, err := os.Stat(filepath.Join(root, ".agentignore")); !os.IsNotExist(err) {
		t.Fatalf("child must not create the file: %v", err)
	}

	log := runTurn(t, startSession(t, gateEngine(t, root, false, write), true), false)
	if len(log.approvals) != 1 {
		t.Fatalf("interactive parent should still ask: %+v", log.approvals)
	}
}

// Without -approve, an ordinary write needs no approval.
func TestIgnoreGateOrdinaryWriteUnattended(t *testing.T) {
	for _, interactive := range []bool{true, false} {
		root := t.TempDir()
		eng := gateEngine(t, root, false, call("write", map[string]string{"path": "README.md", "content": "hi\n"}))
		log := runTurn(t, startSession(t, eng, interactive), false)
		if len(log.approvals) != 0 || readFile(t, filepath.Join(root, "README.md")) != "hi\n" {
			t.Fatalf("interactive=%v: README.md write should run unasked: %+v", interactive, log)
		}
	}
}

// With -approve on, both policies apply and each call is asked about once.
func TestIgnoreGateComposesWithApprove(t *testing.T) {
	root := t.TempDir()
	eng := gateEngine(t, root, true,
		call("write", map[string]string{"path": "README.md", "content": "hi\n"}),
		call("write", map[string]string{"path": ".geminiignore", "content": "*\n"}),
	)
	log := runTurn(t, startSession(t, eng, true), true)
	if len(log.approvals) != 2 {
		t.Fatalf("want exactly one approval per call, got %+v", log.approvals)
	}
	if !strings.Contains(log.approvals[1].Reason, "mutates the workspace") || !strings.Contains(log.approvals[1].Reason, ".geminiignore") {
		t.Fatalf("the ignore-file ask should carry both reasons: %q", log.approvals[1].Reason)
	}

	// Unattended, the ignore-file deny wins over -approve's ask; README.md
	// still asks under -approve (unchanged behavior).
	v := composeApproval(CodingApprovalPolicy{}, IgnoreFileApprovalPolicy{}).(ports.ContextApprovalPolicy)
	raw, _ := json.Marshal(map[string]string{"path": ".geminiignore"})
	if got := v.Decide(context.Background(), core.ToolCall{Name: "write", Args: raw}); got.Decision != ports.ApprovalDeny || !strings.Contains(got.Reason, askedDeveloper) {
		t.Fatalf("deny must win over ask: %+v", got)
	}
}

// A context that declares nothing cannot answer: fail closed.
func TestIgnoreGateUndeclaredFailsClosed(t *testing.T) {
	p := IgnoreFileApprovalPolicy{}
	for _, path := range []string{".agentignore", "a/b/.gitignore", "x/.BydlakIndexIgnore", ".cursorindexingignore", ".sembleignore"} {
		raw, _ := json.Marshal(map[string]string{"path": path})
		c := core.ToolCall{Name: "edit", Args: raw}
		if v := p.Decide(context.Background(), c); v.Decision != ports.ApprovalDeny {
			t.Errorf("%s undeclared: %+v", path, v)
		}
		if v := p.Decide(ports.WithHumanApprover(context.Background(), false), c); v.Decision != ports.ApprovalDeny {
			t.Errorf("%s declared absent: %+v", path, v)
		}
	}
	raw, _ := json.Marshal(map[string]string{"path": ".agentignore"})
	if v := p.Decide(context.Background(), core.ToolCall{Name: "read", Args: raw}); v.Decision != ports.ApprovalAllow {
		t.Errorf("reading an ignore file is not gated: %+v", v)
	}
	raw, _ = json.Marshal(map[string]string{"path": "agentignore.md"})
	if v := p.Decide(context.Background(), core.ToolCall{Name: "write", Args: raw}); v.Decision != ports.ApprovalAllow {
		t.Errorf("a non-ignore name is not gated: %+v", v)
	}
}
