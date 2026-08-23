package usageledger

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReplayAcrossRestartAndRepos(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	open := func() *Ledger {
		l, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := open()
	at := time.Date(2026, 1, 1, 23, 30, 0, 0, time.FixedZone("west", -3600))
	n := int64(3)
	e := Event{ID: "request.1", Repo: "one", Model: "m", Endpoint: "local", At: at, Usage: &Tokens{Input: 10, Output: 5, CacheRead: &n, Reasoning: &n}, EstimatedMicroUSD: &n}
	record := func(want bool) {
		t.Helper()
		got, err := l.Record(ctx, e)
		if err != nil || got != want {
			t.Fatalf("record: %v %v", got, err)
		}
	}
	record(true)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l = open()
	defer func() { _ = l.Close() }()
	record(false)
	e.ID = "request.2"
	record(true)
	e.ID = "delegate.1"
	e.At = e.At.AddDate(0, 0, 1)
	e.Repo = "two"
	e.Endpoint = "remote"
	e.Usage = nil
	e.EstimatedMicroUSD = nil
	record(true)
	report := func(q Query) []Row {
		t.Helper()
		rows, err := l.Report(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	six := int64(6)
	want := Row{Group: "all", Attempts: 3, MissingUsage: 1, Input: 20, Output: 10, CacheRead: &six, Reasoning: &six, EstimatedMicroUSD: &six, UnknownCost: 1}
	if got := report(Query{}); !reflect.DeepEqual(got, []Row{want}) {
		t.Fatalf("lifetime: %+v", got)
	}
	for _, by := range []string{"repo", "endpoint"} {
		if got := report(Query{By: by}); len(got) != 2 || got[0].Attempts != 2 || got[1].Attempts != 1 {
			t.Fatalf("%s: %+v", by, got)
		}
	}
	if got := report(Query{From: "2026-01-02", To: "2026-01-02", By: "model", Repo: "one", Endpoint: "local", Model: "m"}); len(got) != 1 || got[0].Attempts != 2 || got[0].Group != "m" {
		t.Fatal(got)
	}
	if got := report(Query{To: "2026-01-01"}); len(got) != 1 || got[0].Attempts != 0 {
		t.Fatal(got)
	}
}
func TestInterruptedAttempt(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	l, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := Event{ID: "id", Repo: "r", Model: "m", Endpoint: "e", At: time.Now()}
	if ok, err := l.Begin(ctx, e); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	rows, err := l.Report(ctx, Query{})
	if err != nil || len(rows) != 1 || rows[0].Attempts != 1 || rows[0].MissingUsage != 1 || rows[0].UnknownCost != 1 {
		t.Fatal(rows, err)
	}
	e.Usage = &Tokens{Input: 7, OutputUnknown: true}
	if ok, err := l.Finish(ctx, e); !ok || err != nil {
		t.Fatal(ok, err)
	}
	e.Usage.Input = 99
	if ok, err := l.Finish(ctx, e); ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err = l.Report(ctx, Query{})
	if err != nil || len(rows) != 1 || rows[0].Attempts != 1 || rows[0].Input != 7 || rows[0].MissingUsage != 1 || rows[0].UnknownCost != 1 {
		t.Fatal(rows, err)
	}
}

func TestConcurrentReplay(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	var inserted atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := Open(dir)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = l.Close() }()
			ok, err := l.Record(context.Background(), Event{ID: "id", Repo: "repo", Model: "m", Endpoint: "e", At: time.Now()})
			if err != nil {
				t.Error(err)
			}
			if ok {
				inserted.Add(1)
			}
		}()
	}
	wg.Wait()
	if inserted.Load() != 1 {
		t.Fatal(inserted.Load())
	}
}
