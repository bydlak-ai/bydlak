package codeintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/bydlak-ai/bydlak/internal/mcp"
	"github.com/bydlak-ai/bydlak/internal/settings"
)

// ProtocolVersion is the bydlak/hello protocol this Bydlak speaks. An engine
// reporting another version is refused (KTD7).
const ProtocolVersion = 1

// ReasonProtocolMismatch prefixes the failed-state reason for a refused engine.
const ReasonProtocolMismatch = "engine protocol mismatch"

// Defaults for Options' timing knobs (KTD5).
const (
	defaultBackoffMin   = time.Second
	defaultBackoffMax   = 30 * time.Second
	defaultCrashWindow  = 5 * time.Minute
	defaultMaxCrashes   = 5
	defaultStatusEvery  = time.Second
	defaultCallTimeout  = 30 * time.Second
	defaultHandshake    = 15 * time.Second
	defaultStopGrace    = 2 * time.Second
	defaultCloseTimeout = 10 * time.Second
	stderrTail          = 64 << 10
	maxStatusFailures   = 3
)

// Options configure a Supervisor. Only Root is required.
type Options struct {
	// Root is the directory the engine indexes (see IndexRoot).
	Root string
	// CacheDir is the engine's index cache; empty means CacheDir(Root).
	CacheDir string
	// Logger receives engine exits and their stderr tail; nil discards.
	Logger *slog.Logger

	// Test seams. Zero values take the defaults above.
	enginePath  func(context.Context) (string, error)
	env         []string
	backoffMin  time.Duration
	backoffMax  time.Duration
	crashWindow time.Duration
	maxCrashes  int
	statusEvery time.Duration
	callTimeout time.Duration
	handshake   time.Duration
	stopGrace   time.Duration
}

func (o *Options) defaults() {
	if o.enginePath == nil {
		o.enginePath = Extract
	}
	setDur := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	setDur(&o.backoffMin, defaultBackoffMin)
	setDur(&o.backoffMax, defaultBackoffMax)
	setDur(&o.crashWindow, defaultCrashWindow)
	setDur(&o.statusEvery, defaultStatusEvery)
	setDur(&o.callTimeout, defaultCallTimeout)
	setDur(&o.handshake, defaultHandshake)
	setDur(&o.stopGrace, defaultStopGrace)
	if o.maxCrashes <= 0 {
		o.maxCrashes = defaultMaxCrashes
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
}

// Supervisor owns one workspace's engine process: it starts it, restarts it
// after a crash with backoff, gives up after repeated crashes, and stops it
// with Bydlak (KTD5). All methods are safe for concurrent use; Call and
// Changed never wait for the engine to come up.
type Supervisor struct {
	opts Options
	log  *slog.Logger
	off  bool // never runs an engine: indexing is off for this workspace

	ctx    context.Context // cancelled by Close
	cancel context.CancelFunc
	wake   chan struct{} // Restart and Close nudge the loop
	done   chan struct{} // closed when the loop returns

	mu         sync.Mutex
	state      State
	proc       *proc
	crashes    []time.Time
	started    bool
	closed     bool
	restartReq bool
	// lastStderr is the output of the engine that exited last, for the
	// failure report.
	lastStderr string
	spawns     int

	sharedKey string // set for Shared supervisors; guarded by sharedMu
	refs      int    // guarded by sharedMu
}

// New returns a stopped supervisor for opts.Root; Start runs it.
func New(opts Options) *Supervisor {
	opts.defaults()
	ctx, cancel := context.WithCancel(context.Background())
	return &Supervisor{
		opts:   opts,
		log:    opts.Logger.With("component", "codeintel", "root", opts.Root),
		ctx:    ctx,
		cancel: cancel,
		wake:   make(chan struct{}, 1),
		done:   make(chan struct{}),
		state:  State{Phase: PhaseStarting, Root: opts.Root, Since: time.Now()},
	}
}

// Off returns a supervisor that never starts an engine and reports the off
// state with reason, so callers always have a State to show.
func Off(root, reason string) *Supervisor {
	s := New(Options{Root: root})
	s.off = true
	s.state = State{Phase: PhaseOff, Reason: reason, Root: root, Since: time.Now()}
	close(s.done)
	return s
}

var (
	sharedMu sync.Mutex
	shared   = map[string]*Supervisor{}
)

// Shared returns the process-wide supervisor for opts.Root, creating it on
// first use, so every session, delegated child and scheduler wake in this
// process uses one engine per workspace (the browser.Shared pattern). Each
// Shared call must be paired with a Close; the engine stops on the last one.
func Shared(opts Options) *Supervisor {
	key := filepath.Clean(opts.Root)
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if s, ok := shared[key]; ok {
		s.refs++
		return s
	}
	s := New(opts)
	s.sharedKey = key
	s.refs = 1
	shared[key] = s
	return s
}

// ForWorkspace applies the index root rules (IndexRoot) to the workspace
// opened at dir and returns its started, shared supervisor, or an off one.
// It never blocks on the engine: extraction and start run in the background.
func ForWorkspace(dir string, cfg settings.CodeIntel, logger *slog.Logger) *Supervisor {
	return forWorkspace(dir, cfg, Options{Logger: logger})
}

func forWorkspace(dir string, cfg settings.CodeIntel, opts Options) *Supervisor {
	root, reason, err := IndexRoot(dir, cfg)
	if err != nil {
		return Off("", err.Error())
	}
	if root == "" {
		return Off("", reason)
	}
	if opts.enginePath == nil {
		if ok, why := Available(); !ok {
			return Off(root, why)
		}
	}
	opts.Root = root
	s := Shared(opts)
	s.Start()
	return s
}

// Start launches the supervision loop in the background. It is idempotent
// and a no-op on an off or closed supervisor.
func (s *Supervisor) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.off || s.started || s.closed {
		return
	}
	s.started = true
	go s.loop()
}

