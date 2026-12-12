// Command pack compresses a built bydlak-engine into the blob directory that
// internal/codeintel embeds under the codeintel build tag. It is a build tool
// (scripts/build-engine.sh), so CI needs no zstd CLI.
//
//	go run ./internal/codeintel/cmd/pack -bin <engine> -out <dir> -version <v> -target <goos/goarch>
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/klauspost/compress/zstd"
)

func main() {
	bin := flag.String("bin", "", "built engine executable")
	out := flag.String("out", "", "blob directory to write")
	version := flag.String("version", "", "engine version")
	target := flag.String("target", "", "GOOS/GOARCH the engine runs on")
	flag.Parse()
	if *bin == "" || *out == "" || *version == "" || *target == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := pack(*bin, *out, *version, *target); err != nil {
		fmt.Fprintln(os.Stderr, "pack:", err)
		os.Exit(1)
	}
}

func pack(bin, out, version, target string) error {
	raw, err := os.ReadFile(bin)
	if err != nil {
		return err
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
	if err != nil {
		return err
	}
	zst := enc.EncodeAll(raw, nil)
	sum := sha256.Sum256(raw)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	files := map[string][]byte{
		"bydlak-engine.zst":    zst,
		"bydlak-engine.sha256": []byte(hex.EncodeToString(sum[:]) + "\n"),
		"version":              []byte(version + "\n"),
		"target":               []byte(target + "\n"),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(out, name), data, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("pack: %s %s %d -> %d bytes, sha256 %s\n", target, version, len(raw), len(zst), hex.EncodeToString(sum[:8]))
	return nil
}
