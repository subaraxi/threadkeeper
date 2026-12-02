// content cluster: read a folder of transcripts, TF-IDF +
// agglomerative-cluster them into thematic groups, TextRank-summarize each
// group extractively, and write one Zola-style markdown page per group.
// Ported from rewrite_youtube.py's main(), reusing parseSRT/makeStem from
// subtitles.go and the clustering/rewrite logic in cluster.go/rewrite.go.
//
// It used to accept a playlist URL as well and shell out to yt-dlp for the
// transcripts. That path was removed 2026-08-18 along with `content yt`, so
// this command is now entirely offline: it reads files that are already on
// disk and never touches the network.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func runCluster(args []string) {
	if len(args) < 1 {
		clusterUsage()
		os.Exit(1)
	}
	source := args[0]

	var outputDir, subsDirFlag, dateFlag string
	keepExisting := false

	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--output", "-o":
			i++
			if i >= len(rest) {
				clusterFail("missing value for --output")
			}
			outputDir = rest[i]
		case "--subs-dir":
			i++
			if i >= len(rest) {
				clusterFail("missing value for --subs-dir")
			}
			subsDirFlag = rest[i]
		case "--date":
			i++
			if i >= len(rest) {
				clusterFail("missing value for --date")
			}
			dateFlag = rest[i]
		case "--keep-existing":
			keepExisting = true
		default:
			clusterFail(fmt.Sprintf("unknown flag %q", rest[i]))
		}
	}
	if outputDir == "" {
		clusterUsage()
		os.Exit(1)
	}
	if dateFlag == "" {
		dateFlag = time.Now().Format("2006-01-02")
	}

	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		clusterFail(err.Error())
	}

	// --- Step 1: locate source files ---
	// A folder of .srt/.txt files is the only accepted input. Anything that
	// isn't an existing directory is a hard error rather than a fallback --
	// the fallback used to be "assume it's a playlist URL and hand it to
	// yt-dlp", and a silent misread there would have been a network fetch
	// nobody asked for.
	subsDir := source
	if subsDirFlag != "" {
		subsDir = subsDirFlag
	}
	if info, err := os.Stat(subsDir); err != nil || !info.IsDir() {
		clusterFail(fmt.Sprintf("%q is not a directory -- content cluster reads a folder of .srt/.txt files", subsDir))
	}

	// --- Step 2: parse SRTs or read TXTs ---
	entries, err := os.ReadDir(subsDir) // ReadDir returns entries sorted by filename
	if err != nil {
		clusterFail(err.Error())
	}

	texts := map[string]string{}
	var stems []string
	for _, e := range entries {
		name := e.Name()
		ext := filepath.Ext(name)
		path := filepath.Join(subsDir, name)

		var stem, text string
		switch ext {
		case ".srt":
			raw, err := os.ReadFile(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: reading %s: %v\n", name, err)
				continue
			}
			stem = makeStem(name)
			text = parseSRT(string(raw))
		case ".txt":
			raw, err := os.ReadFile(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: reading %s: %v\n", name, err)
				continue
			}
			stem = strings.TrimSuffix(name, ext)
			text = strings.TrimSpace(string(raw))
		default:
			continue
		}

		if _, exists := texts[stem]; !exists {
			stems = append(stems, stem)
		}
		texts[stem] = text
	}

	if len(texts) == 0 {
		clusterFail(fmt.Sprintf("no .srt or .txt files found in %s", subsDir))
	}
	fmt.Printf("loaded %d transcripts\n", len(texts))

	// --- Step 3: auto-cluster ---
	fmt.Println("clustering topics (TF-IDF + agglomerative clustering)...")
	transcripts := make([]string, len(stems))
	for i, s := range stems {
		transcripts[i] = texts[s]
	}
	groups := autoCluster(stems, transcripts)
	fmt.Printf("got %d clusters\n\n", len(groups))

	// --- Step 4: clear old pages ---
	if !keepExisting {
		matches, _ := filepath.Glob(filepath.Join(outputDir, "*.md"))
		for _, m := range matches {
			if filepath.Base(m) != "_index.md" {
				os.Remove(m)
			}
		}
	}

	// --- Step 5: rewrite each cluster ---
	for i, group := range groups {
		weight := i + 1
		fmt.Printf("[%02d/%d] %s\n", weight, len(groups), group.Title)

		var pairs []sourcePair
		for _, vk := range group.Videos {
			match := findMatchingStem(vk, stems)
			if match == "" {
				fmt.Printf("    WARNING: not found: %s\n", vk)
				continue
			}
			pairs = append(pairs, sourcePair{Title: match, Text: texts[match]})
		}
		if len(pairs) == 0 {
			fmt.Println("    skipped — no transcripts matched")
			continue
		}

		fmt.Printf("    summarizing %d transcripts...\n", len(pairs))
		body := rewriteGroup(pairs)

		sourceLines := make([]string, len(pairs))
		for i, p := range pairs {
			sourceLines[i] = "- " + p.Title
		}
		page := fmt.Sprintf("+++\ntitle = \"%s\"\nweight = %d\ndate = %s\n+++\n\n%s\n\n---\n\nsource:\n%s\n",
			group.Title, weight, dateFlag, body, strings.Join(sourceLines, "\n"))

		outPath := filepath.Join(outputDir, group.Slug+".md")
		if err := os.WriteFile(outPath, []byte(page), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "warning: writing %s: %v\n", outPath, err)
			continue
		}
		fmt.Printf("    -> %s.md\n", group.Slug)
	}

	fmt.Printf("\ndone — %d pages written to %s\n", len(groups), outputDir)
}

// findMatchingStem replicates main()'s `next((s for s in texts if
// vk.lower()[:40] in s.lower()), None)`: a substring (not equality) match
// on the first 40 chars, checked in original file order. Under normal use
// vk is always itself one of stems (auto_cluster's groups are built from
// the same stems list passed in), so this only matters as a robustness
// fallback.
func findMatchingStem(vk string, stems []string) string {
	r := []rune(strings.ToLower(vk))
	n := 40
	if len(r) < n {
		n = len(r)
	}
	prefix := string(r[:n])
	for _, s := range stems {
		if strings.Contains(strings.ToLower(s), prefix) {
			return s
		}
	}
	return ""
}

func clusterFail(msg string) {
	fmt.Fprintf(os.Stderr, "error: %s\n", msg)
	os.Exit(1)
}

func clusterUsage() {
	fmt.Fprintln(os.Stderr, "Usage: content cluster <dir> --output <dir> [--subs-dir <dir>] [--date YYYY-MM-DD] [--keep-existing]")
}
