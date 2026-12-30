package codingspec

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/codeintel"
	"github.com/bydlak-ai/bydlak/internal/tool"
)

// Agent-ignore enforcement (U6, ADR-0043, KTD9): Bydlak's own tools refuse
// blocked paths on direct access, by every route, and skip them silently in
// listings and walks. Index-only files (.gitignore) do not block.

const excludedSecrets = `excluded by .cursorignore (rule "secrets/")`

// newPolicyFixture builds a git repo with secrets/ blocked by .cursorignore,
// dist/ index-only via .gitignore, a nested .geminiignore, and a symlink
// link -> secrets.
func newPolicyFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		".git/HEAD":              "ref: refs/heads/main\n",
		".cursorignore":          "secrets/\n",
		".gitignore":             "dist/\n",
		"secrets/prod.json":      `{"token": "needle-secret"}` + "\n",
		"secrets/deep/x.json":    `{"needle": "deep"}` + "\n",
		"dist/app.js":            "console.log('needle dist')\n",
		"src/app.json":           `{"needle": "app"}` + "\n",
		"src/.geminiignore":      "private.json\n",
		"src/private.json":       `{"needle": "private"}` + "\n",
		"src/inner/ok.json":      `{"needle": "inner"}` + "\n",
		"src/inner/private.json": `{"needle": "inner private"}` + "\n",
	})
	if err := os.Symlink("secrets", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("secrets", "prod.json"), filepath.Join(root, "leak.json")); err != nil {
		t.Fatal(err)
	}
	return root
}

func invokeSpec(t *testing.T, spec tool.Spec, args any) (string, error) {
	t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	res, err := spec.Invoke(context.Background(), b)
	return res.Content, err
}

func wantExcluded(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%s: err = %v, want it to contain %q", what, err, want)
	}
}

func TestPolicyReadRefusesBlockedByEveryRoute(t *testing.T) {
	root := newPolicyFixture(t)
	read := readSpec(root, newReadLedger())
	// Covers AE4, plus the absolute, ../ and symlinked routes.
	for _, p := range []string{
		"secrets/prod.json",
		filepath.Join(root, "secrets", "prod.json"),
		filepath.Join("..", filepath.Base(root), "secrets", "prod.json"),
		"./src/../secrets/prod.json",
		"link/prod.json",
		filepath.Join(root, "link", "prod.json"),
		"leak.json",
		"secrets/deep/x.json",
	} {
		_, err := invokeSpec(t, read, ReadArgs{Path: p})
		wantExcluded(t, "read "+p, err, excludedSecrets)
	}
	// The nested .geminiignore blocks src/private.json at any depth below it.
	_, err := invokeSpec(t, read, ReadArgs{Path: "src/inner/private.json"})
	wantExcluded(t, "read src/inner/private.json", err, `excluded by .geminiignore (rule "private.json")`)

	// Covers AE8: .gitignore is index-only, so dist/app.js stays readable.
	out, err := invokeSpec(t, read, ReadArgs{Path: "dist/app.js"})
	if err != nil || !strings.Contains(out, "needle dist") {
		t.Fatalf("read dist/app.js = %q, %v", out, err)
	}
	// Agent-ignore files themselves are not blocked.
	if _, err := invokeSpec(t, read, ReadArgs{Path: ".cursorignore"}); err != nil {
		t.Fatalf("read .cursorignore: %v", err)
	}
}

func TestPolicyToolsRootedInRepoSubdirectory(t *testing.T) {
	repo := newPolicyFixture(t)
	writeFixture(t, repo, map[string]string{
		".agentignore":     "app/private/\n",
		"app/private/k.go": "package private // needle-private\n",
		"app/main.go":      "package main // needle-main\n",
	})
	root := filepath.Join(repo, "app")
	_, err := invokeSpec(t, readSpec(root, newReadLedger()), ReadArgs{Path: "private/k.go"})
	wantExcluded(t, "read private/k.go", err, `excluded by .agentignore (rule "app/private/")`)
	out, err := invokeSpec(t, lsSpec(root), LsArgs{})
	if err != nil || out != "main.go" {
		t.Fatalf("ls app = %q, %v", out, err)
	}
	for _, native := range []bool{true, false} {
		if got := mustGrep(t, root, native, GrepArgs{Pattern: "needle"}); strings.Contains(got, "needle-private") || !strings.Contains(got, "needle-main") {
			t.Fatalf("grep (native=%v) from app:\n%s", native, got)
		}
	}
}

