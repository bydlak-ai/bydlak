package codeintel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/settings"
)

// The test binary doubles as a fake engine: with fakeModeEnv set it reads its
// mode from that file at start and serves MCP on stdio instead of running
// tests. Modes:
//
//	ok         answer everything; status is ready
//	indexing   status is indexing for the first two polls, then ready
//	crash      exit 3 at once
//	mismatch   hello reports protocol 2
//	grandchild start `sleep 60` in its process group, then behave like ok
//	hang       answer the handshake, then ignore shutdown and stdin EOF
//	slowcall   like ok, but tools/call takes 30s
const (
	fakeModeEnv = "BYDLAK_FAKE_ENGINE_MODE_FILE"
	fakeLogEnv  = "BYDLAK_FAKE_ENGINE_LOG"
)

func TestMain(m *testing.M) {
	if f := os.Getenv(fakeModeEnv); f != "" {
		serveFakeEngine(f)
		return
	}
	os.Exit(m.Run())
}

func serveFakeEngine(modeFile string) {
	b, _ := os.ReadFile(modeFile)
	mode := strings.TrimSpace(string(b))
	if log := os.Getenv(fakeLogEnv); log != "" {
		if f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = fmt.Fprintf(f, "%d %s\n", os.Getpid(), strings.Join(os.Args[1:], " "))
			_ = f.Close()
		}
	}
	switch mode {
	case "crash":
		home, _ := os.UserHomeDir()
		fmt.Fprintf(os.Stderr, "fake engine: boom reading %s\n", filepath.Join(home, "private", "notes.txt"))
		os.Exit(3)
	case "grandchild":
		c := exec.Command("sleep", "60")
		if err := c.Start(); err != nil {
			os.Exit(4)
		}
		fmt.Fprintf(os.Stderr, "grandchild %d\n", c.Process.Pid)
	}
	out := json.NewEncoder(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	polls := 0
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		switch req.Method {
		case "initialize":
			reply(req.ID, map[string]any{"protocolVersion": "2024-11-05", "serverInfo": map[string]any{"name": "fake", "version": "0"}})
		case "bydlak/hello":
			proto := 1
			if mode == "mismatch" {
				proto = 2
			}
			reply(req.ID, map[string]any{"protocol": proto, "engine_version": "fake-1", "capabilities": []string{}})
		case "bydlak/status":
			polls++
			state := "ready"
			if mode == "indexing" && polls <= 2 {
				state = "indexing"
			}
			if mode == "indexfail" {
				home, _ := os.UserHomeDir()
				reply(req.ID, map[string]any{"state": "failed", "files": 1, "chunks": 2, "failure": map[string]any{
					"message":  "chunker broke on " + filepath.Join(home, "work", "secret.py"),
					"location": "crates/engine/src/chunk/code.rs:10:5",
					"attempts": 3,
				}})
				continue
			}
			reply(req.ID, map[string]any{"state": state, "files": polls, "chunks": 2 * polls})
		case "bydlak/changed":
			reply(req.ID, map[string]any{})
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if mode == "slowcall" {
				time.Sleep(30 * time.Second)
			}
			reply(req.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": "echo " + p.Name + " " + string(p.Arguments)}}, "_meta": map[string]any{"bydlak/search": map[string]any{"tool": p.Name}}})
		case "bydlak/shutdown":
			if mode == "hang" {
				continue
			}
			reply(req.ID, map[string]any{})
			os.Exit(0)
		default:
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
		}
	}
	if mode == "hang" {
		select {}
	}
	os.Exit(0)
}

// fake describes one fake engine setup: its mode file, spawn log and options.
type fake struct {
	modeFile, logFile string
	opts              Options
}

