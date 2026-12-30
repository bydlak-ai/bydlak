package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/engine"
	"github.com/bydlak-ai/bydlak/internal/fake"
)

type reconnectTools struct {
	fake.Tools
	calls   atomic.Int32
	started chan struct{}
	resume  chan struct{}
}

func (r *reconnectTools) Dispatch(ctx context.Context, call core.ToolCall) core.ToolResult {
	if r.calls.Add(1) == 1 {
		close(r.started)
	}
	select {
	case <-ctx.Done():
		return core.ToolResult{CallID: call.ID, IsError: true, Content: ctx.Err().Error()}
	case <-r.resume:
		return r.Tools.Dispatch(ctx, call)
	}
}

func TestBrowserReconnectContinuesCommandWithoutReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tools := &reconnectTools{started: make(chan struct{}), resume: make(chan struct{})}
	resume := sync.OnceFunc(func() { close(tools.resume) })
	defer resume()
	store := fake.NewStore()
	eng := engine.New(fake.Provider{}, tools, store, fake.NewClock(), engine.Config{Model: "fake", MaxIterations: 5})
	handler := (&Server{Engine: eng, Drain: time.Millisecond}).Handler()
	detached := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r); detached <- struct{}{} }))
	defer server.Close()
	session := "reconnect-" + rand.Text()
	open := func() *websocket.Conn {
		t.Helper()
		c, _, err := websocket.Dial(ctx, server.URL+"/api/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.CloseNow() })
		if err := wsjson.Write(ctx, c, map[string]string{"type": "open", "session_id": session}); err != nil {
			t.Fatal(err)
		}
		var opened boundFrame
		if err := wsjson.Read(ctx, c, &opened); err != nil {
			t.Fatal(err)
		}
		if opened.Type != "opened" || opened.SessionID != session {
			t.Fatalf("unexpected open response: %+v", opened)
		}
		return c
	}
	first := open()
	intent, err := core.EncodeIntent(core.PromptIntent{Text: "run the tool"})
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, first, map[string]any{"type": "intent", "intent": json.RawMessage(intent)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tools.started:
	case <-ctx.Done():
		t.Fatal("command did not start")
	}
	if err := first.CloseNow(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-detached:
	case <-ctx.Done():
		t.Fatal("first websocket handler did not detach")
	}
	second := open()
	resume()
	finished := 0
	for {
		var frame struct {
			Type     string
			Envelope json.RawMessage
			Error    string
		}
		if err := wsjson.Read(ctx, second, &frame); err != nil {
			t.Fatal(err)
		}
		if frame.Type != "event" {
			t.Fatalf("unexpected %q frame: %s", frame.Type, frame.Error)
		}
		env, err := core.DecodeEnvelope(frame.Envelope)
		if err != nil {
			t.Fatal(err)
		}
		if string(env.SessionID) != session {
			t.Fatalf("event for wrong session: %s", env.SessionID)
		}
		switch e := env.Event.(type) {
		case core.ToolStarted:
			t.Fatal("reconnected browser received a second command start")
		case core.ToolFinished:
			if e.Result.IsError || e.Result.CallID != "call_1" {
				t.Fatalf("unexpected command result: %+v", e.Result)
			}
			finished++
		case core.Interrupted, core.ErrorEvent:
			t.Fatalf("command interrupted: %+v", e)
		case core.TurnComplete:
			if calls := tools.calls.Load(); calls != 1 || finished != 1 || e.StopReason != core.StopAnswered {
				t.Fatalf("dispatches=%d results=%d stop=%q; want one successful execution", calls, finished, e.StopReason)
			}
			return
		}
	}
}