// State returns a snapshot of the engine's state; off for a nil Supervisor.
func (s *Supervisor) State() State {
	if s == nil {
		return State{Phase: PhaseOff, Since: time.Now()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Restart clears the crash history and starts a fresh engine: the way out of
// the failed state short of restarting Bydlak. A running engine is stopped
// first. No-op on an off or closed supervisor.
func (s *Supervisor) Restart() {
	s.mu.Lock()
	if s.off || s.closed {
		s.mu.Unlock()
		return
	}
	s.restartReq = true
	s.crashes = nil
	s.state.Crashes = 0
	started := s.started
	s.mu.Unlock()
	if !started {
		s.Start()
		return
	}
	s.nudge()
}

// Close stops the engine: a bydlak/shutdown request, stdin closed, a short
// wait, then SIGKILL to its process group. For a Shared supervisor only the
// last Close stops it. Close waits for the engine to be gone, bounded.
func (s *Supervisor) Close() {
	if s.sharedKey != "" {
		sharedMu.Lock()
		s.refs--
		last := s.refs <= 0
		if last && shared[s.sharedKey] == s {
			delete(shared, s.sharedKey)
		}
		sharedMu.Unlock()
		if !last {
			return
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	started := s.started
	s.mu.Unlock()
	s.cancel()
	s.nudge()
	if started {
		select {
		case <-s.done:
		case <-time.After(defaultCloseTimeout):
			s.log.Warn("code intelligence engine did not stop in time")
		}
	}
	s.mu.Lock()
	if !s.off {
		s.state = State{Phase: PhaseOff, Reason: "stopped", Root: s.opts.Root, Since: time.Now()}
	}
	s.mu.Unlock()
}

// Call runs one engine tool (search_code, outline, find_symbol) and returns
// its text and error flag. It fails fast with an UnavailableError when the
// engine is not up, and with one wrapping the cause when the engine goes away
// mid-call; it never waits longer than the per-call timeout.
func (s *Supervisor) Call(ctx context.Context, tool string, args any) (string, bool, error) {
	res, err := s.CallResult(ctx, tool, args)
	return res.Text, res.IsError, err
}

// CallResult is one engine tool result. Meta is the MCP result's _meta
// object (search_code's per-hit "why this hit" breakdown under
// "bydlak/search"): data for the UI that the model never sees (KTD13).
type CallResult struct {
	Text    string
	IsError bool
	Meta    json.RawMessage
}

// CallResult is Call keeping the result's _meta. It fails the same way.
func (s *Supervisor) CallResult(ctx context.Context, tool string, args any) (CallResult, error) {
	p, st := s.current()
	if p == nil {
		return CallResult{}, &UnavailableError{State: st}
	}
	raw, err := toRaw(args)
	if err != nil {
		return CallResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, s.opts.callTimeout)
	defer cancel()
	res, err := p.client.CallToolResult(cctx, tool, raw)
	if err != nil {
		return CallResult{}, s.callErr(ctx, err)
	}
	return CallResult{Text: res.Text, IsError: res.IsError, Meta: res.Meta}, nil
}

// Changed tells the engine that paths changed, or with rescan that it should
// walk the workspace again. A nil Supervisor reports ErrEngineUnavailable.
func (s *Supervisor) Changed(ctx context.Context, paths []string, rescan bool) error {
	if s == nil {
		return ErrEngineUnavailable
	}
	p, st := s.current()
	if p == nil {
		return &UnavailableError{State: st}
	}
	params := map[string]any{}
	if len(paths) > 0 {
		params["paths"] = paths
	}
	if rescan {
		params["rescan"] = true
	}
	cctx, cancel := context.WithTimeout(ctx, s.opts.callTimeout)
	defer cancel()
	if _, err := p.client.Request(cctx, "bydlak/changed", params); err != nil {
		return s.callErr(ctx, err)
	}
	return nil
}

// current returns the running engine when it can take calls.
func (s *Supervisor) current() (*proc, State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc == nil || !s.state.Usable() {
		return nil, s.state
	}
	return s.proc, s.state
}

// callErr keeps an engine's own refusal and the caller's cancellation as they
// are and reports every transport failure as the engine being unavailable.
func (s *Supervisor) callErr(ctx context.Context, err error) error {
	var rpcErr *mcp.RPCError
	if errors.As(err, &rpcErr) || ctx.Err() != nil {
		return err
	}
	return &UnavailableError{State: s.State(), Cause: err}
}

func toRaw(args any) (json.RawMessage, error) {
	switch a := args.(type) {
	case nil:
		return json.RawMessage(`{}`), nil
	case json.RawMessage:
		return a, nil
	default:
		b, err := json.Marshal(a)
		if err != nil {
			return nil, fmt.Errorf("code intelligence call arguments: %w", err)
		}
		return b, nil
	}
}

func (s *Supervisor) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Supervisor) setPhase(p Phase, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Phase != p || s.state.Reason != reason {
		s.state.Since = time.Now()
	}
	s.state.Phase = p
	s.state.Reason = reason
	s.state.Report = ""
}

// setFailed moves to the failed phase with a bug report for the user.
func (s *Supervisor) setFailed(reason, report string) {
	s.setPhase(PhaseFailed, reason)
	s.mu.Lock()
	s.state.Report = report
	s.mu.Unlock()
}

// outcome is how one engine run ended.
type outcome int

const (
	outCrash   outcome = iota // exited or failed to start; restart with backoff
	outRefused                // protocol mismatch; failed until Restart
	outRestart                // Restart was requested
	outClosed                 // Close was called
)

// loop runs engines until Close: start, watch, and on a crash either back off
// and start again or, after maxCrashes within crashWindow, fail.
func (s *Supervisor) loop() {
	defer close(s.done)
	backoff := s.opts.backoffMin
	for {
		if s.signal() == outClosed {
			return
		}
		s.setPhase(PhaseStarting, "")
		began := time.Now()
		out, err := s.runOnce()
		switch out {
		case outClosed:
			return
		case outRestart:
			backoff = s.opts.backoffMin
			continue
		case outRefused:
			s.setPhase(PhaseFailed, err.Error())
			if !s.waitRestart() {
				return
			}
			backoff = s.opts.backoffMin
			continue
		default: // outCrash: count it below
		}
		if time.Since(began) >= s.opts.backoffMax {
			backoff = s.opts.backoffMin // it ran healthily for a while
		}
		if n := s.recordCrash(); n >= s.opts.maxCrashes {
			reason := fmt.Sprintf("engine crashed %d times in %s; last: %v", n, s.opts.crashWindow, err)
			s.mu.Lock()
			version, output := s.state.EngineVersion, s.lastStderr
			s.mu.Unlock()
			s.setFailed(reason, failureReport(s.opts.Root, version, reason,
				"Engine output (last lines):\n"+lastLines(output, reportLines)))
			if !s.waitRestart() {
				return
			}
			backoff = s.opts.backoffMin
			continue
		}
		s.setPhase(PhaseDegraded, fmt.Sprintf("engine crashed, restarting: %v", err))
		switch s.sleep(backoff) {
		case outClosed:
			return
		case outRestart:
			backoff = s.opts.backoffMin
			continue
		default: // the backoff elapsed: start again
		}
		backoff = min(backoff*2, s.opts.backoffMax)
	}
}

// signal consumes a pending Restart or Close request: outClosed, outRestart,
// or outCrash for none.
func (s *Supervisor) signal() outcome {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return outClosed
	}
	if s.restartReq {
		s.restartReq = false
		return outRestart
	}
	return outCrash
}

// waitRestart blocks in the failed state until Restart (true) or Close (false).
func (s *Supervisor) waitRestart() bool {
	for {
		switch s.signal() {
		case outClosed:
			return false
		case outRestart:
			return true
		default: // nothing pending: wait for the next request
		}
		<-s.wake
	}
}

// sleep waits d unless Restart or Close comes first.
func (s *Supervisor) sleep(d time.Duration) outcome {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		if o := s.signal(); o != outCrash {
			return o
		}
		select {
		case <-t.C:
			return outCrash
		case <-s.wake:
		}
	}
}

func (s *Supervisor) recordCrash() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	kept := s.crashes[:0]
	for _, t := range s.crashes {
		if now.Sub(t) < s.opts.crashWindow {
			kept = append(kept, t)
		}
	}
	s.crashes = append(kept, now)
	s.state.Crashes = len(s.crashes)
	return len(s.crashes)
}

// proc is one running engine process.
type proc struct {
	cmd    *exec.Cmd
	pid    int
	client *mcp.Client
	stdin  *os.File // our write end of the engine's stdin
	stdout *os.File // our read end of the engine's stdout
	stderr *ringBuffer
	exited chan struct{}
	err    error // cmd.Wait's result, set before exited closes
}

// runOnce starts one engine, handshakes and watches it until it exits or the
// supervisor asks it to stop.
func (s *Supervisor) runOnce() (outcome, error) {
	path, err := s.opts.enginePath(s.ctx)
	if err != nil {
		if s.ctx.Err() != nil {
			return outClosed, nil
		}
		return outCrash, fmt.Errorf("extract engine: %w", err)
	}
	p, err := s.spawn(path)
	if err != nil {
		return outCrash, err
	}
	s.mu.Lock()
	s.proc = p
	s.spawns++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.proc = nil
		s.mu.Unlock()
	}()

	if out, err := s.handshake(p); out != outCrash || err != nil {
		if out == outClosed || out == outRestart {
			s.stop(p)
			return out, nil
		}
		s.stop(p)
		s.logExit(p, err)
		return out, err
	}
	s.pollStatus(p)

	tick := time.NewTicker(s.opts.statusEvery)
	defer tick.Stop()
	failures := 0
	for {
		select {
		case <-p.exited:
			err := exitErr(p)
			s.logExit(p, err)
			killGroup(p.pid)
			return outCrash, err
		case <-tick.C:
			if s.pollStatus(p) {
				failures = 0
				continue
			}
			if failures++; failures >= maxStatusFailures {
				s.stop(p)
				err := errors.New("engine stopped answering status requests")
				s.logExit(p, err)
				return outCrash, err
			}
		case <-s.wake:
			if o := s.signal(); o != outCrash {
				s.stop(p)
				return o, nil
			}
		}
	}
}