func newFake(t *testing.T, mode string) *fake {
	t.Helper()
	dir := t.TempDir()
	f := &fake{modeFile: filepath.Join(dir, "mode"), logFile: filepath.Join(dir, "spawns")}
	f.setMode(t, mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f.opts = Options{
		CacheDir:    filepath.Join(dir, "cache"),
		enginePath:  func(context.Context) (string, error) { return exe, nil },
		env:         []string{fakeModeEnv + "=" + f.modeFile, fakeLogEnv + "=" + f.logFile},
		backoffMin:  20 * time.Millisecond,
		backoffMax:  80 * time.Millisecond,
		statusEvery: 20 * time.Millisecond,
		callTimeout: 2 * time.Second,
		handshake:   5 * time.Second,
		stopGrace:   300 * time.Millisecond,
	}
	return f
}

func (f *fake) setMode(t *testing.T, mode string) {
	t.Helper()
	if err := os.WriteFile(f.modeFile, []byte(mode), 0o644); err != nil {
		t.Fatal(err)
	}
}

// start runs a supervisor on root (a fresh git fixture when empty).
func (f *fake) start(t *testing.T, root string) *Supervisor {
	t.Helper()
	if root == "" {
		root, _ = gitRepo(t, "repo")
	}
	o := f.opts
	o.Root = root
	s := New(o)
	s.Start()
	t.Cleanup(s.Close)
	return s
}

// spawnLines returns the fake's spawn log: "<pid> <args>" per start.
func (f *fake) spawnLines(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(f.logFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func waitPhase(t *testing.T, s *Supervisor, want Phase, within time.Duration) State {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		st := s.State()
		if st.Phase == want {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("state %s (%s); want %s within %s", st.Phase, st.Reason, want, within)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *Supervisor) testPID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc == nil {
		return 0
	}
	return s.proc.pid
}

func (s *Supervisor) testSpawns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spawns
}

// gone reports whether pid (or process group -pid) no longer exists.
func gone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func waitGone(t *testing.T, pid int, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !gone(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s %d still exists", what, pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSupervisorReachesReadyAndCalls(t *testing.T) {
	f := newFake(t, "indexing")
	root, _ := gitRepo(t, "repo")
	s := f.start(t, root)
	waitPhase(t, s, PhaseIndexing, 5*time.Second)
	st := waitPhase(t, s, PhaseReady, 5*time.Second)
	if st.EngineVersion != "fake-1" || st.Root != root || st.Progress.Files < 3 {
		t.Fatalf("ready state %+v", st)
	}

	text, isErr, err := s.Call(context.Background(), "search_code", map[string]string{"query": "x"})
	if err != nil || isErr || text != `echo search_code {"query":"x"}` {
		t.Fatalf("Call = %q, %v, %v", text, isErr, err)
	}
	res, err := s.CallResult(context.Background(), "outline", map[string]string{"path": "a.go"})
	if err != nil || res.IsError || res.Text != `echo outline {"path":"a.go"}` || string(res.Meta) != `{"bydlak/search":{"tool":"outline"}}` {
		t.Fatalf("CallResult = %+v, %v", res, err)
	}
	if err := s.Changed(context.Background(), []string{"a.go"}, false); err != nil {
		t.Fatalf("Changed: %v", err)
	}
	if err := s.Changed(context.Background(), nil, true); err != nil {
		t.Fatalf("Changed rescan: %v", err)
	}

	lines := f.spawnLines(t)
	want := fmt.Sprintf("--root %s --cache %s", root, f.opts.CacheDir)
	if len(lines) != 1 || !strings.HasSuffix(lines[0], want) {
		t.Fatalf("spawn log %q; want one start ending %q", lines, want)
	}
}

func TestSupervisorCallBeforeReadyIsUnavailable(t *testing.T) {
	f := newFake(t, "ok")
	o := f.opts
	o.Root, _ = gitRepo(t, "repo")
	s := New(o) // not started
	defer s.Close()
	start := time.Now()
	_, _, err := s.Call(context.Background(), "search_code", nil)
	var ue *UnavailableError
	if !errors.Is(err, ErrEngineUnavailable) || !errors.As(err, &ue) || ue.State.Phase != PhaseStarting {
		t.Fatalf("Call before start = %v", err)
	}
	if err := s.Changed(context.Background(), nil, true); !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("Changed before start = %v", err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("unavailable calls must not wait")
	}
}

// Covers AE6: a SIGKILLed engine degrades, calls fail fast meanwhile, and the
// engine comes back.
func TestSupervisorRestartsAfterKill(t *testing.T) {
	f := newFake(t, "ok")
	f.opts.backoffMin = 400 * time.Millisecond // long enough to observe the outage
	f.opts.backoffMax = 800 * time.Millisecond
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	pid := s.testPID()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}

	st := waitPhase(t, s, PhaseDegraded, 2*time.Second)
	if st.Crashes != 1 || !strings.Contains(st.Reason, "crashed") {
		t.Fatalf("degraded state %+v", st)
	}
	began := time.Now()
	_, _, err := s.Call(context.Background(), "search_code", map[string]string{"query": "x"})
	if !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("Call while down = %v", err)
	}
	if d := time.Since(began); d > 200*time.Millisecond {
		t.Fatalf("Call while down took %s", d)
	}

	waitPhase(t, s, PhaseReady, 5*time.Second)
	if np := s.testPID(); np == pid || np == 0 {
		t.Fatalf("pid after restart %d (was %d)", np, pid)
	}
	waitGone(t, pid, "killed engine")
	if _, _, err := s.Call(context.Background(), "outline", map[string]string{"path": "."}); err != nil {
		t.Fatalf("Call after restart: %v", err)
	}
}

// A call already in flight when the engine dies returns unavailable at once,
// not after the per-call timeout.
func TestSupervisorCallDuringCrashDoesNotHang(t *testing.T) {
	f := newFake(t, "slowcall")
	f.opts.callTimeout = 10 * time.Second
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	pid := s.testPID()
	time.AfterFunc(100*time.Millisecond, func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	began := time.Now()
	_, _, err := s.Call(context.Background(), "search_code", map[string]string{"query": "x"})
	if !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("Call during crash = %v; want ErrEngineUnavailable", err)
	}
	if d := time.Since(began); d > 2*time.Second {
		t.Fatalf("Call during crash took %s", d)
	}
}

// A slow engine cannot hold a call past the per-call timeout.
func TestSupervisorCallTimeout(t *testing.T) {
	f := newFake(t, "slowcall")
	f.opts.callTimeout = 200 * time.Millisecond
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	began := time.Now()
	_, _, err := s.Call(context.Background(), "search_code", map[string]string{"query": "x"})
	if !errors.Is(err, ErrEngineUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow Call = %v", err)
	}
	if d := time.Since(began); d > 2*time.Second {
		t.Fatalf("slow Call took %s", d)
	}
}

func TestSupervisorFailsAfterCrashLoop(t *testing.T) {
	f := newFake(t, "crash")
	s := f.start(t, "")
	st := waitPhase(t, s, PhaseFailed, 10*time.Second)
	if st.Crashes != 5 || !strings.Contains(st.Reason, "crashed 5 times") {
		t.Fatalf("failed state %+v", st)
	}
	home, _ := os.UserHomeDir()
	if !strings.Contains(st.Report, "fake engine: boom reading <path>.txt") || !strings.Contains(st.Report, "Engine: unknown (") ||
		strings.Contains(st.Report, home) {
		t.Fatalf("report:\n%s", st.Report)
	}
	time.Sleep(300 * time.Millisecond) // several backoff periods
	if n := s.testSpawns(); n != 5 {
		t.Fatalf("%d starts; want exactly 5, no restarts after failing", n)
	}
	if s.State().Phase != PhaseFailed {
		t.Fatal("failed must stick until Restart")
	}

	f.setMode(t, "ok")
	s.Restart()
	st = waitPhase(t, s, PhaseReady, 5*time.Second)
	if st.Crashes != 0 || s.testSpawns() != 6 || st.Report != "" {
		t.Fatalf("after Restart: %+v, %d starts", st, s.testSpawns())
	}
}

func TestSupervisorReportsEngineIndexFailure(t *testing.T) {
	f := newFake(t, "indexfail")
	s := f.start(t, "")
	st := waitPhase(t, s, PhaseFailed, 5*time.Second)
	home, _ := os.UserHomeDir()
	if st.Reason != "indexing failed 3 times" ||
		!strings.Contains(st.Report, "Panic: chunker broke on <path>.py") ||
		!strings.Contains(st.Report, "At: crates/engine/src/chunk/code.rs:10:5") ||
		strings.Contains(st.Report, home) {
		t.Fatalf("failed state %+v\nreport:\n%s", st, st.Report)
	}
	if _, _, err := s.Call(context.Background(), "search_code", map[string]any{"query": "x"}); !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("call on a failed index: %v", err)
	}
	f.setMode(t, "ok")
	s.Restart()
	if st := waitPhase(t, s, PhaseReady, 5*time.Second); st.Report != "" {
		t.Fatalf("report kept after Restart: %+v", st)
	}
}