func TestPolicyCaseVariantIgnoreFile(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		".git/HEAD":     "ref: refs/heads/main\n",
		".CursorIgnore": "secret.txt\n",
		"secret.txt":    "needle-secret\n",
		"public.txt":    "needle-public\n",
	})
	if _, err := os.Stat(filepath.Join(root, ".cursorignore")); err != nil {
		t.Skip("case-sensitive volume: .CursorIgnore is not .cursorignore here")
	}
	_, err := invokeSpec(t, readSpec(root, newReadLedger()), ReadArgs{Path: "secret.txt"})
	wantExcluded(t, "read secret.txt", err, "excluded by .cursorignore")
	out, err := invokeSpec(t, lsSpec(root), LsArgs{})
	if err != nil || strings.Contains(out, "secret.txt") {
		t.Fatalf("ls = %q, %v", out, err)
	}
	out, err = invokeSpec(t, findSpec(root), FindArgs{Pattern: "*.txt"})
	if err != nil || strings.Contains(out, "secret.txt") || !strings.Contains(out, "public.txt") {
		t.Fatalf("find = %q, %v", out, err)
	}
	for _, native := range []bool{true, false} {
		if got := mustGrep(t, root, native, GrepArgs{Pattern: "needle"}); strings.Contains(got, "needle-secret") || !strings.Contains(got, "needle-public") {
			t.Fatalf("grep (native=%v):\n%s", native, got)
		}
	}
}

func TestPolicyLs(t *testing.T) {
	root := newPolicyFixture(t)
	ls := lsSpec(root)
	out, err := invokeSpec(t, ls, LsArgs{})
	if err != nil {
		t.Fatal(err)
	}
	want := ".cursorignore\n.git/\n.gitignore\ndist/\nsrc/"
	if out != want {
		t.Fatalf("ls root:\n got %q\nwant %q", out, want)
	}
	out, err = invokeSpec(t, ls, LsArgs{Path: "src"})
	if err != nil || out != ".geminiignore\napp.json\ninner/" {
		t.Fatalf("ls src = %q, %v", out, err)
	}
	out, err = invokeSpec(t, ls, LsArgs{Path: "src/inner"})
	if err != nil || out != "ok.json" {
		t.Fatalf("ls src/inner = %q, %v", out, err)
	}
	for _, p := range []string{"secrets", "link", filepath.Join(root, "secrets"), "secrets/deep"} {
		_, err := invokeSpec(t, ls, LsArgs{Path: p})
		wantExcluded(t, "ls "+p, err, excludedSecrets)
	}
}

func TestPolicyGrepNative(t *testing.T) {
	root := newPolicyFixture(t)
	got := mustGrep(t, root, true, GrepArgs{Pattern: "needle"})
	// dist/ is .gitignored, so it is not searched (AE8) though it is readable.
	want := "src/app.json:1: {\"needle\": \"app\"}\nsrc/inner/ok.json:1: {\"needle\": \"inner\"}"
	if got != want {
		t.Fatalf("grep:\n got %q\nwant %q", got, want)
	}
	// Searching a subtree still honours agent-ignore files above it.
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Path: "src/inner"}); got != `ok.json:1: {"needle": "inner"}` {
		t.Fatalf("grep src/inner = %q", got)
	}
	for _, p := range []string{"secrets", "secrets/prod.json", "link", "leak.json"} {
		_, err := runGrep(t, root, true, GrepArgs{Pattern: "needle", Path: p})
		wantExcluded(t, "grep path "+p, err, excludedSecrets)
	}
}

func TestPolicyGrepRg(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed; parseRgMatches is covered by TestPolicyRgPostFilter")
	}
	root := newPolicyFixture(t)
	got := mustGrep(t, root, false, GrepArgs{Pattern: "needle"})
	for _, leaked := range []string{"secret", "deep", "private"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("rg grep leaked %q:\n%s", leaked, got)
		}
	}
	if !strings.Contains(got, "src/app.json") {
		t.Fatalf("rg grep lost an allowed file:\n%s", got)
	}
}

