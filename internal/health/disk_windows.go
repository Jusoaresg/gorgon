package health

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func diskSpace(path string, isDir bool) (total, free uint64, err error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return 0, 0, err
	}
	if !isDir {
		// GetDiskFreeSpaceEx requires a directory. Use the file target's parent.
		target, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return 0, 0, err
		}
		dir = filepath.Dir(target)
	}
	if strings.HasPrefix(dir, `\\`) && !strings.HasSuffix(dir, `\`) {
		// UNC paths require a trailing backslash.
		dir += `\`
	}

	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	if err := windows.GetDiskFreeSpaceEx(name, &free, &total, nil); err != nil {
		return 0, 0, fmt.Errorf("GetDiskFreeSpaceEx failed: %w", err)
	}
	return total, free, nil
}
