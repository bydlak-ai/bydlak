//go:build !darwin

package codingspec

// trueCase is the identity where filesystems are case-sensitive by default.
func trueCase(abs string) string { return abs }
