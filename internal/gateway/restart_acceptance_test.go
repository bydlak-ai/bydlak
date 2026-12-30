package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
)

const restartFixtureSession core.SessionID = "r2-restart"

type restartFixtureTool struct {
	fake.Tools
	path    string
	calls   atomic.Int32
	exit    bool
	started chan struct{}
}

func (r *restartFixtureTool) Dispatch(ctx context.Context, call core.ToolCall) core.ToolResult {
	r.calls.Add(1)
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	if _, err := f.WriteString("effect\n"); err != nil {
		panic(err)
	}
	if err := f.Close(); err != nil {
		panic(err)
	}
	if r.exit {
		os.Exit(73)
	}
	close(r.started)
	<-ctx.Done()
	return core.ToolResult{CallID: call.ID, Content: "cancelled after writing", IsError: true}
}

func TestRestartFixtureChild(t *testing.T) {
	dir := os.Getenv("BYDLAK_R2_FIXTURE")
	if dir == "" {
		t.Skip("subprocess fixture")
	}
	runRestartFixture(t, dir, "crash")
	t.Fatal("expected abrupt process exit inside dispatch")
}

func runRestartFixture(t *testing.T, dir, mode string) {
	t.Helper()
	st, err := sqlite.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tool := &restartFixtureTool{path: filepath.Join(dir, "effects"), exit: mode == "crash", started: make(chan struct{})}
	e := engine.New(fake.Provider{}, tool, st, fake.NewClock(), engine.Config{Model: "fake"})
	c, err := e.StartSession(ctx, restartFixtureSession)
	if err != nil {
		t.Fatal(err)
	}
	c.Send(core.PromptIntent{Text: "run the tool"})
	select {
	case <-tool.started:
	case <-ctx.Done():
		t.Fatal("fixture tool did not start")
	}
	if mode == "stop" {
		c.Send(core.InterruptIntent{})
		for env := range c.Events() {
			if _, ok := env.Event.(core.Interrupted); ok {
				break
			}
			switch env.Event.(type) {
			case core.TurnComplete, core.ErrorEvent:
				t.Fatalf("unexpected terminal event: %+v", env.Event)
			}
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
	}
	cancel()
	<-c.Done()
}

func TestRestartDoesNotReplayUncertainEffectsOrExplicitStop(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		state  core.TurnState
		reason string
	}{
		{"crash", core.TurnCrash, "running"},
		{"shutdown", core.TurnInterrupted, "shutdown"},
		{"stop", core.TurnStopped, "user interrupt"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if tc.mode == "crash" {
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRestartFixtureChild$")
				cmd.Env = append(os.Environ(), "BYDLAK_R2_FIXTURE="+dir)
				out, err := cmd.CombinedOutput()
				if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 73 {
					t.Fatalf("fixture exit: %v\n%s", err, out)
				}
			} else {
				runRestartFixture(t, dir, tc.mode)
			}
			st, err := sqlite.Open(filepath.Join(dir, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			tool := &restartFixtureTool{path: filepath.Join(dir, "effects"), started: make(chan struct{})}
			e := engine.New(fake.Provider{}, tool, st, fake.NewClock(), engine.Config{Model: "fake"})
			c, err := e.StartSession(ctx, restartFixtureSession)
			if err != nil {
				t.Fatal(err)
			}
			s := Server{Engine: e, Store: st}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/sessions/r2-restart/events", nil).WithContext(ctx))
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"`+string(tc.state)+`"`) || !strings.Contains(w.Body.String(), `"reason":"`+tc.reason+`"`) {
				t.Fatalf("restart replay: %d %s", w.Code, w.Body.String())
			}
			if tc.mode == "crash" && strings.Contains(w.Body.String(), `"type":"tool_result"`) {
				t.Fatal("replay invented a tool result")
			}
			cancel()
			<-c.Done()
			data, err := os.ReadFile(tool.path)
			if err != nil || string(data) != "effect\n" || tool.calls.Load() != 0 {
				t.Fatalf("effects=%q restarted dispatches=%d err=%v", data, tool.calls.Load(), err)
			}
		})
	}
}
