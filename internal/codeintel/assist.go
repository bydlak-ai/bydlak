package codeintel

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/obs"
	"github.com/bydlak-ai/bydlak/internal/ports"
)

// Automatic help limits (KTD14).
const (
	// AssistTimeout bounds the engine query: an exploratory grep or find is
	// never delayed by more than this.
	AssistTimeout = 1500 * time.Millisecond
	// AssistMaxHits and AssistBudget cap one attachment: at most three hits
	// and about 600 tokens, header and fence included.
	AssistMaxHits = 3
	AssistBudget  = 600
	// AssistDetailsKey names the marker in a tool result's Details that
	// records an attachment, so transcripts and exported trajectories can
	// count it.
	AssistDetailsKey = "codeintel_assist"
	// assistTurns is how many turns back a search_code query counts as the
	// agent having searched for an intent: the current turn and the two
	// before it.
	assistTurns = 3
)

// AssistMarker is the Details marker of one attachment.
type AssistMarker struct {
	Tool   string   `json:"tool"`
	Query  string   `json:"query"`
	Hits   []string `json:"hits"`
	Tokens int      `json:"tokens"`
}

// AssistOptions bind automatic help to one toolset.
type AssistOptions struct {
	// Root and Check are the toolset's working directory and agent-ignore
	// guard, as for ToolOptions: hits are re-filtered through Check and shown
	// relative to Root.
	Root  string
	Check PathCheck
	// Enabled is read on every grep and find, so turning the setting off
	// takes effect on the next call. Nil means on.
	Enabled func() bool
	// Timeout overrides AssistTimeout (tests).
	Timeout time.Duration
}

// AssistSessions is automatic help's memory, kept per session because each
// session — a delegated child included — has its own context: the hits
// already shown to it and its recent search_code queries. One value serves
// every toolset of an assembly; sessions are told apart by the session ID the
// engine puts in the dispatch context.
type AssistSessions struct {
	mu sync.Mutex
	s  map[core.SessionID]*assistSession
}

type assistSession struct {
	shown   map[string]bool // hit keys ("path:start-end") in the context
	queries []recentQuery
}

type recentQuery struct {
	turn  int64
	words map[string]bool
}

// NewAssistSessions returns empty automatic-help memory.
func NewAssistSessions() *AssistSessions {
	return &AssistSessions{s: map[core.SessionID]*assistSession{}}
}

func (a *AssistSessions) session(id core.SessionID) *assistSession {
	s := a.s[id]
	if s == nil {
		s = &assistSession{shown: map[string]bool{}}
		a.s[id] = s
	}
	return s
}

// Compressed forgets the hits shown to a session: its compression event
// replaced the turns that held them with a summary, so they may be attached
// again.
func (a *AssistSessions) Compressed(id core.SessionID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.s[id]; s != nil {
		s.shown = map[string]bool{}
	}
}

// WatchStore returns store with every append observed: when a session's
// compression event (core.EventCompressed) is recorded, that session's shown
// set is cleared. Everything else passes through.
func (a *AssistSessions) WatchStore(store ports.SessionStore) ports.SessionStore {
	if store == nil {
		return nil
	}
	return compressionWatch{SessionStore: store, a: a}
}

type compressionWatch struct {
	ports.SessionStore
	a *AssistSessions
}

func (w compressionWatch) AppendEvent(ctx context.Context, e *core.Event) error {
	if err := w.SessionStore.AppendEvent(ctx, e); err != nil {
		return err
	}
	if e != nil && e.Payload != nil && e.Payload.Kind() == core.EventCompressed {
		w.a.Compressed(e.SessionID)
	}
	return nil
}

// noteQuery records a search_code query the session made in turn.
func (a *AssistSessions) noteQuery(id core.SessionID, turn int64, query string) {
	words := queryWords(query)
	if len(words) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.session(id)
	s.queries = append(prune(s.queries, turn), recentQuery{turn: turn, words: words})
}

// searched reports whether a search_code query in the session's last three
// turns shares a word with words.
func (a *AssistSessions) searched(id core.SessionID, turn int64, words map[string]bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.session(id)
	s.queries = prune(s.queries, turn)
	for _, q := range s.queries {
		for w := range words {
			if q.words[w] {
				return true
			}
		}
	}
	return false
}

// prune keeps the queries of the last three turns. Turn IDs count up within
// a session actor's life; a recorded turn above the current one means the
// actor restarted and the numbering began again, so nothing is known to be
// recent. Turn 0 (no turn in the context) keeps only other turn-0 queries.
func prune(qs []recentQuery, turn int64) []recentQuery {
	out := qs[:0]
	for _, q := range qs {
		if q.turn > turn {
			return nil
		}
		if q.turn > turn-assistTurns {
			out = append(out, q)
		}
	}
	return out
}

