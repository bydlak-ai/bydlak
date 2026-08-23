package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// Build web assets into a temporary directory, then run:
// BYDLAK_R1_DIST=/absolute/path/to/assets go test ./cmd/bydlak -run '^TestWorkspaceReverseReopen$' -count=1 -v
func TestWorkspaceReverseReopen(t *testing.T) {
	dist := os.Getenv("BYDLAK_R1_DIST")
	if dist == "" {
		t.Skip("set BYDLAK_R1_DIST to a freshly built web dist and install Chromium")
	}
	if !filepath.IsAbs(dist) {
		t.Fatal("BYDLAK_R1_DIST must be absolute")
	}
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + home,
		"USERPROFILE=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// Use existing objects without writing any commits or changing the source checkout.
	aRoot, bRoot, fresh := filepath.Join(tmp, "a"), filepath.Join(tmp, "b"), filepath.Join(tmp, "fresh")
	git("", "clone", "--shared", "--no-checkout", "--single-branch", "--no-tags", "../..", aRoot)
	git(aRoot, "worktree", "add", "--detach", "--no-checkout", bRoot)
	git("", "init", fresh)
	nested := filepath.Join(aRoot, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}

	loopbackURL := regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`)
	start := func(dir, addr string, extraEnv ...string) (string, func()) {
		t.Helper()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe, "-test.run=^TestWorkspaceFixtureHost$", "--", "--db", ":memory:", "--web-dist", dist, "web", addr)
		cmd.Dir, cmd.Env = dir, append(append(slices.Clone(env), "BYDLAK_R1_HOST=1"), extraEnv...)
		log := new(strings.Builder)
		stdout, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		url := make(chan string, 1)
		done := make(chan error, 1)
		go func() {
			scan := bufio.NewScanner(stdout)
			for scan.Scan() {
				line := scan.Text()
				fmt.Fprintln(log, line)
				if loopbackURL.MatchString(line) {
					url <- line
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
					t.Errorf("host in %s: %v\n%s", dir, err, log)
				}
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				err := <-done
				t.Errorf("host in %s did not stop: %v\n%s", dir, err, log)
			}
		}
		t.Cleanup(stop)
		select {
		case origin := <-url:
			return origin, stop
		case err := <-done:
			stopped = true
			t.Fatalf("host in %s exited before listen: %v\n%s", dir, err, log)
		case <-time.After(15 * time.Second):
			t.Fatalf("host in %s did not start", dir)
		}
		return "", nil
	}

	newBrowser := func() (context.Context, func()) {
		t.Helper()
		lifetime, cancelLifetime := context.WithTimeout(context.Background(), 90*time.Second)
		t.Cleanup(cancelLifetime)
		alloc, cancel := chromedp.NewExecAllocator(lifetime, append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.UserDataDir(t.TempDir()), chromedp.WindowSize(1280, 900),
			chromedp.Flag("no-proxy-server", true), chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"))...)
		browser, closeBrowser := chromedp.NewContext(alloc)
		t.Cleanup(cancel)
		t.Cleanup(closeBrowser)
		if err := chromedp.Run(browser); err != nil {
			t.Fatal(err)
		}
		return browser, func() { closeBrowser(); cancel() }
	}
	open := func(browser context.Context, origin, preload string) context.Context {
		t.Helper()
		tab, closeTab := chromedp.NewContext(browser)
		t.Cleanup(closeTab)
		if err := chromedp.Run(tab); err != nil {
			t.Fatal(err)
		}
		if preload != "" {
			runR1Browser(t, tab, chromedp.ActionFunc(func(ctx context.Context) error {
				_, err := page.AddScriptToEvaluateOnNewDocument(preload).Do(ctx)
				return err
			}))
		}
		runR1Browser(t, tab, chromedp.Navigate(origin), chromedp.WaitVisible(`[role="tab"]`, chromedp.ByQuery))
		return tab
	}

	a, stopA := start(nested, "127.0.0.1:0")
	b, stopB := start(bRoot, "127.0.0.1:0")
	browser, closeBrowser := newBrowser()
	aTab, bTab := open(browser, a, ""), open(browser, b, "")
	clean := r1UI{Panes: [][]string{{"*New Agent"}}, Geometry: "single", Focus: 0}
	click := func(tab context.Context, selector string) {
		t.Helper()
		runR1Browser(t, tab, chromedp.Click(selector, chromedp.ByQuery))
	}
	// Dismiss first-run provider onboarding; restarting either keyless checkout must not open it again.
	for _, tab := range []context.Context{aTab, bTab} {
		click(tab, `[role="tab"][aria-label="Settings"] button[title="Close"]`)
		assertR1UI(t, tab, clean)
	}
	click(aTab, `button[aria-label="History"]`)
	click(aTab, `button[aria-label="Split pane right"]`)
	click(aTab, `[role="tab"][aria-label="New Agent"]`)
	click(bTab, `button[aria-label="Split pane down"]`)
	runR1Browser(t, bTab,
		chromedp.Click(`(//*[@role='tablist'])[1]//button[@aria-label='New tab']`, chromedp.BySearch),
		chromedp.Click(`//button[normalize-space(.)='New agent']`, chromedp.BySearch),
		chromedp.Click(`(//*[@role='tablist'])[2]//*[@role='tab']`, chromedp.BySearch))
	wantA := r1UI{Panes: [][]string{{"*New Agent", "History"}, {"*New Agent"}}, Geometry: "right", Focus: 0}
	wantB := r1UI{Panes: [][]string{{"New Agent", "*New Agent"}, {"*New Agent"}}, Geometry: "down", Focus: 1}
	assertR1UI(t, aTab, wantA)
	assertR1UI(t, bTab, wantB)
	keyA := waitR1Saved(t, a, wantA)
	keyB := waitR1Saved(t, b, wantB)
	if keyA == keyB {
		t.Fatal("linked worktree shares the primary checkout's key")
	}
	stopA()
	stopB()
	closeBrowser()

	git(aRoot, "switch", "-c", "r1-reopened")
	// Reopen in reverse order, swapping the previous origins and using a fresh browser profile.
	bAgain, stopBAgain := start(bRoot, strings.TrimPrefix(a, "http://"))
	aAgain, stopAAgain := start(aRoot, strings.TrimPrefix(b, "http://"))
	if bAgain != a || aAgain != b {
		t.Fatalf("expected swapped origins, got B=%s A=%s", bAgain, aAgain)
	}
	browser, _ = newBrowser()
	bTab = open(browser, bAgain, "")
	assertR1UI(t, bTab, wantB)
	aTab = open(browser, aAgain, "")
	assertR1UI(t, aTab, wantA)
	if waitR1Saved(t, bAgain, wantB) != keyB || waitR1Saved(t, aAgain, wantA) != keyA {
		t.Fatal("checkout identity changed after reopening")
	}
	// The split action targets the focused pane, so the new tab's position proves focus was restored.
	click(bTab, `button[aria-label="Split pane right"]`)
	assertR1UI(t, bTab, r1UI{Panes: append(slices.Clone(wantB.Panes), []string{"*New Agent"}), Geometry: "down"})
	click(aTab, `button[aria-label="Split pane down"]`)
	assertR1UI(t, aTab, r1UI{Panes: [][]string{wantA.Panes[0], {"*New Agent"}, wantA.Panes[1]}, Geometry: "down"})
	stopBAgain()
	stopAAgain()

	freshOrigin, _ := start(fresh, strings.TrimPrefix(a, "http://"),
		"BYDLAK_OPENAI_API_KEY=r1-local-placeholder", "BYDLAK_OPENAI_BASE_URL=http://127.0.0.1:0/v1")
	legacy := `{"version":1,"layout":{"root":{"kind":"pane","id":1},"tabs":[{"key":1,"pane":1,"title":"Wrong checkout"}],"paneActive":{"1":1},"focusedPane":1}}`
	freshTab := open(browser, freshOrigin, fmt.Sprintf(`localStorage.setItem("bydlak.workspace", %q); localStorage.setItem("bydlak.theme", "light-plus");`, legacy))
	assertR1UI(t, freshTab, clean)
	var storage []string
	runR1Browser(t, freshTab, chromedp.Evaluate(`[localStorage.getItem('bydlak.workspace'), localStorage.getItem('bydlak.theme'), document.documentElement.style.colorScheme]`, &storage))
	if !slices.Equal(storage, []string{legacy, "light-plus", "light"}) {
		t.Fatalf("legacy layout or separate browser theme changed: %q", storage)
	}
	if _, err := os.Stat(filepath.Join(fresh, ".bydlak", "workspace.json")); !os.IsNotExist(err) {
		t.Fatalf("clean checkout should have no snapshot: %v", err)
	}
}

