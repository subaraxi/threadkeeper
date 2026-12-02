// Terminal rendering for `content archive`, ported from thread_archiver's
// render.go/text.go: the colored boxed header, top-posts-by-engagement
// section, and indented conversation tree that thread_archiver showed by
// default and content-ext's original one-shot archive.go dropped. Restored
// here so content-ext can be a full replacement, not just the save-only
// subset.
package main

import (
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	BOLD = "\x1b[1m"
	DIM  = "\x1b[2;37m"
	CYAN = "\x1b[36m"
	YEL  = "\x1b[33m"
	RED  = "\x1b[31m"
	RST  = "\x1b[0m"
	W    = 72
)

// fmtTime renders in UTC (not local) -- matches the canonical implementation,
// which computes purely from epoch seconds with no timezone database access,
// rather than showing e.g. 4chan's native US-Eastern time.
func fmtTime(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("Jan 02 15:04")
}

func wordWrap(text string, width int) []string {
	var lines []string
	for _, raw := range strings.Split(text, "\n") {
		if strings.TrimSpace(raw) == "" {
			lines = append(lines, "")
			continue
		}
		var cur strings.Builder
		for _, w := range strings.Split(raw, " ") {
			if w == "" {
				continue
			}
			if cur.Len() > 0 && cur.Len()+1+len(w) > width {
				lines = append(lines, cur.String())
				cur.Reset()
			}
			if cur.Len() > 0 {
				cur.WriteByte(' ')
			}
			cur.WriteString(w)
		}
		if cur.Len() > 0 {
			lines = append(lines, cur.String())
		}
	}
	return lines
}

func printSection(out io.Writer, title string) {
	fmt.Fprintf(out, "\n"+BOLD+CYAN+"▶ %s"+RST+"\n", title)
	fmt.Fprint(out, DIM+strings.Repeat("─", W)+RST+"\n")
}

func printHeader(out io.Writer, board string, op Post, total int) {
	title := op.Sub
	if title == "" {
		title = oneLine(stripHTML(op.Com))
	}
	maxTitle := W - 4
	if len(title) > maxTitle {
		title = utf8SafeTruncate(title, maxTitle)
	}
	inner := W - 2

	fmt.Fprintln(out, "┌"+strings.Repeat("─", inner)+"┐")
	fmt.Fprintf(out, "│  "+BOLD+"/%s/  ·  Thread #%d  ·  %d posts  ·  %s"+RST+"\n",
		board, op.No, total, fmtTime(op.Time))
	fmt.Fprintf(out, "│  "+YEL+"%s"+RST+"\n", title)
	fmt.Fprintln(out, "└"+strings.Repeat("─", inner)+"┘")
}

func printTopPosts(out io.Writer, posts []Post, tree *Tree, n int) {
	printSection(out, fmt.Sprintf("TOP %d POSTS BY ENGAGEMENT", n))

	entries := topEntries(tree, n)
	for _, e := range entries {
		idx, ok := tree.Index[e.no]
		if !ok {
			continue
		}
		p := posts[idx]
		snip := oneLine(stripHTML(p.Com))
		truncated := len(snip) > 110
		if truncated {
			snip = utf8SafeTruncate(snip, 110)
		}
		rep := "y"
		if e.count != 1 {
			rep = "ies"
		}

		fmt.Fprintf(out, "  "+BOLD+CYAN+"#%d"+RST+"  "+DIM+"%d repl%s  ·  %s"+RST+"\n",
			e.no, e.count, rep, fmtTime(p.Time))
		fmt.Fprintf(out, "  %s", snip)
		if truncated {
			fmt.Fprint(out, "…")
		}
		fmt.Fprint(out, "\n\n")
	}
	if len(entries) == 0 {
		fmt.Fprint(out, DIM+"  (no posts with multiple replies yet)\n"+RST)
	}
}

func printPost(out io.Writer, p Post, opNo uint64, tree *Tree, depth int) {
	indent := strings.Repeat(" ", depth*2)
	fmt.Fprint(out, indent)
	if depth > 0 {
		fmt.Fprint(out, "└─ ")
	}

	if p.No == opNo {
		fmt.Fprint(out, BOLD+"OP"+RST)
	} else {
		fmt.Fprintf(out, BOLD+"#%d"+RST+DIM+" → %s"+RST, p.No, refsLabel(p.Com, opNo))
	}
	if r := tree.Replies[p.No]; r > 0 {
		fmt.Fprintf(out, DIM+"  [%d↩]"+RST, r)
	}
	fmt.Fprintf(out, DIM+"  %s"+RST+"\n", fmtTime(p.Time))

	stripped := stripHTML(p.Com)
	if stripped != "" {
		padLen := depth*2 + 3
		if depth > 0 {
			padLen += 5
		}
		wrapWidth := 40
		if W > padLen+10 {
			wrapWidth = W - padLen
		}
		pad := strings.Repeat(" ", padLen)
		for _, line := range wordWrap(stripped, wrapWidth) {
			fmt.Fprintf(out, "%s%s\n", pad, line)
		}
	}
	fmt.Fprintln(out)
}

func printTree(out io.Writer, posts []Post, tree *Tree) {
	printSection(out, "CONVERSATION TREE")
	if len(posts) == 0 {
		return
	}
	opNo := posts[0].No
	walkTree(posts, tree, func(p Post, depth int) {
		printPost(out, p, opNo, tree, depth)
	})
}