// markShown records hit keys as in the session's context.
func (a *AssistSessions) markShown(id core.SessionID, keys []string) {
	if len(keys) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.session(id)
	for _, k := range keys {
		s.shown[k] = true
	}
}

// pick chooses up to max hits not yet shown to the session and marks them
// shown, under one lock so parallel calls never attach the same hit twice.
func (a *AssistSessions) pick(id core.SessionID, hits []assistHit, max int) []assistHit {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.session(id)
	var out []assistHit
	for _, h := range hits {
		if len(out) == max {
			break
		}
		if s.shown[h.key] {
			continue
		}
		out = append(out, h)
		s.shown[h.key] = true
	}
	return out
}

// unmark returns picked hits that ended up not attached.
func (a *AssistSessions) unmark(id core.SessionID, hits []assistHit) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.session(id)
	for _, h := range hits {
		delete(s.shown, h.key)
	}
}

// Assist wraps a toolset so exploratory grep and find calls get the top
// search hits attached (KTD14). A call is exploratory when its result is
// empty or truncated and no search_code query in the session's last three
// turns shares a word with the pattern. The inner call runs first and is
// returned unchanged whenever help is off, not needed, or the engine is not
// ready or slower than the timeout. search_code calls through the wrapper
// are remembered: their queries suppress help for that intent, and their
// hits count as shown.
func Assist(inner ports.ToolRuntime, b Backend, sessions *AssistSessions, opts AssistOptions) ports.ToolRuntime {
	if sessions == nil {
		sessions = NewAssistSessions()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = AssistTimeout
	}
	return &assist{
		impact:   impactEvidence(b, sessions, opts),
		inner:    inner,
		b:        b,
		sessions: sessions,
		t:        newTools(b, ToolOptions{Root: opts.Root, Check: opts.Check}),
		enabled:  opts.Enabled,
		timeout:  timeout,
	}
}

type assist struct {
	impact   func(context.Context, core.SessionID, string, string) string
	inner    ports.ToolRuntime
	b        Backend
	sessions *AssistSessions
	t        *tools
	enabled  func() bool
	timeout  time.Duration
}

var _ ports.ConflictAnalyzer = (*assist)(nil)

func (a *assist) Schemas() []core.ToolSchema { return a.inner.Schemas() }

// Access forwards the inner footprint, so parallel greps still schedule in
// parallel and a grep stays ordered against a write beneath its path.
func (a *assist) Access(call core.ToolCall) core.AccessSet {
	return ports.AccessOf(a.inner, call)
}

func (a *assist) Dispatch(ctx context.Context, call core.ToolCall) core.ToolResult {
	res := a.inner.Dispatch(ctx, call)
	switch call.Name {
	case "search_code":
		a.noteSearch(ctx, call, res)
		return res
	case "edit", "write":
		var details struct{ ImpactSymbol string }
		var args struct{ Path string }
		sid, _ := sessionTurn(ctx)
		if !res.IsError && sid != "" && json.Unmarshal(res.Details, &details) == nil && details.ImpactSymbol != "" && json.Unmarshal(call.Args, &args) == nil {
			if block := a.impact(ctx, sid, args.Path, details.ImpactSymbol); block != "" {
				res.Content += "\n\n" + block
			}
		}
		return res
	case "grep", "find":
		return a.help(ctx, call, res)
	}
	return res
}

func sessionTurn(ctx context.Context) (core.SessionID, int64) {
	c, _ := obs.From(ctx)
	return core.SessionID(c.SessionID), c.TurnID
}

func (a *assist) noteSearch(ctx context.Context, call core.ToolCall, res core.ToolResult) {
	var args SearchArgs
	if json.Unmarshal(call.Args, &args) != nil {
		return
	}
	sid, turn := sessionTurn(ctx)
	a.sessions.noteQuery(sid, turn, args.Query)
	if res.IsError {
		return
	}
	_, hits := parseHits(res.Content)
	keys := make([]string, len(hits))
	for i, h := range hits {
		keys[i] = h.key
	}
	a.sessions.markShown(sid, keys)
}