func TestSupervisorCrashWindowForgetsOldCrashes(t *testing.T) {
	f := newFake(t, "crash")
	f.opts.crashWindow = 30 * time.Millisecond // shorter than the backoff
	f.opts.backoffMin = 50 * time.Millisecond
	f.opts.backoffMax = 50 * time.Millisecond
	s := f.start(t, "")
	time.Sleep(600 * time.Millisecond)
	if st := s.State(); st.Phase == PhaseFailed || s.testSpawns() <= 5 {
		t.Fatalf("crashes outside the window must not fail the engine: %+v after %d starts", st, s.testSpawns())
	}
}

func TestSupervisorProtocolMismatchFails(t *testing.T) {
	f := newFake(t, "mismatch")
	s := f.start(t, "")
	st := waitPhase(t, s, PhaseFailed, 5*time.Second)
	if !strings.HasPrefix(st.Reason, ReasonProtocolMismatch) || !strings.Contains(st.Reason, "protocol 2") {
		t.Fatalf("reason %q", st.Reason)
	}
	time.Sleep(200 * time.Millisecond)
	if n := s.testSpawns(); n != 1 {
		t.Fatalf("%d starts; a refused engine must not be restarted", n)
	}
	if _, _, err := s.Call(context.Background(), "search_code", nil); !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("Call on failed = %v", err)
	}
}