// rgMatchLine renders one rg --json match event.
func rgMatchLine(path string, line int, text string) string {
	var ev rgEvent
	ev.Type = "match"
	ev.Data.Path.Text = path
	ev.Data.LineNumber = line
	ev.Data.Lines.Text = text
	b, _ := json.Marshal(ev)
	return string(b)
}

func TestPolicyRgPostFilter(t *testing.T) {
	root := newPolicyFixture(t)
	g := guardFor(root)
	stream := strings.Join([]string{
		`{"type":"begin","data":{"path":{"text":"` + filepath.Join(root, "secrets", "prod.json") + `"}}}`,
		rgMatchLine(filepath.Join(root, "secrets", "prod.json"), 1, "needle-secret\n"),
		rgMatchLine(filepath.Join(root, "secrets", "deep", "x.json"), 1, "deep\n"),
		rgMatchLine(filepath.Join(root, "src", "private.json"), 1, "private\n"),
		rgMatchLine(filepath.Join(root, "src", "inner", "private.json"), 1, "inner private\n"),
		rgMatchLine(filepath.Join(root, "dist", "app.js"), 1, "dist\n"),
		rgMatchLine(filepath.Join(root, "src", "app.json"), 1, "app\n"),
		rgMatchLine(filepath.Join(root, "src", "inner", "ok.json"), 1, "inner\n"),
		`{"type":"summary","data":{}}`,
	}, "\n")
	matches, limited := parseRgMatches(strings.NewReader(stream), 100, g.resultFilter())
	var got []string
	for _, m := range matches {
		got = append(got, m.text)
	}
	if limited || strings.Join(got, "") != "dist\napp\ninner\n" {
		t.Fatalf("filtered rg matches = %q (limited %v)", got, limited)
	}
	// Blocked matches do not consume the limit.
	matches, limited = parseRgMatches(strings.NewReader(stream), 2, g.resultFilter())
	if !limited || len(matches) != 2 || matches[0].text != "dist\n" || matches[1].text != "app\n" {
		t.Fatalf("limited rg matches = %+v (limited %v)", matches, limited)
	}
	// Without agent-ignore files every match passes.
	plain := t.TempDir()
	writeFixture(t, plain, map[string]string{"secrets/prod.json": "x\n"})
	if keep := guardFor(plain).resultFilter(); !keep(filepath.Join(plain, "secrets", "prod.json")) {
		t.Fatal("filter dropped a file in a repo without agent-ignore files")
	}
}

func TestPolicyFind(t *testing.T) {
	root := newPolicyFixture(t)
	got, err := runFind(t, root, FindArgs{Pattern: "**/*.json"})
	if err != nil || got != "src/app.json\nsrc/inner/ok.json" {
		t.Fatalf("find **/*.json = %q, %v", got, err)
	}
	got, err = runFind(t, root, FindArgs{Pattern: "*"})
	if err != nil || strings.Contains(got, "secrets") || strings.Contains(got, "link") || strings.Contains(got, "leak") || strings.Contains(got, "private") {
		t.Fatalf("find * leaked a blocked entry: %q, %v", got, err)
	}
	for _, p := range []string{"secrets", "link"} {
		_, err := runFind(t, root, FindArgs{Pattern: "*", Path: p})
		wantExcluded(t, "find path "+p, err, excludedSecrets)
	}
}

func TestPolicyWriteAndEditRefuseBeforeChanging(t *testing.T) {
	root := newPolicyFixture(t)
	ledger := newReadLedger()
	cp := newCheckpointer(root)
	write := writeSpec(root, ledger, cp)
	edit := editSpec(root, ledger, cp)
	prod := filepath.Join(root, "secrets", "prod.json")
	before, _ := os.ReadFile(prod)

	_, err := invokeSpec(t, write, WriteArgs{Path: "secrets/prod.json", Content: "pwned"})
	wantExcluded(t, "write existing", err, excludedSecrets)
	_, err = invokeSpec(t, edit, EditArgs{Path: "link/prod.json", Edits: []Edit{{OldText: "needle-secret", NewText: "pwned"}}})
	wantExcluded(t, "edit via symlink", err, excludedSecrets)
	if after, _ := os.ReadFile(prod); string(after) != string(before) {
		t.Fatalf("blocked file changed: %q", after)
	}
	for _, p := range []string{"secrets/new.json", "secrets/sub/dir/new.json", "link/new.json", filepath.Join(root, "secrets", "abs.json")} {
		_, err := invokeSpec(t, write, WriteArgs{Path: p, Content: "x"})
		wantExcluded(t, "write "+p, err, excludedSecrets)
	}
	for _, p := range []string{"secrets/new.json", "secrets/sub", "secrets/abs.json"} {
		if _, err := os.Lstat(filepath.Join(root, p)); !os.IsNotExist(err) {
			t.Fatalf("%s was created (err %v)", p, err)
		}
	}
	// Index-only paths stay writable.
	if _, err := invokeSpec(t, write, WriteArgs{Path: "dist/new.js", Content: "ok"}); err != nil {
		t.Fatalf("write dist/new.js: %v", err)
	}
}

