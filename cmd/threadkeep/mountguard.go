// Generic storage-mount safety check.
//
// When CONTENT_REQUIRE_MOUNT=1 is set and CONTENT_SAVE_ROOT points at a
// separate filesystem mountpoint (for example an external drive, NAS share, or
// encrypted volume), refuse writes while that filesystem is unmounted so files
// never land unexpectedly on the underlying root disk.
//
// When CONTENT_REQUIRE_MOUNT is unset (the default), ordinary local folders
// work without any mount requirement.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func requiredMountRoot() string {
	if os.Getenv("CONTENT_REQUIRE_MOUNT") != "1" {
		return ""
	}
	root := strings.TrimSpace(os.Getenv("CONTENT_SAVE_ROOT"))
	if root == "" {
		return ""
	}
	return filepath.Clean(root)
}

func storageLockedErr(dir string) error {
	mp := requiredMountRoot()
	if mp == "" {
		return nil
	}
	clean := filepath.Clean(dir)
	if clean != mp && !strings.HasPrefix(clean, mp+string(filepath.Separator)) {
		return nil
	}
	mounted, err := isMountPoint(mp)
	if err != nil {
		return fmt.Errorf("storage path %s is unavailable (%v); mount it before saving", mp, err)
	}
	if !mounted {
		return fmt.Errorf("storage path %s is not mounted; mount it before saving", mp)
	}
	return nil
}

func storageLocked(dir string) bool { return storageLockedErr(dir) != nil }
