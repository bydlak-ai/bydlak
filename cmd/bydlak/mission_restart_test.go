package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/plan"
	"github.com/bydlak-ai/bydlak/internal/sqlite"
)

func TestMissionHostRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	dir := t.TempDir()
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "test.db")
	home := t.TempDir()
	store, err := sqlite.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err = store.CreateSession(ctx, core.Session{ID: "operator", Status: core.SessionActive}); err != nil {
		t.Fatal(err)
	}
	file := func(id string) plan.MissionCriterion {
		f := plan.MissionFileCreate{Path: id + ".txt", Content: id + "\n"}
		return plan.MissionCriterion{ID: id, Verifier: plan.MissionCreateFileVerifier, Subject: plan.MissionFileSubject(f), Create: &f}
	}
	a := file("a")
	repo := filepath.Join(dir, "fixture.git")
	git := func(where string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = where
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(dir, "init", "--bare", "--object-format=sha1", repo)
	tree := git(repo, "mktree")
	before := git(repo, "commit-tree", tree, "-m", "before")
	after := git(repo, "commit-tree", tree, "-p", before, "-m", "after")
	git(repo, "update-ref", "--create-reflog", "refs/heads/main", before)
	pub := plan.MissionRefUpdate{Repository: repo, Ref: "refs/heads/main", Before: before, After: after}
	b := plan.MissionCriterion{ID: "b", Verifier: plan.MissionRefVerifier, Subject: plan.MissionRefSubject(pub), Publish: &pub}
	c := plan.MissionCriterion{ID: "c", Verifier: plan.MissionDraftVerifier, Subject: "c.txt", Requires: []string{"b"}, Create: &plan.MissionFileCreate{Path: "c.txt", Draft: "Write the continuation report"}}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Messages  []json.RawMessage `json:"messages"`
			Tools     []json.RawMessage `json:"tools"`
			MaxTokens int               `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Tools) != 0 || req.MaxTokens != 2048 || len(req.Messages) < 2 || !strings.Contains(string(req.Messages[1]), "Keep attribution") || !strings.Contains(string(req.Messages[1]), "revision 2") {
			t.Errorf("unexpected mission worker request: %+v, %v", req, err)
			http.Error(w, "bad worker request", 400)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"c\\n\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer provider.Close()
	m, err := store.CreateMission(ctx, dir, "operator", plan.MissionContract{Goal: "continue after interruption", Conventions: []string{"Keep attribution"}, Deadline: time.Now().Add(time.Hour), MaxAttempts: 2, MaxCalls: 1, Criteria: []plan.MissionCriterion{a, {ID: "release", Verifier: "distribution", Subject: "release", Blocker: "second machine needed"}, b, c}})
	if err != nil {
		t.Fatal(err)
	}
	start := func() (string, func()) {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkspaceFixtureHost$", "--", "--db", db, "web", "127.0.0.1:0")
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "BYDLAK_R1_HOST=1", "BYDLAK_MISSIONS=1", "BYDLAK_PROVIDER=openai", "BYDLAK_MODEL=fixture", "BYDLAK_OPENAI_BASE_URL=" + provider.URL + "/v1", "BYDLAK_OPENAI_API_KEY=fixture"}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ready := make(chan string, 1)
		done := make(chan error, 1)
		go func() {
			scan := bufio.NewScanner(stderr)
			for scan.Scan() {
				if strings.HasPrefix(scan.Text(), "http://127.0.0.1:") {
					select {
					case ready <- scan.Text():
					default:
					}
				}
			}
			done <- cmd.Wait()
		}()
		stop := func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
				if err := <-done; err == nil {
					t.Errorf("fixture host exited normally instead of being interrupted")
				}
				cmd.Process = nil
			}
		}
		t.Cleanup(stop)
		select {
		case url := <-ready:
			return url, stop
		case err := <-done:
			cmd.Process = nil
			t.Fatalf("host exited: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return "", nil
	}
	wait := func(predicate func() bool) {
		t.Helper()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for !predicate() {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-tick.C:
			}
		}
	}
	_, stop := start()
	wait(func() bool {
		var err error
		m, err = store.Mission(ctx, dir, "operator")
		if err != nil {
			t.Fatal(err)
		}
		return m.Snapshot.Work != nil && m.Snapshot.Work.Criterion == "b" && m.Snapshot.Work.State == plan.MissionWorkQueued
	})
	stop()
	m, err = store.Mission(ctx, dir, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if m.Snapshot.Work == nil || m.Snapshot.Work.Criterion != "b" || m.Snapshot.Work.State != plan.MissionWorkQueued {
		t.Fatalf("missed queued checkpoint: %+v", m.Snapshot.Work)
	}
	// Reproduce a crash after the external write but before its receipt.
	m.Snapshot.Work.State = plan.MissionWorkUnresolved
	m.Attempts[b.ID]++
	m.Contract.Goal = "continue amended mission"
	m.Snapshot.Revision = 2
	m.Snapshot.Evidence[0].Revision = 2
	if _, err = store.SaveMission(ctx, m, 1); err != nil {
		t.Fatal(err)
	}
	git(repo, "update-ref", pub.Ref, pub.After, pub.Before)
	url, stopSecond := start()
	wait(func() bool {
		m, err = store.Mission(ctx, dir, "operator")
		if err != nil {
			t.Fatal(err)
		}
		d := m.Decision(time.Now())
		return d.State == plan.MissionBlocked && d.Criterion == "release"
	})
	if m.Attempts["b"] != 1 || m.Attempts["c"] != 1 || len(m.Snapshot.Evidence) != 3 || m.Calls != 1 || calls.Load() != 1 {
		t.Fatalf("wrong attempts/evidence: %+v %+v", m.Attempts, m.Snapshot.Evidence)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/sessions/operator/mission", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var status plan.MissionStatus
	if err := json.NewDecoder(res.Body).Decode(&status); err != nil || status.Decision.Detail != "second machine needed" {
		t.Fatalf("status %d %+v: %v", res.StatusCode, status, err)
	}
	if got := git(repo, "reflog", "show", "--format=%H", pub.Ref); got != pub.After+"\n"+pub.Before {
		t.Fatalf("publication was not recorded exactly once: %q", got)
	}
	post := func(base, body string) plan.MissionStatus {
		t.Helper()
		r, err := http.Post(base+"/api/sessions/operator/mission", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		var st plan.MissionStatus
		if r.StatusCode != 200 || json.NewDecoder(r.Body).Decode(&st) != nil {
			t.Fatalf("mission update: %s", r.Status)
		}
		return st
	}
	st := post(url, `{"Operation":"stop"}`)
	if st.Decision.State != plan.MissionStopped {
		t.Fatalf("stop: %+v", st)
	}
	stopSecond()
	url, _ = start()
	r, err := http.Get(url + "/api/sessions/operator/mission")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	if r.StatusCode != 200 || json.NewDecoder(r.Body).Decode(&st) != nil || st.Decision.State != plan.MissionStopped {
		t.Fatalf("restart lost stop: %+v", st)
	}
	st = post(url, fmt.Sprintf(`{"Operation":"resume","Generation":%d}`, st.Generation))
	if st.Decision.State != plan.MissionBlocked || calls.Load() != 1 {
		t.Fatalf("resume replayed work: %+v, calls=%d", st, calls.Load())
	}
	got, err := os.ReadFile(filepath.Join(dir, "c.txt"))
	if err != nil || string(got) != "c\n" {
		t.Fatalf("c.txt: %q, %v", got, err)
	}
}
