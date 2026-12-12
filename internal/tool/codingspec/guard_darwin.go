package codingspec

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// trueCase returns the canonical path abs with its existing prefix spelled
// as the filesystem stores it. macOS volumes are usually case-insensitive,
// so "SECRETS/prod.json" opens secrets/prod.json, yet ignore rules match
// case-sensitively: without this a different spelling would slip past an
// agent-ignore rule. It asks the kernel (fcntl F_GETPATH) for the path of
// the longest existing prefix and appends the missing tail unchanged. On any
// failure it returns abs.
func trueCase(abs string) string {
	tail := ""
	for cur := abs; ; {
		// O_NONBLOCK keeps a FIFO from blocking the open; nothing is read.
		fd, err := syscall.Open(cur, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err == nil {
			var buf [1024]byte // MAXPATHLEN
			_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
			_ = syscall.Close(fd)
			if errno != 0 {
				return abs
			}
			n := bytes.IndexByte(buf[:], 0)
			if n <= 0 {
				return abs
			}
			return filepath.Join(string(buf[:n]), tail)
		}
		if !os.IsNotExist(err) && err != syscall.ENOTDIR {
			return abs
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}