func TestWorkspaceFixtureHost(t *testing.T) {
	if os.Getenv("BYDLAK_R1_HOST") != "1" {
		t.Skip("subprocess of TestWorkspaceReverseReopen")
	}
	if i := slices.Index(os.Args, "--"); i < 0 {
		t.Fatal("missing fixture host arguments")
	} else if err := dispatch(os.Args[i+1:]); err != nil {
		t.Fatal(err)
	}
}

func runR1Browser(t *testing.T, tab context.Context, actions ...chromedp.Action) {
	t.Helper()
	ctx, cancel := context.WithTimeout(tab, 15*time.Second)
	defer cancel()
	if err := chromedp.Run(ctx, actions...); err != nil {
		t.Fatal(err)
	}
}

type r1UI struct {
	Panes    [][]string
	Geometry string
	Focus    int
}

func assertR1UI(t *testing.T, tab context.Context, want r1UI) {
	t.Helper()
	var got r1UI
	expression := `(() => {
		const strips = [...document.querySelectorAll('[role=tablist]')];
		const rects = strips.map(x => x.getBoundingClientRect());
		return {
			Panes: strips.map(x => [...x.querySelectorAll('[role=tab]')].map(tab =>
				(tab.getAttribute('aria-selected') === 'true' ? '*' : '') + tab.getAttribute('aria-label'))),
			Geometry: strips.length === 1 ? 'single' : rects[1].top > rects[0].top ? 'down' : 'right',
		};
	})()`
	want.Focus = 0
	deadline := time.Now().Add(3 * time.Second)
	for {
		runR1Browser(t, tab, chromedp.Evaluate(expression, &got))
		if reflect.DeepEqual(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("browser layout = %+v, want %+v", got, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitR1Saved(t *testing.T, origin string, want r1UI) string {
	t.Helper()
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: time.Second, Transport: transport}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		res, err := client.Get(origin + "/api/workspace")
		if err != nil {
			t.Fatal(err)
		}
		var snap struct {
			Layout struct {
				Root struct {
					Dir  string
					A, B struct{ ID int }
				}
				Tabs []struct {
					Key, Pane int
					Title     string
				}
				PaneActive  map[int]int
				FocusedPane int
			}
		}
		err = json.NewDecoder(res.Body).Decode(&snap)
		_ = res.Body.Close()
		if res.StatusCode == http.StatusOK && err == nil {
			x := snap.Layout
			got := r1UI{Panes: make([][]string, 2), Geometry: x.Root.Dir, Focus: -1}
			for i, pane := range []int{x.Root.A.ID, x.Root.B.ID} {
				if x.FocusedPane == pane {
					got.Focus = i
				}
				for _, tab := range x.Tabs {
					if tab.Pane != pane {
						continue
					}
					title := tab.Title
					if title == "" {
						title = "New Agent"
					}
					if x.PaneActive[pane] == tab.Key {
						title = "*" + title
					}
					got.Panes[i] = append(got.Panes[i], title)
				}
			}
			if key := res.Header.Get("X-Workspace-Key"); key != "" && reflect.DeepEqual(got, want) {
				return key
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not persist layout %+v", origin, want)
	return ""
}