// Closing our end of the engine's stdin, as an exec-in-place restart does,
// makes the engine exit; the supervisor sees a crash and starts a new one.
func TestSupervisorStdinEOFStopsEngine(t *testing.T) {
	f := newFake(t, "ok")
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	s.mu.Lock()
	p := s.proc
	s.mu.Unlock()
	_ = p.stdin.Close()
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not exit on stdin EOF")
	}
	waitGone(t, p.pid, "engine")
}

func TestSupervisorCloseStopsProcessGroup(t *testing.T) {
	f := newFake(t, "grandchild")
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	pid := s.testPID()
	if gone(-pid) {
		t.Fatal("process group missing while running")
	}
	s.Close()
	if st := s.State(); st.Phase != PhaseOff {
		t.Fatalf("state after Close %+v", st)
	}
	waitGone(t, pid, "engine")
	waitGone(t, -pid, "process group")
}

func TestSupervisorCloseKillsUnresponsiveEngine(t *testing.T) {
	f := newFake(t, "hang")
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	pid := s.testPID()
	began := time.Now()
	s.Close()
	if d := time.Since(began); d > 3*time.Second {
		t.Fatalf("Close took %s", d)
	}
	waitGone(t, pid, "engine")
	waitGone(t, -pid, "process group")
}

func TestSupervisorRestartWhileRunning(t *testing.T) {
	f := newFake(t, "ok")
	s := f.start(t, "")
	waitPhase(t, s, PhaseReady, 5*time.Second)
	pid := s.testPID()
	s.Restart()
	deadline := time.Now().Add(5 * time.Second)
	for s.testPID() == pid || s.State().Phase != PhaseReady {
		if time.Now().After(deadline) {
			t.Fatal("Restart did not replace the engine")
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitGone(t, pid, "old engine")
	if st := s.State(); st.Crashes != 0 {
		t.Fatalf("a requested restart is not a crash: %+v", st)
	}
}

func TestSharedPerRoot(t *testing.T) {
	f := newFake(t, "ok")
	root, _ := gitRepo(t, "repo")
	o := f.opts
	o.Root = root
	a := Shared(o)
	b := Shared(o)
	if a != b {
		t.Fatal("Shared must return one supervisor per root")
	}
	a.Start()
	waitPhase(t, a, PhaseReady, 5*time.Second)
	pid := a.testPID()
	a.Close()
	if b.State().Phase != PhaseReady || gone(pid) {
		t.Fatal("first Close must not stop a supervisor still shared")
	}
	b.Close()
	waitGone(t, pid, "engine")
	if c := Shared(o); c == a {
		t.Fatal("a closed supervisor must not be handed out again")
	} else {
		c.Close()
	}
}

func TestForWorkspace(t *testing.T) {
	f := newFake(t, "ok")
	top, sub := gitRepo(t, "repo")
	plain := realTemp(t)

	t.Run("global off", func(t *testing.T) {
		s := forWorkspace(top, settings.CodeIntel{Enabled: ptr(false)}, f.opts)
		defer s.Close()
		if st := s.State(); st.Phase != PhaseOff || st.Reason != ReasonDisabled {
			t.Fatalf("state %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
		if s.testSpawns() != 0 || len(f.spawnLines(t)) != 0 {
			t.Fatal("no engine may start with indexing off")
		}
		s.Restart() // no-op when off
		if s.State().Phase != PhaseOff {
			t.Fatal("Restart must not start an off supervisor")
		}
	})
	t.Run("non-git", func(t *testing.T) {
		s := forWorkspace(plain, settings.CodeIntel{}, f.opts)
		defer s.Close()
		if st := s.State(); st.Phase != PhaseOff || st.Reason != ReasonNotGit {
			t.Fatalf("state %+v", st)
		}
	})
	t.Run("non-git all folders", func(t *testing.T) {
		s := forWorkspace(plain, settings.CodeIntel{AllFolders: true}, f.opts)
		defer s.Close()
		if st := waitPhase(t, s, PhaseReady, 5*time.Second); st.Root != plain {
			t.Fatalf("root %q; want %q", st.Root, plain)
		}
	})
	t.Run("non-git folder switch", func(t *testing.T) {
		s := forWorkspace(plain, withFolder(settings.CodeIntel{}, plain, true), f.opts)
		defer s.Close()
		if st := waitPhase(t, s, PhaseReady, 5*time.Second); st.Root != plain {
			t.Fatalf("root %q; want %q", st.Root, plain)
		}
	})
	t.Run("git subdirectory", func(t *testing.T) {
		s := forWorkspace(sub, settings.CodeIntel{}, f.opts)
		defer s.Close()
		if st := waitPhase(t, s, PhaseReady, 5*time.Second); st.Root != top {
			t.Fatalf("root %q; want git toplevel %q", st.Root, top)
		}
		lines := f.spawnLines(t)
		if last := lines[len(lines)-1]; !strings.Contains(last, "--root "+top+" ") {
			t.Fatalf("engine args %q", last)
		}
	})
}

func TestForWorkspaceWithoutEngine(t *testing.T) {
	if ok, _ := Available(); ok {
		t.Skip("this build embeds an engine")
	}
	top, _ := gitRepo(t, "repo")
	s := ForWorkspace(top, settings.CodeIntel{}, nil)
	defer s.Close()
	if st := s.State(); st.Phase != PhaseOff || st.Reason != ReasonNoEngine || st.Root != top {
		t.Fatalf("state %+v", st)
	}
	if _, _, err := s.Call(context.Background(), "search_code", nil); !errors.Is(err, ErrEngineUnavailable) {
		t.Fatalf("Call = %v", err)
	}
}

func TestRingBufferKeepsTail(t *testing.T) {
	r := &ringBuffer{max: 8}
	for i := 0; i < 5; i++ {
		_, _ = r.Write([]byte(strconv.Itoa(i) + "ab"))
	}
	if got := r.String(); got != "ab3ab4ab" {
		t.Fatalf("tail %q", got)
	}
	_, _ = r.Write([]byte("0123456789"))
	if got := r.String(); got != "23456789" {
		t.Fatalf("oversized write tail %q", got)
	}
}
