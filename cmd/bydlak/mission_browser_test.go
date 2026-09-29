package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// Run after rebuilding web/dist: BYDLAK_MISSION_BROWSER=1 go test ./cmd/bydlak -run '^TestMissionBrowser$' -count=1 -v
func TestMissionBrowser(t *testing.T) {
	if os.Getenv("BYDLAK_MISSION_BROWSER") != "1" {
		t.Skip("set BYDLAK_MISSION_BROWSER=1 to test embedded assets in Chromium")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	workspace, home := t.TempDir(), t.TempDir()
	occupied := filepath.Join(workspace, "occupied.txt")
	if err := os.WriteFile(occupied, []byte("original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	origin, stop := startMissionBrowserHost(t, ctx, workspace, home, "127.0.0.1:0", true)
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.UserDataDir(t.TempDir()), chromedp.WindowSize(1280, 900),
		chromedp.Flag("no-proxy-server", true), chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"))...)
	defer closeAlloc()
	browser, closeBrowser := chromedp.NewContext(alloc)
	defer closeBrowser()
	if err := chromedp.Run(browser); err != nil {
		t.Fatal(err)
	}
	run := func(actions ...chromedp.Action) { t.Helper(); runR1Browser(t, browser, actions...) }
	// Observe real chat binds without replacing the network or injecting a session ID.
	run(chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`
			window.missionTestBinds = [];
			window.WebSocket = class extends WebSocket {
				constructor(...args) {
					super(...args);
					if (new URL(this.url).pathname !== '/api/ws') return;
					this.addEventListener('message', ({data}) => {
						const frame = JSON.parse(data);
						if (frame.type === 'opened') window.missionTestBinds.push(frame.session_id);
					});
				}
			};`).Do(ctx)
		return err
	}))
	const panel = `//section[@aria-label='Mission']`
	button := func(label string) chromedp.Action {
		return chromedp.Click(panel+`//button[normalize-space(.)='`+label+`' and not(@disabled)]`, chromedp.BySearch)
	}
	state := func(text string) chromedp.Action {
		return chromedp.WaitVisible(panel+`//*[@role='status' and contains(normalize-space(.), '`+text+`')]`, chromedp.BySearch)
	}
	contract := func(goal, path, text, submit string) {
		t.Helper()
		run(chromedp.SendKeys(panel+`//label[contains(., 'Goal')]/input`, goal, chromedp.BySearch),
			chromedp.SendKeys(panel+`//label[contains(., 'Workspace-relative file')]/input`, path, chromedp.BySearch),
			chromedp.SendKeys(panel+`//textarea`, text, chromedp.BySearch), button(submit))
	}
	var session string
	run(chromedp.Navigate(origin), chromedp.Click(`[role="tab"][aria-label="Settings"] button[title="Close"]`, chromedp.ByQuery))
	run(button("New file mission"), chromedp.Evaluate(`window.missionTestBinds[0]`, &session))
	if session == "" {
		t.Fatal("missing bound chat session")
	}
	contract("Fixture mission", "occupied.txt", "replacement", "Authorize and start")
	run(state("blocked · target differs; existing work was not overwritten"), button("Stop mission"), state("stopped · operator stop"))
	t.Log("new-chat start and stop: browser showed the real file blocker, then operator stop")

	stop()
	startMissionBrowserHost(t, ctx, workspace, home, origin[len("http://"):], true)
	var reconnected string
	run(chromedp.Poll(`window.missionTestBinds[1] || null`, &reconnected), state("stopped · operator stop"))
	if reconnected != session {
		t.Fatalf("reconnect bound %q, want %q", reconnected, session)
	}
	var reloaded string
	run(chromedp.Reload(), state("stopped · operator stop"), chromedp.Poll(`window.missionTestBinds[0] || null`, &reloaded))
	if reloaded != session {
		t.Fatalf("reload bound %q, want %q", reloaded, session)
	}
	t.Log("host restart and page reload both rebound the same stopped mission's chat")
	run(chromedp.EmulateViewport(390, 844), button("Resume mission"),
		state("blocked · target differs; existing work was not overwritten"), button("Replace contract"))
	contract("Fixture replacement", "result.txt", "verified bytes", "Authorize replacement")
	run(state("complete ·"), chromedp.WaitVisible(panel+`//strong[normalize-space(.)='Mission: Fixture replacement']`, chromedp.BySearch))
	for path, want := range map[string]string{occupied: "original\n", filepath.Join(workspace, "result.txt"): "verified bytes"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
	t.Log("resume preserved the blocker; explicit replacement completed and left original bytes intact")

	disabledOrigin, _ := startMissionBrowserHost(t, ctx, t.TempDir(), t.TempDir(), "127.0.0.1:0", false)
	run(chromedp.Navigate(disabledOrigin), chromedp.Click(`[role="tab"][aria-label="Settings"] button[title="Close"]`, chromedp.ByQuery),
		chromedp.Poll(`performance.getEntriesByType('resource').some(({name, responseStatus}) =>
			new URL(name).pathname === '/api/sessions/' + window.missionTestBinds[0] + '/mission' && responseStatus === 404)`, nil),
		chromedp.WaitNotPresent(panel, chromedp.BySearch))
	t.Log("disabled clean host returned no mission and rendered no mission controls")
}

func startMissionBrowserHost(t *testing.T, ctx context.Context, workspace, home, addr string, enabled bool) (string, func()) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWorkspaceFixtureHost$", "--", "--db", filepath.Join(workspace, "fixture.db"), "web", addr)
	cmd.Dir = workspace
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home, "USERPROFILE=" + home,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "BYDLAK_R1_HOST=1"}
	if enabled {
		cmd.Env = append(cmd.Env, "BYDLAK_MISSIONS=1")
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
	done := make(chan error, 1)
	loopback := regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`)
	go func() {
		scan := bufio.NewScanner(stderr)
		for scan.Scan() {
			if loopback.MatchString(scan.Text()) {
				select {
				case ready <- scan.Text():
				default:
				}
			}
		}
		done <- cmd.Wait()
	}()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("fixture host shutdown: %v", err)
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			t.Errorf("fixture host did not shut down before timeout: %v", <-done)
		}
	}
	t.Cleanup(stop)
	select {
	case origin := <-ready:
		return origin, stop
	case err := <-done:
		stopped = true
		t.Fatalf("fixture host exited before listen: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("fixture host did not listen")
	}
	return "", nil
}
