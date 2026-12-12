package codeintel

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const conformanceDir = "../../testdata/ignore-conformance"

// materializeConformance copies the fixture tree into a temp dir, turning
// each leading "dot_" in a path component into "." (see the fixture README),
// and returns the copy's root.
func materializeConformance(t *testing.T) string {
	t.Helper()
	src := filepath.Join(conformanceDir, "tree")
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for i, part := range parts {
			if rest, ok := strings.CutPrefix(part, "dot_"); ok {
				parts[i] = "." + rest
			}
		}
		out := filepath.Join(dst, filepath.FromSlash(strings.Join(parts, "/")))
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConformanceFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(conformanceDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected struct {
		Paths map[string]string `json:"paths"`
	}
	if err := json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	root := materializeConformance(t)

	// expected.json must list every materialized path and nothing else.
	var onDisk []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			rel += "/"
		}
		onDisk = append(onDisk, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for p := range expected.Paths {
		listed = append(listed, p)
	}
	sort.Strings(onDisk)
	sort.Strings(listed)
	if strings.Join(onDisk, "\n") != strings.Join(listed, "\n") {
		t.Fatalf("expected.json does not list exactly the fixture paths:\non disk:\n%s\nlisted:\n%s",
			strings.Join(onDisk, "\n"), strings.Join(listed, "\n"))
	}

	pol := NewPolicy(root)
	for rel, want := range expected.Paths {
		abs := filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(rel, "/")))
		got := pol.Classify(abs)
		if got.Class.String() != want {
			t.Errorf("Classify(%s) = %s (%+v), want %s", rel, got.Class, got, want)
		}
		// A walker passing the known entry type must agree.
		if e := pol.ClassifyEntry(abs, strings.HasSuffix(rel, "/")); e.Class != got.Class {
			t.Errorf("ClassifyEntry(%s) = %s, Classify = %s", rel, e.Class, got.Class)
		}
	}
}

// TestClassifyBlockedAgreesWithClassify checks the guard's fast path against
// the full classification for every path in the conformance fixture: the
// same Blocked-ness, and for Blocked paths the same deciding rule.
func TestClassifyBlockedAgreesWithClassify(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(conformanceDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected struct {
		Paths map[string]string `json:"paths"`
	}
	if err := json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	root := materializeConformance(t)
	// Separate policies, so the fast path also fills its own cache.
	pol, fastPol := NewPolicy(root), NewPolicy(root)
	blocked := 0
	for rel := range expected.Paths {
		abs := canonical(filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(rel, "/"))))
		info, err := os.Stat(abs)
		full := pol.Classify(abs)
		fast := fastPol.ClassifyBlocked(abs, err == nil && info.IsDir())
		if (full.Class == Blocked) != (fast.Class == Blocked) {
			t.Errorf("%s: ClassifyBlocked = %+v, Classify = %+v", rel, fast, full)
			continue
		}
		if full.Class == Blocked {
			blocked++
			if fast != full {
				t.Errorf("%s: ClassifyBlocked = %+v, Classify = %+v", rel, fast, full)
			}
		} else if fast != (Decision{Class: Allowed}) {
			t.Errorf("%s: ClassifyBlocked = %+v, want Allowed", rel, fast)
		}
	}
	if blocked == 0 {
		t.Fatal("the fixture has no blocked path")
	}
}

func TestGitignoreOnlyIsIndexOnly(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".gitignore":    "dist/\nboth.js\n",
		".cursorignore": "both.js\n",
		"dist/app.js":   "",
		"both.js":       "",
	})
	pol := NewPolicy(root)
	d := pol.Classify(filepath.Join(root, "dist/app.js"))
	if d.Class != IndexOnly {
		t.Fatalf("dist/app.js = %+v, want index_only", d)
	}
	if d.Source() != ".gitignore" || d.Rule != "dist/" || d.Matched != filepath.Join(pol.Root(), "dist") {
		t.Fatalf("dist/app.js decision = %+v", d)
	}
	if d := pol.Classify(filepath.Join(root, "both.js")); d.Class != Blocked || d.Source() != ".cursorignore" {
		t.Fatalf("both.js = %+v, want blocked by .cursorignore", d)
	}
}

