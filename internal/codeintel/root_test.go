package codeintel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bydlak-ai/bydlak/internal/settings"
)

// realTemp is a temp dir with symlinks resolved (macOS's /var is /private/var),
// the form IndexRoot returns.
func realTemp(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// gitRepo makes dir/<name> look like a git work tree with a subdirectory.
func gitRepo(t *testing.T, name string) (top, sub string) {
	t.Helper()
	top = filepath.Join(realTemp(t), name)
	sub = filepath.Join(top, "pkg", "inner")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return top, sub
}

func ptr(b bool) *bool { return &b }

func withFolder(cfg settings.CodeIntel, dir string, on bool) settings.CodeIntel {
	cfg.Folders = map[string]bool{settings.FolderKey(dir): on}
	return cfg
}

func TestIndexRoot(t *testing.T) {
	top, sub := gitRepo(t, "repo")
	plain := realTemp(t)
	worktree := filepath.Join(realTemp(t), "wt")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	// A linked worktree or submodule has a .git file, not a directory.
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		dir        string
		cfg        settings.CodeIntel
		wantRoot   string
		wantReason string
	}{
		{"git toplevel", top, settings.CodeIntel{}, top, ""},
		{"git subdirectory roots at toplevel", sub, settings.CodeIntel{}, top, ""},
		{"git worktree file", worktree, settings.CodeIntel{}, worktree, ""},
		{"non-git is off", plain, settings.CodeIntel{}, "", ReasonNotGit},
		{"non-git with all folders", plain, settings.CodeIntel{AllFolders: true}, plain, ""},
		{"non-git with folder switch on", plain, withFolder(settings.CodeIntel{}, plain, true), plain, ""},
		{"non-git all folders but folder off", plain, withFolder(settings.CodeIntel{AllFolders: true}, plain, false), "", ReasonFolderDisabled},
		{"git with folder switch off", sub, withFolder(settings.CodeIntel{}, top, false), "", ReasonFolderDisabled},
		{"global off wins over git", top, settings.CodeIntel{Enabled: ptr(false)}, "", ReasonDisabled},
		{"global off wins over folder on", plain, withFolder(settings.CodeIntel{Enabled: ptr(false)}, plain, true), "", ReasonDisabled},
		{"global on explicitly", top, settings.CodeIntel{Enabled: ptr(true)}, top, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, reason, err := IndexRoot(tc.dir, tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if root != tc.wantRoot || reason != tc.wantReason {
				t.Fatalf("IndexRoot(%s) = %q, %q; want %q, %q", tc.dir, root, reason, tc.wantRoot, tc.wantReason)
			}
		})
	}
}

func TestIndexRootResolvesSymlinks(t *testing.T) {
	top, _ := gitRepo(t, "repo")
	link := filepath.Join(realTemp(t), "link")
	if err := os.Symlink(top, link); err != nil {
		t.Fatal(err)
	}
	root, _, err := IndexRoot(link, settings.CodeIntel{})
	if err != nil || root != top {
		t.Fatalf("IndexRoot(symlink) = %q, %v; want %q", root, err, top)
	}
}

func TestIndexRootMissingDir(t *testing.T) {
	if _, _, err := IndexRoot(filepath.Join(t.TempDir(), "nope"), settings.CodeIntel{}); err == nil {
		t.Fatal("want an error for a missing directory")
	}
}

func TestCacheDir(t *testing.T) {
	dir, err := CacheDir("/work/repo")
	if err != nil {
		t.Skip("no user cache dir:", err)
	}
	key := RootKey("/work/repo")
	if len(key) != 16 || filepath.Base(dir) != key || !strings.HasSuffix(filepath.Dir(dir), filepath.Join("bydlak", "index")) {
		t.Fatalf("CacheDir = %s (key %s)", dir, key)
	}
	if RootKey("/work/repo/") != key || RootKey("/work/other") == key {
		t.Fatal("RootKey must depend on the cleaned path only")
	}
}
