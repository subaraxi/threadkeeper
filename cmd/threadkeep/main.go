package main

import (
	"fmt"
	"os"
)

func main() {
	// Double-click / zero-argument launch opens the browser UI directly so
	// everyday users never have to memorize terminal subcommands.
	if len(os.Args) < 2 {
		runBrowse(nil)
		return
	}

	switch os.Args[1] {
	case "-h", "--help", "help":
		usage()
	case "version", "--version":
		fmt.Println("threadkeep", currentVersion())
	case "archive":
		runArchive(os.Args[2:])
	case "cluster":
		runCluster(os.Args[2:])
	case "stats":
		runStats(os.Args[2:])
	case "review":
		runReview(os.Args[2:])
	case "browse":
		runBrowse(os.Args[2:])
	default:
		usage()
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Usage:")
	fmt.Fprintln(os.Stderr, "  threadkeep version")
	fmt.Fprintln(os.Stderr, "  threadkeep archive <url-or-id> [board] [--watch N] [--save FILE] [--category NAME] [--attach FILE] [--no-tree] [--top N]")
	fmt.Fprintln(os.Stderr, "  threadkeep cluster <dir-of-transcripts> --output <dir>")
	fmt.Fprintln(os.Stderr, "  threadkeep review")
	fmt.Fprintln(os.Stderr, "  threadkeep stats                         (also at /stats on the browse server)")
	fmt.Fprintln(os.Stderr, "  threadkeep browse                        (home page: configured boards)")
	fmt.Fprintln(os.Stderr, "  threadkeep browse <thread-or-board-url>  (any thread/board directly)")
}
