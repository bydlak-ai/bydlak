package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func releaseFixture(t *testing.T, version string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	data := []byte("#!/bin/sh\necho " + version + "\n")
	if err := tw.WriteHeader(&tar.Header{Name: "bydlak", Mode: 0755, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestUpdatePinnedRelease(t *testing.T) {
	const tag = "v1.2.3"
	asset := fmt.Sprintf("bydlak_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	for _, scenario := range []string{"valid", "missing", "corrupt", "wrong-version", "prerelease", "draft", "unsafe-tag"} {
		t.Run(scenario, func(t *testing.T) {
			version := tag
			if scenario == "wrong-version" {
				version = "v1.2.4"
			}
			archive := releaseFixture(t, version)
			latest := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/releases/latest":
					latest++
					name := tag
					if scenario == "unsafe-tag" {
						name = "../latest"
					}
					_, _ = fmt.Fprintf(w, `{"tag_name":%q,"prerelease":%t,"draft":%t}`, name, scenario == "prerelease", scenario == "draft")
				case "/download/" + tag + "/checksums.txt":
					_, _ = fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(archive), asset)
				case "/download/" + tag + "/" + asset:
					switch scenario {
					case "missing":
						http.NotFound(w, r)
					case "corrupt":
						_, _ = fmt.Fprint(w, "damaged")
					default:
						_, _ = w.Write(archive)
					}
				default:
					t.Errorf("unexpected URL: %s", r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			t.Setenv("BYDLAK_RELEASE_API", server.URL)
			t.Setenv("BYDLAK_RELEASE_BASE", server.URL+"/download")
			t.Setenv("PATH", t.TempDir())
			target := filepath.Join(t.TempDir(), "bydlak")
			if err := os.WriteFile(target, []byte("old"), 0755); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			victim := target + ".victim"
			if err := os.Symlink(victim, target+".new"); err != nil {
				t.Fatal(err)
			}
			err = runUpgrade("update", []string{"--to", target})
			if (err == nil) != (scenario == "valid") {
				t.Fatalf("unexpected result %v", err)
			}
			if latest != 1 {
				t.Errorf("resolved latest %d times", latest)
			}
			if _, err := os.Stat(victim); !os.IsNotExist(err) {
				t.Fatal("wrote through staging symlink")
			}
			if scenario == "valid" {
				if got := versionOf(target); got != tag+"\n" {
					t.Fatal(got)
				}
			} else {
				data, err := os.ReadFile(target)
				after, statErr := os.Stat(target)
				if err != nil || statErr != nil || string(data) != "old" || !os.SameFile(before, after) {
					t.Fatal("failed update changed target")
				}
			}
		})
	}
}

func TestUpdateAlreadyCurrent(t *testing.T) {
	old := releaseVersion
	releaseVersion = "v1.2.3"
	t.Cleanup(func() { releaseVersion = old })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/latest" {
			t.Errorf("current release requested %s", r.URL)
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"tag_name":"v1.2.3"}`)
	}))
	defer server.Close()
	t.Setenv("BYDLAK_RELEASE_API", server.URL)
	t.Setenv("BYDLAK_RELEASE_BASE", server.URL)
	t.Setenv("BYDLAK_EXE", "")
	if err := runUpgrade("update", nil); err != nil {
		t.Fatal(err)
	}
}
