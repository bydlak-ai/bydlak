//go:build codeintel

package codeintel

import (
	_ "embed"
	"strings"
)

// The blob directory is gitignored. scripts/build-engine.sh (or `make engine`)
// fills it for one GOOS/GOARCH; a tagged build without it fails to compile.

//go:embed blob/bydlak-engine.zst
var blobZst []byte

//go:embed blob/bydlak-engine.sha256
var blobSHA256 string

//go:embed blob/version
var blobVersion string

//go:embed blob/target
var blobTarget string

func embedded() (Blob, bool) {
	return Blob{
		Zst:     blobZst,
		SHA256:  strings.TrimSpace(blobSHA256),
		Version: strings.TrimSpace(blobVersion),
		Target:  strings.TrimSpace(blobTarget),
	}, true
}
