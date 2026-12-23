//go:build unix

package animation

import (
	"os"
	"syscall"
)

// openRegularFileNonBlocking opens path with O_NONBLOCK in a single syscall
// and stats the resulting FD so named pipes (FIFOs) never block and there is
// no Stat-to-Open TOCTOU window.
func openRegularFileNonBlocking(path string) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}
