package main

import (
	"os"
	"os/exec"
	"runtime"
)

// openBrowser launches the user's default web browser for interactive
// double-click runs. Silently does nothing if CONTENT_NO_OPEN=1 is set or if
// no desktop opener is installed (for example on a headless server).
func openBrowser(targetURL string) {
	if os.Getenv("CONTENT_NO_OPEN") == "1" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", targetURL)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return
		}
		cmd = exec.Command("xdg-open", targetURL)
	}
	_ = cmd.Start()
}
