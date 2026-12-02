//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func isMountPoint(dir string) (bool, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	clean := filepath.Clean(dir)
	parent := filepath.Dir(clean)
	if parent == clean {
		return true, nil
	}
	pi, err := os.Stat(parent)
	if err != nil {
		return false, err
	}
	a, ok1 := fi.Sys().(*syscall.Stat_t)
	b, ok2 := pi.Sys().(*syscall.Stat_t)
	if !ok1 || !ok2 {
		return false, fmt.Errorf("cannot read device numbers for %s", dir)
	}
	return uint64(a.Dev) != uint64(b.Dev), nil
}