// handshake runs initialize and bydlak/hello. outCrash with a nil error means
// success.
func (s *Supervisor) handshake(p *proc) (outcome, error) {
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.handshake)
	defer cancel()
	fail := func(step string, err error) (outcome, error) {
		if s.ctx.Err() != nil {
			return outClosed, nil
		}
		select {
		case <-p.exited:
			return outCrash, fmt.Errorf("engine exited during %s: %w", step, exitErr(p))
		default:
		}
		var rpcErr *mcp.RPCError
		if step == "bydlak/hello" && errors.As(err, &rpcErr) {
			return outRefused, fmt.Errorf("%s: %v", ReasonProtocolMismatch, err)
		}
		return outCrash, fmt.Errorf("engine %s: %w", step, err)
	}
	if err := p.client.Initialize(ctx); err != nil {
		return fail("initialize", err)
	}
	raw, err := p.client.Request(ctx, "bydlak/hello", nil)
	if err != nil {
		return fail("bydlak/hello", err)
	}
	var hello struct {
		Protocol      int    `json:"protocol"`
		EngineVersion string `json:"engine_version"`
	}
	if err := json.Unmarshal(raw, &hello); err != nil {
		return outRefused, fmt.Errorf("%s: unreadable hello %s", ReasonProtocolMismatch, raw)
	}
	if hello.Protocol != ProtocolVersion {
		return outRefused, fmt.Errorf("%s: engine speaks protocol %d, Bydlak speaks %d", ReasonProtocolMismatch, hello.Protocol, ProtocolVersion)
	}
	s.mu.Lock()
	s.state.EngineVersion = hello.EngineVersion
	s.mu.Unlock()
	return outCrash, nil
}

