package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const bydlakModule = "github.com/bydlak-ai/bydlak"

// update always uses the latest stable release. upgrade additionally supports
// building the current checkout or installing an operator-supplied binary.
func runUpgrade(command string, args []string) error {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var target, from string
	fs.StringVar(&target, "to", "", "")
	if command == "upgrade" {
		fs.StringVar(&from, "from", "", "")
	}
	if err := fs.Parse(normalizeLongFlags(args)); err != nil {
		return fmt.Errorf("%s: %w", command, err)
	}
	if len(fs.Args()) > 0 {
		return fmt.Errorf("%s: unexpected argument %q", command, fs.Args()[0])
	}

	if target == "" {
		target = os.Getenv("BYDLAK_EXE")
	}
	if target == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("upgrade: cannot resolve own executable: %w", err)
		}
		target = exe
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return fmt.Errorf("upgrade: target %s: %w", target, err)
	}

	target, err = filepath.Abs(resolved)
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("target %s is not a regular file", target)
	}

	if command == "update" {
		return upgradeFromRelease(target)
	}
	if from != "" {
		return upgradeFromBinary(from, target)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	if root := findSourceRoot(cwd); root != "" {
		return upgradeFromSource(root, target)
	}
	return upgradeFromRelease(target)
}

// findSourceRoot walks up from dir looking for the bydlak checkout: the first
// go.mod whose module line names bydlakModule. Returns "" when dir is not
// inside one (release mode).
func findSourceRoot(dir string) string {
	for {
		if mod, err := os.Open(filepath.Join(dir, "go.mod")); err == nil {
			s := bufio.NewScanner(mod)
			for s.Scan() {
				line := strings.TrimSpace(s.Text())
				if module, ok := strings.CutPrefix(line, "module "); ok {
					_ = mod.Close()
					if strings.TrimSpace(module) == bydlakModule {
						return dir
					}
					return "" // inside some other module: not our checkout
				}
			}
			_ = mod.Close()
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// upgradeFromSource builds the checkout at root and atomically installs the
// result at target. Tool schemas are regenerated first, same as the dev loop,
// so a self-edit that touched tool specs ships complete.
func upgradeFromSource(root, target string) error {
	fmt.Printf("bydlak upgrade: source mode — building %s\n", root)
	if err := runIn(root, "go", "generate", "./internal/tool/coding"); err != nil {
		return fmt.Errorf("upgrade: generate: %w", err)
	}
	dir, err := os.MkdirTemp(filepath.Dir(target), ".bydlak-upgrade-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	staged := filepath.Join(dir, "bydlak")
	if err := runIn(root, "go", "build", "-o", staged, "./cmd/bydlak"); err != nil {
		return fmt.Errorf("upgrade: build failed, %s untouched: %w", target, err)
	}
	if err := os.Rename(staged, target); err != nil {
		return fmt.Errorf("upgrade: install: %w", err)
	}
	reportSwap(target)
	return nil
}

var stableTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func upgradeFromRelease(target string) error {
	tag, notes, err := releaseNotes("")
	if err != nil {
		return fmt.Errorf("resolve stable release: %w", err)
	}
	exe, err := os.Executable()
	if err == nil && releaseVersion == tag {
		self, serr := os.Stat(exe)
		dest, derr := os.Stat(target)
		if serr == nil && derr == nil && os.SameFile(self, dest) {
			fmt.Printf("bydlak update: already current (%s)\n", tag)
			return nil
		}
	}
	base := os.Getenv("BYDLAK_RELEASE_BASE")
	if base == "" {
		base = "https://" + bydlakModule + "/releases/download"
	}
	if err := downloadRelease(target, strings.TrimRight(base, "/")+"/"+tag, tag); err != nil {
		return fmt.Errorf("update %s: %w", tag, err)
	}
	reportSwap(target)
	if notes != "" {
		fmt.Printf("\nbydlak %s — what changed:\n\n%s\n", tag, notes)
	}
	return nil
}

// releaseNotes fetches a release's tag and body from GitHub. version "" asks
// for the latest release; a "vX.Y.Z" asks for that exact tag. No token is
// needed for a public repo. The notes are what the release workflow generates
// with --generate-notes, so this is the canonical "what changed".
func releaseNotes(version string) (tag, body string, err error) {
	path := "releases/latest"
	if version != "" {
		path = "releases/tags/" + url.PathEscape(version)
	}
	api := os.Getenv("BYDLAK_RELEASE_API")
	if api == "" {
		api = "https://api.github.com/repos/" + strings.TrimPrefix(bydlakModule, "github.com/")
	}
	url := strings.TrimRight(api, "/") + "/" + path
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	var rel struct {
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		TagName    string `json:"tag_name"`
		Body       string `json:"body"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", "", err
	}
	if version == "" && (rel.Draft || rel.Prerelease || !stableTag.MatchString(rel.TagName)) {
		return "", "", fmt.Errorf("not a published stable release: %q", rel.TagName)
	}
	return rel.TagName, strings.TrimSpace(rel.Body), nil
}

// runChangelog is `bydlak changelog [version]`: print a release's notes without
// upgrading — the latest release by default, or a specific tag. This is how
// the agent answers "what changed?": the notes live in the GitHub release, not
// in the binary, so a built bydlak has no changelog to read locally.
func runChangelog(args []string) error {
	version := ""
	switch len(args) {
	case 0:
	case 1:
		version = args[0]
	default:
		return fmt.Errorf("changelog: takes at most one version")
	}
	tag, body, err := releaseNotes(version)
	if err != nil {
		return fmt.Errorf("changelog: %w", err)
	}
	if tag == "" {
		tag = version
	}
	if body == "" {
		body = "(no notes published for this release)"
	}
	fmt.Printf("bydlak %s\n\n%s\n", tag, body)
	return nil
}

func downloadRelease(target, base, tag string) error {
	asset := fmt.Sprintf("bydlak_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	client := &http.Client{Timeout: 5 * time.Minute}

	sums, err := fetchBytes(client, base+"/checksums.txt")
	if err != nil {
		return err
	}
	wantSum := ""
	for line := range strings.Lines(string(sums)) {
		if f := strings.Fields(line); len(f) == 2 && f[1] == asset {
			if wantSum != "" {
				return fmt.Errorf("duplicate checksum for %s", asset)
			}
			wantSum = f[0]
		}
	}
	if wantSum == "" {
		return fmt.Errorf("no %s in release checksums", asset)
	}

	tarball, err := fetchBytes(client, base+"/"+asset)
	if err != nil {
		return err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(tarball)); got != wantSum {
		return fmt.Errorf("%s checksum mismatch: got %s, want %s", asset, got, wantSum)
	}

	bin, err := extractBinary(tarball, "bydlak")
	if err != nil {
		return fmt.Errorf("%s: %w", asset, err)
	}
	return installBinary(bin, target, tag)
}

func installBinary(bin []byte, target, expectedVersion string) error {
	if cur, err := os.ReadFile(target); err == nil && bytes.Equal(cur, bin) && (expectedVersion == "" || strings.TrimSpace(versionOf(target)) == expectedVersion) {
		return nil
	}
	dir, err := os.MkdirTemp(filepath.Dir(target), ".bydlak-upgrade-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	staged := filepath.Join(dir, "bydlak")
	if err := os.WriteFile(staged, bin, 0o755); err != nil {
		return err
	}
	// Preflight: a binary that cannot even print its version (truncated,
	// wrong arch, not bydlak) must never be renamed over the one serving.
	if v := strings.TrimSpace(versionOf(staged)); v == "" || (expectedVersion != "" && v != expectedVersion) {
		return fmt.Errorf("staged binary failed version check")
	}
	if err := os.Rename(staged, target); err != nil {
		return err
	}
	return nil
}

// upgradeFromBinary installs a binary the operator supplies instead of the
// latest release — the "someone shipped me a build" path. The source is a
// local file or an http(s) URL; a .tar.gz is unpacked (its bydlak entry), and
// anything else is taken as the raw binary. The preflight in installBinary is
// the guard against a wrong-arch or non-bydlak file being swapped in.
func upgradeFromBinary(src, target string) error {
	before := buildVersion()
	fmt.Printf("bydlak upgrade: installing binary from %s\n", src)
	bin, err := readBinarySource(src)
	if err != nil {
		return fmt.Errorf("upgrade: read %s: %w", src, err)
	}
	if len(bin) >= 2 && bin[0] == 0x1f && bin[1] == 0x8b { // gzip magic
		bin, err = extractBinary(bin, "bydlak")
		if err != nil {
			return fmt.Errorf("upgrade: %s: %w", src, err)
		}
	}
	if err := installBinary(bin, target, ""); err != nil {
		return fmt.Errorf("upgrade: install from %s: %w", src, err)
	}
	after := strings.TrimSpace(versionOf(target))
	if after != "" && after == before {
		fmt.Printf("bydlak upgrade: already running this build (%s)\n", after)
		return nil
	}
	if after != "" {
		fmt.Printf("bydlak upgrade: %s → %s\n", before, after)
	}
	reportSwap(target)
	return nil
}

// readBinarySource reads --from: an http(s) URL is downloaded, anything else
// is a local path.
func readBinarySource(src string) ([]byte, error) {
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		return fetchBytes(&http.Client{Timeout: 5 * time.Minute}, src)
	}
	return os.ReadFile(src)
}

// fetchBytes GETs url fully, following GitHub's release-asset redirects.
func fetchBytes(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return readBounded(resp.Body)
}

func readBounded(r io.Reader) ([]byte, error) {
	const limit = 256 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if len(data) > limit {
		return nil, fmt.Errorf("release asset exceeds %d bytes", limit)
	}
	return data, err
}

// extractBinary returns the named file's bytes from a gzipped tarball.
func extractBinary(tarball []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(tarball))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("no %q in archive: %w", name, err)
		}
		if filepath.Base(hdr.Name) == name && hdr.Typeflag == tar.TypeReg {
			return readBounded(tr)
		}
	}
}

// versionOf asks a binary for its version; "" when it cannot say.
func versionOf(bin string) string {
	out, err := exec.Command(bin, "--version").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// reportSwap tells the operator what happens next. When run inside a serving
// bydlak (BYDLAK_EXE set), the swap is automatic; from a bare terminal with no
// server running, the next launch simply uses the new binary.
func reportSwap(target string) {
	fmt.Printf("bydlak upgrade: %s replaced\n", target)
	if os.Getenv("BYDLAK_EXE") != "" {
		fmt.Println("bydlak upgrade: the running server will re-exec the new binary at its next idle moment — no restart needed")
	}
}

// runIn streams a command's output through, in dir when non-empty.
func runIn(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