func TestPolicyUndoNeverRestoresIntoBlockedPath(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), gitIdentity...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, b, err)
		}
	}
	git("init", "-q")
	writeFixture(t, root, map[string]string{"notes/a.txt": "base\n", "keep.txt": "base\n"})
	git("add", ".")
	git("commit", "-qm", "base")

	ledger := newReadLedger()
	cp := newCheckpointer(root)
	write := writeSpec(root, ledger, cp)
	for _, p := range []string{"notes/a.txt", "keep.txt"} {
		if _, err := invokeSpec(t, write, WriteArgs{Path: p, Content: "agent\n"}); err != nil {
			t.Fatal(err)
		}
	}
	// The developer blocks notes/ after the agent wrote there.
	writeFixture(t, root, map[string]string{".agentignore": "notes/\n"})

	undo := undoSpec(cp)
	preview, err := invokeSpec(t, undo, UndoArgs{})
	if err != nil {
		t.Fatal(err)
	}
	notes := tool.ResourceKey(filepath.Join(root, "notes", "a.txt"))
	if !strings.Contains(preview, fmt.Sprintf("skip %q", notes)) || !strings.Contains(preview, `excluded by .agentignore (rule "notes/")`) {
		t.Fatalf("preview does not refuse the blocked path:\n%s", preview)
	}
	_, token, ok := strings.Cut(preview, "Apply token: ")
	if !ok {
		t.Fatalf("no token in preview:\n%s", preview)
	}
	if _, err := invokeSpec(t, undo, UndoArgs{Apply: token}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "notes", "a.txt")); string(b) != "agent\n" {
		t.Fatalf("undo restored into a blocked path: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "keep.txt")); string(b) != "base\n" {
		t.Fatalf("undo skipped an allowed path: %q", b)
	}
}

func TestPolicyShowAndBrowser(t *testing.T) {
	root := newPolicyFixture(t)
	_, err := invokeSpec(t, showSpec(root), ShowArgs{Path: "secrets/prod.json"})
	wantExcluded(t, "show", err, excludedSecrets)
	if _, err := invokeSpec(t, showSpec(root), ShowArgs{Path: "src/app.json"}); err != nil {
		t.Fatalf("show allowed: %v", err)
	}

	g := guardFor(root)
	prod := filepath.ToSlash(filepath.Join(root, "secrets", "prod.json"))
	for _, u := range []string{
		"file://" + prod,
		"FILE://" + prod,
		"file://localhost" + prod,
		"file://" + strings.Replace(prod, "secrets", "%73ecrets", 1),
		"file://" + filepath.ToSlash(filepath.Join(root, "link", "prod.json")),
		"file://" + filepath.ToSlash(filepath.Join(root, "secrets")) + "/",
	} {
		wantExcluded(t, "checkURL "+u, g.checkURL(u), excludedSecrets)
	}
	for _, u := range []string{"https://example.com/secrets/prod.json", "file://" + filepath.ToSlash(filepath.Join(root, "src", "app.json")), "about:blank"} {
		if err := g.checkURL(u); err != nil {
			t.Fatalf("checkURL %s: %v", u, err)
		}
	}
	// navigate is refused before the browser is touched (a nil browser
	// would panic if it were).
	_, err = dispatchBrowser(context.Background(), g, nil, BrowserArgs{Action: "navigate", URL: "file://" + prod})
	wantExcluded(t, "browser navigate", err, excludedSecrets)
}