// patternArgs are the fields grep and find share.
type patternArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func (a *assist) help(ctx context.Context, call core.ToolCall, res core.ToolResult) core.ToolResult {
	if a.enabled != nil && !a.enabled() {
		return res
	}
	if res.IsError || !exploratory(call.Name, res.Content) {
		return res
	}
	var args patternArgs
	if json.Unmarshal(call.Args, &args) != nil {
		return res
	}
	query := PatternQuery(call.Name, args.Pattern)
	words := queryWords(query)
	if len(words) == 0 {
		return res
	}
	sid, turn := sessionTurn(ctx)
	if a.sessions.searched(sid, turn, words) {
		return res
	}
	st := a.b.State()
	if !st.Usable() {
		return res
	}
	engineArgs := map[string]any{"query": query, "budget": AssistBudget}
	if args.Path != "" {
		p, err := a.t.scope(args.Path, st)
		if err != nil {
			return res
		}
		engineArgs["path"] = p
	}
	out, ok := a.query(ctx, engineArgs)
	if !ok {
		return res
	}
	text, _ := filterSearch(out.Text, out.Meta, a.t.hitFilter(st.Root))
	fence, hits := parseHits(text)
	if fence == "" || len(hits) == 0 {
		return res
	}
	picked := a.sessions.pick(sid, hits, AssistMaxHits)
	block, attached := renderAssist(call.Name, query, fence, picked)
	if len(attached) < len(picked) {
		a.sessions.unmark(sid, picked[len(attached):])
	}
	if len(attached) == 0 {
		return res
	}
	keys := make([]string, len(attached))
	for i, h := range attached {
		keys[i] = h.key
	}
	res.Content += "\n\n" + block
	res.Details = withMarker(res.Details, AssistMarker{Tool: call.Name, Query: query, Hits: keys, Tokens: estimateTokens(block)})
	return res
}

