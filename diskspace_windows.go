//go:build windows

package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// freeDiskSpace returns the number of free bytes available to the current user
// on the volume containing dir (walking up to the nearest existing ancestor).
func freeDiskSpace(dir string) (uint64, error) {
	p := existingAncestor(dir)
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, err
	}
	var freeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytes, nil, nil); err != nil {
		return 0, err
	}
	return freeBytes, nil
}

func existingAncestor(dir string) string {
	p, err := filepath.Abs(dir)
	if err != nil {
		p = dir
	}
	for {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p
		}
		p = parent
	}
}