func TestIndexOnlyFiles(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".bydlakindexignore":        "generated/\n",
		"sub/.cursorindexingignore": "*.snap\n",
		"generated/api.go":          "",
		"sub/deep/view.snap":        "",
		"view.snap":                 "",
	})
	pol := NewPolicy(root)
	cases := map[string]struct {
		class  Class
		source string
	}{
		"generated/api.go":   {IndexOnly, ".bydlakindexignore"},
		"sub/deep/view.snap": {IndexOnly, ".cursorindexingignore"},
		"view.snap":          {Allowed, ""}, // sub's rules do not reach above sub/
	}
	for rel, want := range cases {
		d := pol.Classify(filepath.Join(root, rel))
		if d.Class != want.class || d.Source() != want.source {
			t.Errorf("%s = %+v, want %s from %q", rel, d, want.class, want.source)
		}
	}
}

func TestDefaultSecretFiles(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".gitignore":              "!.env.local\n", // cannot re-include a default
		".env.local":              "",
		"keys/id_rsa":             "",
		"infra/terraform.tfstate": "",
		"infra/prod.tfvars":       "",
		"home/.aws/credentials":   "",
		"infra/main.tf":           "",
		"keys/id_rsa.pub":         "",
	})
	pol := NewPolicy(root)
	for _, rel := range []string{".env.local", "keys/id_rsa", "infra/terraform.tfstate", "infra/prod.tfvars", "home/.aws/credentials"} {
		d := pol.Classify(filepath.Join(root, rel))
		if d.Class != IndexOnly || !d.Default || d.File != "" || d.Source() != "default secret-file rules" {
			t.Errorf("%s = %+v, want index_only by default", rel, d)
		}
	}
	for _, rel := range []string{"infra/main.tf", "keys/id_rsa.pub"} {
		if d := pol.Classify(filepath.Join(root, rel)); d.Class != Allowed {
			t.Errorf("%s = %+v, want allowed", rel, d)
		}
	}
	// A path that does not exist yet (a write target) is still classified.
	if d := pol.Classify(filepath.Join(root, "new/.env")); d.Class != IndexOnly {
		t.Errorf("new/.env = %+v, want index_only", d)
	}
}

func TestOutsideWorkspaceUsesOwnGitRoot(t *testing.T) {
	base := t.TempDir()
	writeFiles(t, base, map[string]string{
		".agentignore":            "*.secret\n", // above the other repo's root: ignored
		"ws/.agentignore":         "*.txt\n",    // the workspace's rules do not reach other/
		"other/.git/HEAD":         "",
		"other/.cursorignore":     "private/\n",
		"other/a/b/.geminiignore": "local.md\n",
		"other/private/x.go":      "",
		"other/a/b/local.md":      "",
		"other/a/b/notes.txt":     "",
		"other/a/b/c.secret":      "",
		"norepo/d/.aiignore":      "*.md\n",
		"norepo/.aiignore":        "*.go\n",
		"norepo/d/readme.md":      "",
		"norepo/d/main.go":        "",
	})
	pol := NewPolicy(filepath.Join(base, "ws"))
	cases := map[string]struct {
		class  Class
		source string
	}{
		"other/private/x.go":  {Blocked, ".cursorignore"},
		"other/a/b/local.md":  {Blocked, ".geminiignore"},
		"other/a/b/notes.txt": {Allowed, ""},
		"other/a/b/c.secret":  {Allowed, ""},
		// Outside any repo only the path's own directory applies.
		"norepo/d/readme.md": {Blocked, ".aiignore"},
		"norepo/d/main.go":   {Allowed, ""},
	}
	for rel, want := range cases {
		d := pol.Classify(filepath.Join(base, rel))
		if d.Class != want.class || d.Source() != want.source {
			t.Errorf("%s = %+v, want %s from %q", rel, d, want.class, want.source)
		}
	}
	if d := pol.Classify(filepath.Join(base, "ws/a.txt")); d.Class != Blocked {
		t.Errorf("ws/a.txt = %+v, want blocked", d)
	}
}

func TestSubdirectoryWorkspaceHonoursRepoRootRules(t *testing.T) {
	base := t.TempDir()
	writeFiles(t, base, map[string]string{
		".git/HEAD":        "",
		".agentignore":     "sub/secret/\n",
		".cursorignore":    "*.key\n",
		"sub/secret/k.txt": "",
		"sub/a.key":        "",
		"sub/ok.txt":       "",
	})
	pol := NewPolicy(filepath.Join(base, "sub"))
	cases := map[string]struct {
		class  Class
		source string
	}{
		"sub/secret/k.txt": {Blocked, ".agentignore"},
		"sub/a.key":        {Blocked, ".cursorignore"},
		"sub/ok.txt":       {Allowed, ""},
	}
	for rel, want := range cases {
		d := pol.Classify(filepath.Join(base, rel))
		if d.Class != want.class || d.Source() != want.source {
			t.Errorf("%s = %+v, want %s from %q", rel, d, want.class, want.source)
		}
		abs := canonical(filepath.Join(base, rel))
		if b := pol.ClassifyBlocked(abs, false); (b.Class == Blocked) != (want.class == Blocked) {
			t.Errorf("ClassifyBlocked(%s) = %+v, want %s", rel, b, want.class)
		}
	}
}

