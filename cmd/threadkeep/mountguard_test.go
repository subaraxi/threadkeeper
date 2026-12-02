package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMountGuardRefusesUnmountedWhenRequired(t *testing.T) {
	mp := filepath.Join(t.TempDir(), "storage")
	if err := os.MkdirAll(mp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONTENT_SAVE_ROOT", mp)
	t.Setenv("CONTENT_REQUIRE_MOUNT", "1")

	if err := storageLockedErr(mp); err == nil {
		t.Fatal("unmounted path should be refused when CONTENT_REQUIRE_MOUNT=1")
	}
	if !storageLocked(filepath.Join(mp, "downloads")) {
		t.Fatal("subdirectory inside unmounted save root should be refused")
	}
	if err := storageLockedErr(t.TempDir()); err != nil {
		t.Fatalf("unrelated path should not be guarded: %v", err)
	}
}

func TestMountGuardAllowsPlainFolderByDefault(t *testing.T) {
	mp := t.TempDir()
	t.Setenv("CONTENT_SAVE_ROOT", mp)
	t.Setenv("CONTENT_REQUIRE_MOUNT", "")

	if err := storageLockedErr(mp); err != nil {
		t.Fatalf("plain folder should be allowed when CONTENT_REQUIRE_MOUNT is unset: %v", err)
	}
}

func TestIsMountPointOnRootAndTempDir(t *testing.T) {
	ok, err := isMountPoint("/")
	if err != nil || !ok {
		t.Fatalf("expected / to be a mountpoint: ok=%v err=%v", ok, err)
	}
	ok, err = isMountPoint(t.TempDir())
	if err != nil || ok {
		t.Fatalf("expected temp dir not to be a mountpoint: ok=%v err=%v", ok, err)
	}
}
