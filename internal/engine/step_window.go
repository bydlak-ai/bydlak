package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"math"

	"github.com/bydlak-ai/bydlak/internal/core"
)

type stepWindows struct {
	size, limit, remaining int
	seen                   map[[32]byte]bool
	progress               int
}

func newStepWindows(size, extensions int) stepWindows {
	return stepWindows{size: size, limit: size, remaining: extensions}
}

func (w *stepWindows) record(calls []core.ToolCall, successful map[string]bool) {
	if w.remaining <= 0 {
		return
	}
	for _, call := range calls {
		if !successful[call.ID] {
			continue
		}
		var args any
		if err := json.Unmarshal(call.Args, &args); err != nil && len(bytes.TrimSpace(call.Args)) != 0 {
			continue
		}
		canonical, err := json.Marshal(args)
		if err != nil {
			continue
		}
		key := sha256.Sum256(append(append([]byte(call.Name), 0), canonical...))
		if w.seen == nil {
			w.seen = make(map[[32]byte]bool)
		}
		if !w.seen[key] {
			w.seen[key] = true
			w.progress++
		}
	}
}

func (w *stepWindows) extend() {
	if w.remaining <= 0 || w.progress < min(w.size, 2) || w.limit > math.MaxInt-w.size {
		return
	}
	w.limit += w.size
	w.remaining--
	w.progress = 0
}
