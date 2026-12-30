package codingspec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

// WriteArgs are the arguments to write.
type WriteArgs struct {
	Path    string `json:"path" desc:"Path to the file to write — relative to the working directory, or absolute (any path on the machine)."`
	Content string `json:"content" desc:"Content to write to the file."`
}

// writeSpec creates or overwrites a file with the given content verbatim,
// creating parent directories, matching pi's write tool. Note: pi's write does
// NOT preserve BOM or line endings (it is a complete rewrite); only edit does.
// The "bytes" count matches pi's content.length (Unicode code points), equal to
// the byte count for ASCII. The new version is noted in the read ledger so
// edit's staleness guard does not misfire on the model's own write.
//
// Staleness guard (symmetric with edit): if the model read or wrote this file
// earlier in the turn and it has since changed on disk (a background job or
// another agent), the overwrite is refused so one actor cannot silently clobber
// another's concurrent write. A brand-new file, or one the model never saw this
// turn, has nothing to be stale against and writes freely.
func writeSpec(root string, ledger *readLedger, cp *checkpointer) tool.Spec {
	g := guardFor(root)
	spec := tool.NewRichSpec("write",
		"Write content to a file. Creates the file if it doesn't exist, overwrites if it does. Automatically creates parent directories.",
		false,
		func(ctx context.Context, a WriteArgs) (tool.Result, error) {
			abs, err := tool.Resolve(root, a.Path)
			if err != nil {
				return tool.Result{}, err
			}
			if err := g.check(a.Path, abs); err != nil {
				return tool.Result{}, err
			}
			key := tool.ResourceKey(abs)
			unlock := lockMutation(key)
			defer unlock()
			turn := turnFromContext(ctx)
			existing, err := os.ReadFile(abs)
			overwrite := err == nil
			if overwrite {
				if prev, ok := ledger.peekVersion(turn, key); ok && prev != fileVersion(existing) {
					return tool.Result{}, fmt.Errorf("%s changed on disk since you last saw it this turn, so overwriting it would clobber another change. Use changes to inspect what moved, re-read the file, merge your intended content with the new version, and retry.", a.Path)
				}
			} else if os.IsNotExist(err) {
				if _, ok := ledger.peekVersion(turn, key); ok {
					return tool.Result{}, fmt.Errorf("%s was deleted since you last saw it this turn, so recreating it would clobber another change. Use changes to inspect what moved, then decide whether to leave it deleted or recreate it intentionally.", a.Path)
				}
			} else {
				return tool.Result{}, fmt.Errorf("write: %w", err)
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return tool.Result{}, fmt.Errorf("write: %w", err)
			}
			after := []byte(a.Content)
			record := cp.prepareWrite(ctx, abs, after)
			if err := os.WriteFile(abs, after, 0o644); err != nil {
				return tool.Result{}, fmt.Errorf("write: %w", err)
			}
			ledger.noteVersion(turn, key, fileVersion(after))
			msg := fmt.Sprintf("Successfully wrote %d bytes to %s", utf8.RuneCountInString(a.Content), a.Path)
			if record == nil || !record() {
				msg += "\n\nNote: this write is not covered by safe undo."
			}
			details := writeDetails{Overwrite: overwrite}
			if len(existing)+len(after) <= 128<<10 {
				details.ImpactSymbol = changedGoFunction(a.Path, string(existing), a.Content)
			}
			if overwrite {
				details.Diff = overwriteDiff(existing, a.Content)
			}
			encoded, _ := json.Marshal(details)
			return tool.Result{Content: msg, Details: encoded}, nil
		})
	return tool.WithAccess(spec, func(a WriteArgs) core.AccessSet {
		return writeAccess(root, a.Path)
	})
}

type writeDetails struct {
	Overwrite    bool   `json:"overwrite"`
	ImpactSymbol string `json:"impactSymbol,omitempty"`
	Diff         string `json:"diff,omitempty"`
}

const maxOverwriteDiffBytes = 64 * 1024

func overwriteDiff(before []byte, after string) string {
	if string(before) == after {
		return ""
	}
	if len(before)+len(after) > maxOverwriteDiffBytes {
		return "(diff omitted: file too large to display)"
	}
	if !utf8.Valid(before) || bytes.IndexByte(before, 0) >= 0 || strings.IndexByte(after, 0) >= 0 {
		return "(diff omitted: binary content)"
	}
	oldLines := slices.Collect(strings.SplitAfterSeq(string(before), "\n"))
	newLines := slices.Collect(strings.SplitAfterSeq(after, "\n"))
	diff := renderDiffLines(trimTrailingEmptyLine(oldLines), trimTrailingEmptyLine(newLines), 3, true)
	var visible strings.Builder
	for _, r := range diff {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			quoted := strconv.QuoteRune(r)
			visible.WriteString(quoted[1 : len(quoted)-1])
		} else {
			visible.WriteRune(r)
		}
	}
	return visible.String()
}

func trimTrailingEmptyLine(lines []string) []string {
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		return lines[:len(lines)-1]
	}
	return lines
}

// writeAccess is the footprint of a single-file mutator (write, edit): it writes
// exactly its target path. An unresolvable path is unbounded so the call is
// isolated rather than scheduled as if it touched nothing.
func writeAccess(root, path string) core.AccessSet {
	abs, err := tool.Resolve(root, path)
	if err != nil {
		return core.AccessSet{Unknown: true}
	}
	return core.AccessSet{Writes: []string{tool.ResourceKey(abs)}}
}