// TestPolicyWalkerAgreesWithPolicy checks that the walk-time matcher reaches
// the Policy's Blocked decision for every entry of a tree with nested,
// negated and multi-file rules.
func TestPolicyWalkerAgreesWithPolicy(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		".git/HEAD":     "x\n",
		".agentignore":  "*.pem\n!keep.pem\nlogs/\n",
		".cursorignore": "!b.pem\n/top.txt\n",
		"a.pem":         "x", "b.pem": "x", "keep.pem": "x", "top.txt": "x",
		"sub/top.txt":        "x",
		"sub/.aiignore":      "*.txt\n!sub2/*.txt\n",
		"sub/x.txt":          "x",
		"sub/sub2/y.txt":     "x",
		"sub/sub2/z.pem":     "x",
		"logs/one":           "x",
		"deep/logs/two":      "x",
		"deep/ok.md":         "x",
		"deep/.sembleignore": "ok.md\n",
	})
	g := guardFor(root)
	var walked []string
	if err := walkTree(context.Background(), g, root, func(_, rel string, _ bool) error {
		walked = append(walked, rel)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var want []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.Name() == ".git" {
			return filepath.SkipDir
		}
		if g.policy.Classify(p).Class == codeintel.Blocked {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		want = append(want, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(walked)
	sort.Strings(want)
	if strings.Join(walked, "\n") != strings.Join(want, "\n") {
		t.Fatalf("walker and policy disagree:\nwalked %q\npolicy %q", walked, want)
	}
}

// On a case-insensitive filesystem (the macOS default) another spelling of a
// blocked path opens the same file, so it must be refused too.
func TestPolicyCaseInsensitiveSpellings(t *testing.T) {
	root := newPolicyFixture(t)
	if _, err := os.Stat(filepath.Join(root, "SECRETS", "prod.json")); err != nil {
		t.Skip("case-sensitive filesystem")
	}
	_, err := invokeSpec(t, readSpec(root, newReadLedger()), ReadArgs{Path: "SECRETS/Prod.JSON"})
	wantExcluded(t, "read SECRETS/Prod.JSON", err, excludedSecrets)
	_, err = invokeSpec(t, writeSpec(root, newReadLedger(), newCheckpointer(root)), WriteArgs{Path: "Secrets/new.json", Content: "x"})
	wantExcluded(t, "write Secrets/new.json", err, excludedSecrets)
	_, err = invokeSpec(t, lsSpec(root), LsArgs{Path: "Secrets"})
	wantExcluded(t, "ls Secrets", err, excludedSecrets)
	if got := mustGrep(t, root, true, GrepArgs{Pattern: "needle", Path: "SRC"}); strings.Contains(got, "private") {
		t.Fatalf("grep SRC leaked a blocked file: %q", got)
	}
	if out, err := invokeSpec(t, lsSpec(root), LsArgs{Path: "SRC"}); err != nil || strings.Contains(out, "private") {
		t.Fatalf("ls SRC = %q, %v", out, err)
	}
	if !guardFor(root).resultFilter()(filepath.Join(root, "SRC", "app.json")) || guardFor(root).resultFilter()(filepath.Join(root, "SRC", "private.json")) {
		t.Fatal("rg filter misjudged a differently cased path")
	}
	if err := guardFor(root).checkURL("file://" + filepath.ToSlash(filepath.Join(root, "SeCrEtS", "prod.json"))); err == nil {
		t.Fatal("checkURL allowed a differently cased blocked file")
	}
}

// BenchmarkGuardCheck measures the per-call agent-ignore check every
// read, edit and write pays, on an allowed file six directories deep in a
// repo with an agent-ignore and a .gitignore file at its root.
func BenchmarkGuardCheck(b *testing.B) {
	root := b.TempDir()
	deep := filepath.Join("a", "b", "c", "d", "e", "f", "main.go")
	for rel, content := range map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".cursorignore": "secrets/\n", ".gitignore": "dist/\n", deep: "package f\n"} {
		abs := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	g := guardFor(root)
	abs := filepath.Join(root, deep)
	b.ResetTimer()
	for b.Loop() {
		if err := g.check(abs, abs); err != nil {
			b.Fatal(err)
		}
	}
}