// pollStatus asks bydlak/status and moves the state between indexing and
// ready. It reports whether the engine answered.
func (s *Supervisor) pollStatus(p *proc) bool {
	ctx, cancel := context.WithTimeout(s.ctx, s.opts.callTimeout)
	defer cancel()
	raw, err := p.client.Request(ctx, "bydlak/status", nil)
	if err != nil {
		return false
	}
	var st struct {
		State   Phase `json:"state"`
		Files   int   `json:"files"`
		Chunks  int   `json:"chunks"`
		Failure *struct {
			Message  string `json:"message"`
			Location string `json:"location"`
			Attempts int    `json:"attempts"`
		} `json:"failure"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return false
	}
	phase, reason, report := PhaseIndexing, "", ""
	switch {
	case st.State == PhaseReady:
		phase = PhaseReady
	case st.State == PhaseFailed && st.Failure != nil:
		// The engine retried its initial index and gave up; it stays up
		// but serves nothing until Restart.
		phase = PhaseFailed
		reason = fmt.Sprintf("indexing failed %d times", st.Failure.Attempts)
		s.mu.Lock()
		version := s.state.EngineVersion
		s.mu.Unlock()
		report = failureReport(s.opts.Root, version, reason,
			"Panic: "+st.Failure.Message, "At: "+st.Failure.Location)
	}
	s.mu.Lock()
	if s.proc == p {
		if s.state.Phase != phase {
			s.state.Since = time.Now()
		}
		s.state.Phase = phase
		s.state.Reason = reason
		s.state.Report = report
		s.state.Progress = Progress{Files: st.Files, Chunks: st.Chunks}
	}
	s.mu.Unlock()
	return true
}

// spawn starts the engine in its own process group with our own pipes, so
// Wait never closes a pipe the client is still reading. The pipe ends we keep
// are close-on-exec: an exec-in-place restart drops them and the engine sees
// stdin EOF and exits (R4).
func (s *Supervisor) spawn(path string) (*proc, error) {
	cache := s.opts.CacheDir
	if cache == "" {
		dir, err := CacheDir(s.opts.Root)
		if err != nil {
			return nil, err
		}
		cache = dir
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		s.log.Warn("index cache directory unavailable", "dir", cache, "err", err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = inR.Close()
		_ = inW.Close()
		return nil, err
	}
	ring := &ringBuffer{max: stderrTail}
	cmd := exec.Command(path, "--root", s.opts.Root, "--cache", cache)
	cmd.Dir = s.opts.Root
	cmd.Env = append(os.Environ(), s.opts.env...)
	cmd.Stdin = inR
	cmd.Stdout = outW
	cmd.Stderr = ring
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	err = cmd.Start()
	// The child holds its own copies of these ends now.
	_ = inR.Close()
	_ = outW.Close()
	if err != nil {
		_ = inW.Close()
		_ = outR.Close()
		return nil, fmt.Errorf("start engine %s: %w", path, err)
	}
	p := &proc{
		cmd:    cmd,
		pid:    cmd.Process.Pid,
		client: mcp.NewClient(outR, inW),
		stdin:  inW,
		stdout: outR,
		stderr: ring,
		exited: make(chan struct{}),
	}
	go func() {
		p.err = cmd.Wait()
		// Wake the client's reader even if a stray descendant holds stdout.
		_ = outR.Close()
		_ = inW.Close()
		close(p.exited)
	}()
	return p, nil
}

// stop asks the engine to shut down, closes its stdin, waits briefly and
// then kills its whole process group.
func (s *Supervisor) stop(p *proc) {
	select {
	case <-p.exited:
	default:
		ctx, cancel := context.WithTimeout(context.Background(), s.opts.stopGrace/2)
		_, _ = p.client.Request(ctx, "bydlak/shutdown", nil)
		cancel()
		_ = p.stdin.Close()
		select {
		case <-p.exited:
		case <-time.After(s.opts.stopGrace):
		}
	}
	killGroup(p.pid)
	<-p.exited
}

// killGroup SIGKILLs the engine's process group, catching any descendant the
// engine left behind. The group id is the engine's pid (Setpgid).
func killGroup(pgid int) {
	if pgid > 0 {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

func exitErr(p *proc) error {
	if p.err != nil {
		return p.err
	}
	return errors.New("engine exited")
}

func (s *Supervisor) logExit(p *proc, err error) {
	out := p.stderr.String()
	s.log.Warn("code intelligence engine exited", "pid", p.pid, "err", err, "stderr", out)
	s.mu.Lock()
	s.lastStderr = out
	s.mu.Unlock()
}

// ringBuffer keeps the last max bytes written to it.
type ringBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

var _ io.Writer = (*ringBuffer)(nil)

func (r *ringBuffer) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(b)
	if n >= r.max {
		r.buf = append(r.buf[:0], b[n-r.max:]...)
		return n, nil
	}
	if over := len(r.buf) + n - r.max; over > 0 {
		r.buf = append(r.buf[:0], r.buf[over:]...)
	}
	r.buf = append(r.buf, b...)
	return n, nil
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.buf)
}
