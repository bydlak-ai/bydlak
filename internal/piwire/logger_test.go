package piwire

import (
	"bytes"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/obs"
)

func TestConsoleLogLevel(t *testing.T) {
	for _, tc := range []struct {
		level       string
		info, debug bool
	}{{"", false, false}, {"invalid", false, false}, {"info", true, false}, {" DEBUG ", true, true}} {
		var out bytes.Buffer
		logger := newConsoleLogger(&out, tc.level)
		observer := obs.NewSlogObserver(logger)
		observer.ObserveEvent(t.Context(), core.MessageDelta{Text: "private delta"})
		observer.ObserveEvent(t.Context(), core.TurnComplete{})
		logger.Warn("fixture warning")
		logger.Error("fixture failure")
		got := out.String()
		if !strings.Contains(got, "fixture warning") || !strings.Contains(got, "fixture failure") || strings.Contains(got, "private delta") || strings.Contains(got, "turn complete") != tc.info || strings.Contains(got, "kernel event") != tc.debug {
			t.Errorf("level %q: %s", tc.level, got)
		}
	}
}
