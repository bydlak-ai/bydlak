//go:build !codeintel

package codeintel

// embedded reports no engine: this build was made without the codeintel tag.
func embedded() (Blob, bool) { return Blob{}, false }