func TestEditingIgnoreFileReclassifies(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"notes.md": "", "sub/plan.md": ""})
	pol := NewPolicy(root)
	path := filepath.Join(root, "sub/plan.md")
	if d := pol.Classify(path); d.Class != Allowed {
		t.Fatalf("before = %+v", d)
	}

	// Creating an ignore file is picked up on the next check.
	ignore := filepath.Join(root, ".agentignore")
	writeFiles(t, root, map[string]string{".agentignore": "plan.md\n"})
	if d := pol.Classify(path); d.Class != Blocked || d.File != filepath.Join(pol.Root(), ".agentignore") {
		t.Fatalf("after create = %+v", d)
	}

	// Editing it is too, even when the size is unchanged.
	writeFiles(t, root, map[string]string{".agentignore": "note.md\n"})
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(ignore, later, later); err != nil {
		t.Fatal(err)
	}
	if d := pol.Classify(path); d.Class != Allowed {
		t.Fatalf("after edit = %+v", d)
	}

	// And so is deleting it.
	writeFiles(t, root, map[string]string{".agentignore": "*.md\n"})
	if d := pol.Classify(path); d.Class != Blocked {
		t.Fatalf("after second edit = %+v", d)
	}
	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	if d := pol.Classify(path); d.Class != Allowed {
		t.Fatalf("after delete = %+v", d)
	}
}

func TestFileInsideBlockedDirectory(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".sembleignore":     "vault/\n!vault/open.txt\n",
		"vault/deep/key.go": "",
		"vault/open.txt":    "",
		"sub/.gitignore":    "!x\n",
	})
	pol := NewPolicy(root)
	for _, rel := range []string{"vault", "vault/deep/key.go", "vault/open.txt", "vault/missing.txt"} {
		d := pol.Classify(filepath.Join(root, rel))
		if d.Class != Blocked {
			t.Errorf("%s = %+v, want blocked", rel, d)
			continue
		}
		if d.Source() != ".sembleignore" || d.Rule != "vault/" || d.Matched != filepath.Join(pol.Root(), "vault") {
			t.Errorf("%s decision = %+v", rel, d)
		}
	}
}

func TestSymlinkAndRelativeRoutesAgree(t *testing.T) {
	base := t.TempDir()
	writeFiles(t, base, map[string]string{
		"ws/.agentignore": "secret/\n",
		"ws/secret/a.txt": "",
		"ws/open/b.txt":   "",
	})
	ws := filepath.Join(base, "ws")
	if err := os.Symlink(filepath.Join(ws, "secret"), filepath.Join(ws, "open", "link")); err != nil {
		t.Fatal(err)
	}
	pol := NewPolicy(ws)
	routes := []string{
		filepath.Join(ws, "secret/a.txt"),
		filepath.Join(ws, "open/../secret/a.txt"),
		filepath.Join(ws, "open/link/a.txt"),
	}
	for _, p := range routes {
		if d := pol.Classify(p); d.Class != Blocked {
			t.Errorf("Classify(%s) = %+v, want blocked", p, d)
		}
	}
	t.Chdir(filepath.Join(ws, "open"))
	if d := pol.Classify("../secret/a.txt"); d.Class != Blocked {
		t.Errorf("relative route = %+v, want blocked", d)
	}
	if d := pol.Classify("b.txt"); d.Class != Allowed {
		t.Errorf("b.txt = %+v, want allowed", d)
	}
	// The workspace root itself is never excluded.
	if d := pol.Classify(ws); d.Class != Allowed {
		t.Errorf("root = %+v", d)
	}
}

func TestClassString(t *testing.T) {
	for c, want := range map[Class]string{Allowed: "allowed", IndexOnly: "index_only", Blocked: "blocked", Class(9): "unknown"} {
		if c.String() != want {
			t.Errorf("%d.String() = %q, want %q", c, c.String(), want)
		}
	}
}
