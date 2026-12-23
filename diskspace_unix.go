//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// freeDiskSpace returns the number of free bytes available to the current user
// on the filesystem containing dir (walking up to the nearest existing ancestor).
func freeDiskSpace(dir string) (uint64, error) {
	p := existingAncestor(dir)
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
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
