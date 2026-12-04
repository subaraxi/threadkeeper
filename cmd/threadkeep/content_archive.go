// content archive: CLI orchestration, ported from thread_archiver's main.go.
// content-ext's own convenience over the original -- always saving into
// collection's drop-zone (no --collection flag needed) -- is kept as the default,
// with thread_archiver's full flag set (--watch, --save, --top, --no-tree)
// restored on top of it, plus two new ones: --category (put the thread
// under a named top-level collection folder instead of just its board's safe
// word) and --attach (drop a local file into that same folder alongside
// the fetched thread).
package main

import (
	"bufio"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type ArchiveArgs struct {
	Source   string
	Board    string
	Watch    int
	HasWatch bool
	Save     string
	Category string
	Attach   string
	NoTree   bool
	Top      int
}

var errArchiveUsage = errors.New("usage")

func archiveUsage() {
	fmt.Fprintln(os.Stderr, "Usage: content archive <url-or-id> [board] [--watch N] [--save FILE] [--category NAME] [--attach FILE] [--no-tree] [--top N]")
}

func parseArchiveArgs(argv []string) (ArchiveArgs, error) {
	a := ArchiveArgs{Board: "adv", Top: 5}
	pos := 0
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--no-tree":
			a.NoTree = true
		case arg == "--watch":
			i++
			if i >= len(argv) {
				return a, errArchiveUsage
			}
			// n <= 0 makes time.Sleep return immediately every loop -- a
			// busy-loop hammering a.4cdn.org with no back-off.
			n, err := strconv.Atoi(argv[i])
			if err != nil || n <= 0 {
				return a, errArchiveUsage
			}
			a.Watch, a.HasWatch = n, true
		case arg == "--save":
			i++
			if i >= len(argv) {
				return a, errArchiveUsage
			}
			a.Save = argv[i]
		case arg == "--category":
			i++
			if i >= len(argv) {
				return a, errArchiveUsage
			}
			a.Category = argv[i]
		case arg == "--attach":
			i++
			if i >= len(argv) {
				return a, errArchiveUsage
			}
			a.Attach = argv[i]
		case arg == "--top":
			i++
			if i >= len(argv) {
				return a, errArchiveUsage
			}
			n, err := strconv.Atoi(argv[i])
			if err != nil || n < 0 {
				return a, errArchiveUsage
			}
			a.Top = n
		case len(arg) > 0 && arg[0] != '-':
			if pos == 0 {
				a.Source, pos = arg, pos+1
			} else if pos == 1 {
				a.Board, pos = arg, pos+1
			}
		}
	}
	if a.Source == "" {
		return a, errArchiveUsage
	}
	return a, nil
}

func runArchive(argv []string) {
	args, err := parseArchiveArgs(argv)
	if err != nil {
		archiveUsage()
		os.Exit(1)
	}

	ref, err := parseThreadURL(args.Source, args.Board)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: refuseNSFWRedirect}

	if args.HasWatch {
		runWatch(client, out, ref, args.Watch, args, home)
		return
	}

	body, err := fetchThread(client, ref)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	posts, err := extractPosts(body)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	if len(posts) == 0 {
		fmt.Fprintln(os.Stderr, "error: no posts found")
		os.Exit(1)
	}

	tree := buildTree(posts)
	printArchiveView(out, ref.Board, posts, tree, args)
	saveErr := saveArchive(client, out, ref, posts, tree, args, home)
	out.Flush()
	if saveErr != nil {
		os.Exit(1)
	}
}

// printArchiveView renders the header/top-posts/tree section to out --
// terminal display only, no filesystem writes.
func printArchiveView(out *bufio.Writer, board string, posts []Post, tree *Tree, args ArchiveArgs) {
	printHeader(out, board, posts[0], len(posts))
	out.Flush()
	printTopPosts(out, posts, tree, args.Top)
	out.Flush()
	if !args.NoTree {
		printTree(out, posts, tree)
		out.Flush()
	}
}

// saveArchive performs every requested save -- collection's drop-zone (always,
// content-ext's own convenience over thread_archiver requiring --collection),
// --attach alongside it, and --save FILE as an extra arbitrary-path export
// -- printing a status line per save to out. Returns the first error
// encountered, if any, so the caller can reflect a save failure in the
// process exit code.
func saveArchive(client *http.Client, out *bufio.Writer, ref ThreadRef, posts []Post, tree *Tree, args ArchiveArgs, home string) error {
	var saveErr error

	path, err := saveOutput(client, ref, posts, tree, home, args.Category)
	if err != nil {
		fmt.Fprintf(out, RED+"\n  collection: %v\n"+RST, err)
		saveErr = err
	} else {
		fmt.Fprintf(out, DIM+"\n  collection: saved → %s\n"+RST, path)
		if args.Attach != "" {
			attachPath, err := saveAttach(args.Attach, filepath.Dir(path), posts[0].No)
			if err != nil {
				fmt.Fprintf(out, RED+"  attach: %v\n"+RST, err)
				saveErr = err
			} else {
				fmt.Fprintf(out, DIM+"  attach: saved → %s\n"+RST, attachPath)
			}
		}
	}

	if args.Save != "" {
		if err := saveMarkdown(args.Save, ref.Board, posts, tree, nil); err != nil {
			fmt.Fprintf(out, RED+"  save error: %v\n"+RST, err)
			saveErr = err
		} else {
			fmt.Fprintf(out, DIM+"  saved → %s\n"+RST, args.Save)
		}
	}
	out.Flush()
	return saveErr
}

func runWatch(client *http.Client, out *bufio.Writer, ref ThreadRef, interval int, args ArchiveArgs, home string) {
	fmt.Fprintf(out, DIM+"  watching /%s/ #%s — polling every %ds  (Ctrl+C to stop)\n\n"+RST, ref.Board, ref.ID, interval)
	out.Flush()

	seen := make(map[uint64]bool)
	first := true

	for {
		body, err := fetchThread(client, ref)
		var posts []Post
		if err == nil {
			posts, err = extractPosts(body)
		}
		if err != nil {
			fmt.Fprintf(out, RED+"  error: %v\n"+RST, err)
			out.Flush()
			time.Sleep(time.Duration(interval*2) * time.Second)
			continue
		}

		var newPosts []Post
		for _, p := range posts {
			if !seen[p.No] {
				newPosts = append(newPosts, p)
			}
		}

		if len(newPosts) > 0 {
			tree := buildTree(posts)
			if first {
				printArchiveView(out, ref.Board, posts, tree, args)
				first = false
			} else {
				opNo := posts[0].No
				fmt.Fprint(out, "\n"+DIM+strings.Repeat("─", W)+RST+"\n")
				fmt.Fprintf(out, DIM+"  %d new post(s)\n\n"+RST, len(newPosts))
				for _, p := range newPosts {
					printPost(out, p, opNo, tree, 0)
				}
				out.Flush()
			}
			// content-ext always saves (unlike thread_archiver, where a
			// --watch session only ever captured its first snapshot even
			// with --save/--collection set) -- re-save on every new batch so
			// the file on disk tracks the live thread, not just its start.
			saveArchive(client, out, ref, posts, tree, args, home)
			for _, p := range newPosts {
				seen[p.No] = true
			}
		} else {
			fmt.Fprint(out, DIM+"  no new posts\r"+RST)
			out.Flush()
		}

		time.Sleep(time.Duration(interval) * time.Second)
	}
}
