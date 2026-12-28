package pi

import (
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

//go:embed all:_bundled/compound-engineering
var compoundEngineering embed.FS

const compoundEngineeringPath = "_bundled/compound-engineering"

func loadBundledSkills() []Skill {
	cache, err := os.UserCacheDir()
	if err == nil {
		var dir string
		dir, err = extractBundledSkills(filepath.Join(cache, "bydlak", "bundled-skills"))
		if err == nil {
			return loadSkillsFromDir(filepath.Join(dir, "skills"), false)
		}
	}
	slog.Warn("bundled Compound Engineering skills unavailable", "err", err)
	return nil
}

func extractBundledSkills(cache string) (string, error) {
	snapshot, err := fs.Sub(compoundEngineering, compoundEngineeringPath)
	if err != nil {
		return "", err
	}
	revision, err := fs.ReadFile(snapshot, "REVISION")
	if err != nil {
		return "", err
	}
	dest := filepath.Join(cache, "compound-engineering-"+strings.TrimSpace(string(revision)))
	if cachedBundleExists(dest) {
		return dest, nil
	}
	modes, err := fs.ReadFile(snapshot, "EXECUTABLES")
	if err != nil {
		return "", err
	}
	executables := map[string]bool{}
	for _, name := range strings.Split(strings.TrimSpace(string(modes)), "\n") {
		executables[name] = true
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(cache, ".compound-engineering-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(staging) }()
	if err := fs.WalkDir(snapshot, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		target := filepath.Join(staging, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.Mkdir(target, 0o700)
		}
		data, err := fs.ReadFile(snapshot, path)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if executables[path] {
			mode = 0o700
		}
		return os.WriteFile(target, data, mode)
	}); err != nil {
		return "", err
	}
	if err := os.Rename(staging, dest); err != nil && !cachedBundleExists(dest) {
		return "", fmt.Errorf("publish bundled skills cache: %w", err)
	}
	return dest, nil
}

func cachedBundleExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}