// query runs search_code on the engine within the timeout. A backend that
// ignores its context still cannot hold the call: the result is abandoned
// when the timer fires.
func (a *assist) query(ctx context.Context, args map[string]any) (CallResult, bool) {
	qctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	type reply struct {
		res CallResult
		err error
	}
	done := make(chan reply, 1)
	go func() {
		r, err := a.b.CallResult(qctx, "search_code", args)
		done <- reply{r, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.res.IsError {
			return CallResult{}, false
		}
		return r.res, true
	case <-qctx.Done():
		return CallResult{}, false
	}
}

// Empty and truncated grep/find results, in codingspec's words.
const (
	grepEmpty = "No matches found"
	findEmpty = "No files found matching pattern"
)

// exploratory reports whether a grep or find result is empty or truncated:
// the trailing notice line names a match, result or byte limit.
func exploratory(name, content string) bool {
	c := strings.TrimSpace(content)
	if (name == "grep" && c == grepEmpty) || (name == "find" && c == findEmpty) {
		return true
	}
	last := c
	if i := strings.LastIndexByte(c, '\n'); i >= 0 {
		last = c[i+1:]
	}
	return strings.HasPrefix(last, "[") && strings.HasSuffix(last, "]") && strings.Contains(last, "limit reached")
}

var (
	regexEscape = regexp.MustCompile(`\\[a-zA-Z]|\\.`)
	nonWord     = regexp.MustCompile(`[^\p{L}\p{N}_]+`)
)

// PatternQuery turns a grep regex or find glob into a search query: regex
// and glob syntax stripped, the identifiers and words kept in order. For
// find, the file extension of the last path segment is dropped ("*.go" says
// nothing about intent).
func PatternQuery(tool, pattern string) string {
	p := pattern
	if tool == "find" {
		seg := p
		if i := strings.LastIndexByte(seg, '/'); i >= 0 {
			seg = seg[i+1:]
		}
		if j := strings.LastIndexByte(seg, '.'); j >= 0 {
			p = p[:len(p)-len(seg)] + seg[:j]
		}
	}
	p = regexEscape.ReplaceAllString(p, " ")
	p = nonWord.ReplaceAllString(p, " ")
	seen := map[string]bool{}
	var out []string
	for _, f := range strings.Fields(p) {
		f = strings.Trim(f, "_")
		if len([]rune(f)) < 2 || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return strings.Join(out, " ")
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true, "that": true,
	"this": true, "where": true, "what": true, "how": true, "are": true, "not": true,
}

// queryWords are the words two queries are compared on: each identifier,
// lowercased, and its camelCase and snake_case parts, three letters or more.
func queryWords(q string) map[string]bool {
	words := map[string]bool{}
	add := func(w string) {
		w = strings.ToLower(w)
		if len([]rune(w)) >= 3 && !stopWords[w] {
			words[w] = true
		}
	}
	for _, f := range strings.Fields(nonWord.ReplaceAllString(q, " ")) {
		add(f)
		for _, part := range strings.Split(f, "_") {
			add(part)
			for _, sub := range splitCamel(part) {
				add(sub)
			}
		}
	}
	return words
}

// splitCamel splits "parseConfigURL" into parse, Config, URL.
func splitCamel(s string) []string {
	rs := []rune(s)
	var out []string
	start := 0
	for i := 1; i < len(rs); i++ {
		lowerToUpper := unicode.IsLower(rs[i-1]) && unicode.IsUpper(rs[i])
		acronymEnd := i+1 < len(rs) && unicode.IsUpper(rs[i-1]) && unicode.IsUpper(rs[i]) && unicode.IsLower(rs[i+1])
		letterDigit := unicode.IsLetter(rs[i-1]) != unicode.IsLetter(rs[i])
		if lowerToUpper || acronymEnd || letterDigit {
			out = append(out, string(rs[start:i]))
			start = i
		}
	}
	return append(out, string(rs[start:]))
}

// assistHit is one search_code hit: its title ("N. path:start-end (reason)
// label") split into the numbered prefix and the rest, its snippet lines,
// and its key "path:start-end".
type assistHit struct {
	key  string
	rest string // title after the "N. " prefix
	body []string
}

var hitRange = regexp.MustCompile(`^:(\d+-\d+) `)

// parseHits splits a search_code result into its fence opening line and its
// hits. It returns "" and no hits for a result without a fence (abstained,
// or every hit excluded).
func parseHits(text string) (string, []assistHit) {
	lines := strings.Split(text, "\n")
	open, closing, ok := fenceBounds(lines)
	if !ok {
		return "", nil
	}
	var hits []assistHit
	for i := open + 1; i < closing; i++ {
		l := lines[i]
		if m := searchTitle.FindStringSubmatch(l); m != nil && m[1] == fmt.Sprint(len(hits)+1) && (i == open+1 || lines[i-1] == "") {
			r := hitRange.FindStringSubmatch(m[3])
			if r == nil {
				continue
			}
			hits = append(hits, assistHit{key: m[2] + ":" + r[1], rest: m[2] + m[3]})
			continue
		}
		if len(hits) > 0 {
			h := &hits[len(hits)-1]
			h.body = append(h.body, l)
		}
	}
	for i := range hits {
		hits[i].body = trimTrailingBlank(hits[i].body)
	}
	return lines[open], hits
}

// AssistHeader is the visible line that opens an attachment.
func AssistHeader(tool, query string) string {
	return fmt.Sprintf("[automatic help: search_code results for %q — not part of the %s output]", query, tool)
}

// renderAssist builds the attachment for hits within AssistBudget tokens:
// trailing hits are dropped, then the last hit's snippet trimmed, until it
// fits. It returns the block and the hits it holds.
func renderAssist(tool, query, fence string, hits []assistHit) (string, []assistHit) {
	max := AssistBudget * 4
	hits = append([]assistHit(nil), hits...)
	for len(hits) > 0 {
		block := assistBlock(tool, query, fence, hits)
		if len(block) <= max {
			return block, hits
		}
		if len(hits) > 1 {
			hits = hits[:len(hits)-1]
			continue
		}
		body := hits[0].body
		if n := len(body); n > 0 && body[n-1] == "…" {
			body = body[:n-1]
		}
		if len(body) == 0 {
			return "", nil
		}
		hits[0].body = append(append([]string(nil), body[:len(body)-1]...), "…")
	}
	return "", nil
}

func assistBlock(tool, query, fence string, hits []assistHit) string {
	var b strings.Builder
	b.WriteString(escapeFence(AssistHeader(tool, query)))
	b.WriteString("\n")
	b.WriteString(fence)
	b.WriteString("\n")
	for i, h := range hits {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%d. %s\n", i+1, h.rest)
		for _, l := range h.body {
			b.WriteString(l)
			b.WriteString("\n")
		}
	}
	b.WriteString(fenceClose)
	return b.String()
}

// estimateTokens is the engine's budget rule: about four bytes a token.
func estimateTokens(s string) int { return (len(s) + 3) / 4 }

// withMarker adds the attachment marker to a result's Details, keeping any
// Details the tool set.
func withMarker(details json.RawMessage, m AssistMarker) json.RawMessage {
	var obj map[string]json.RawMessage
	if len(details) > 0 && json.Unmarshal(details, &obj) != nil {
		obj = map[string]json.RawMessage{"details": details}
	}
	if obj == nil {
		obj = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return details
	}
	obj[AssistDetailsKey] = raw
	out, err := json.Marshal(obj)
	if err != nil {
		return details
	}
	return out
}
