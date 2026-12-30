package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/bydlak-ai/bydlak/internal/usageledger"
	"testing"
	"time"
)

func TestUsageCLI(t *testing.T) {
	dir := t.TempDir()
	l, err := usageledger.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.Record(context.Background(), usageledger.Event{ID: "id", At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Repo: "project", Model: "m", Endpoint: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := runUsage(&buf, dir, []string{"--by", "repo", "--endpoint", "local", "--from", "2026-01-01", "--to", "2026-01-01"}); err != nil {
		t.Fatal(err)
	}
	var rows []usageledger.Row
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].Group != "project" || rows[0].UnknownCost != 1 {
		t.Fatalf("unexpected CLI output: %s", buf.String())
	}
	for _, args := range [][]string{{"--from", "yesterday"}, {"--to", "2026-01-01", "--from", "2026-01-02"}, {"--by", "invalid"}, {"extra"}} {
		if runUsage(&buf, dir, args) == nil {
			t.Fatal(args)
		}
	}
}
