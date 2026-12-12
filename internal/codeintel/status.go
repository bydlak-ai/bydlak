package codeintel

import (
	"context"
	"encoding/json"
	"fmt"
)

// EngineStatus is the engine's full bydlak/status answer: the fields the
// supervisor tracks (state, files, chunks) plus the detail the CLI and UI
// show.
type EngineStatus struct {
	// State is PhaseIndexing or PhaseReady.
	State    Phase `json:"state"`
	Files    int   `json:"files"`
	Chunks   int   `json:"chunks"`
	Progress struct {
		Done  int `json:"done"`
		Total int `json:"total"`
	} `json:"progress"`
	// Coverage is the indexed share of the workspace, in percent.
	Coverage       float64        `json:"coverage"`
	SkippedFiles   int            `json:"skipped_files"`
	SkippedSecrets int            `json:"skipped_secrets"`
	Languages      map[string]int `json:"languages"`
	// LastRefresh is the Unix time of the last completed walk; 0 for none.
	LastRefresh int64 `json:"last_refresh"`
	Stale       bool  `json:"stale"`
	// Cache is the disk cache mode.
	Cache   CacheMode `json:"cache"`
	Lexical string    `json:"lexical"`
	// Embedded counts the chunks with an embedding.
	Embedded int `json:"embedded"`
}

// CacheMode is the engine's disk cache mode, as bydlak/status reports it.
type CacheMode string

const (
	// CacheReadWrite: this engine holds the writer lock.
	CacheReadWrite CacheMode = "read_write"
	// CacheReadOnly: another process holds the writer lock.
	CacheReadOnly CacheMode = "read_only"
	// CacheOff: the engine runs without a disk cache.
	CacheOff CacheMode = "off"
)

// Status asks the running engine for its full status. It fails like
// CallResult when the engine is not up.
func (s *Supervisor) Status(ctx context.Context) (EngineStatus, error) {
	p, st := s.current()
	if p == nil {
		return EngineStatus{}, &UnavailableError{State: st}
	}
	cctx, cancel := context.WithTimeout(ctx, s.opts.callTimeout)
	defer cancel()
	raw, err := p.client.Request(cctx, "bydlak/status", nil)
	if err != nil {
		return EngineStatus{}, s.callErr(ctx, err)
	}
	var es EngineStatus
	if err := json.Unmarshal(raw, &es); err != nil {
		return EngineStatus{}, fmt.Errorf("engine status %s: %w", raw, err)
	}
	return es, nil
}
