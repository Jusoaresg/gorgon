//go:build linux || darwin

package health

import (
	"fmt"
	"syscall"
)

func diskSpace(path string, _ bool) (total, free uint64, err error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, fmt.Errorf("statfs failed: %w", err)
	}

	blockSize := uint64(stat.Bsize)
	return stat.Blocks * blockSize, stat.Bavail * blockSize, nil
}
