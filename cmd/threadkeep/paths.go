// Shared path helper for threadkeep's data directory (~/.local/share/threadkeep).
// CONTENT_SAVE_ROOT overrides it so saves can be directed to any folder or
// mounted volume.
package main

import (
	"os"
	"path/filepath"
)

func dataDir(home string) string {
	if v := os.Getenv("CONTENT_SAVE_ROOT"); v != "" {
		return v
	}
	if s := loadUserSettings(home); s.SaveDir != "" {
		return s.SaveDir
	}
	return filepath.Join(home, ".local", "share", "threadkeep")
}
