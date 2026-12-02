// Subtitle/caption text handling: turn raw SRT into one block of plain
// text, and derive a safe filename stem from a caption file's name.
//
// Was youtube.go until 2026-08-18. The YouTube half -- `content yt` and the
// yt-dlp downloader it shared with `content cluster` -- was removed on
// request; nothing in this file reaches the network or knows what YouTube
// is. What survives is format handling, still used by `content cluster`
// when it reads a folder of .srt files. Ported originally from
// rewrite_youtube.py's parse_srt/make_stem.
package main

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// parseSRT turns raw SRT content into one block of continuous text: cue
// numbers and timestamp lines are dropped, consecutive duplicate caption
// lines (a common auto-caption artifact from scrolling captions) are
// collapsed, and a line that duplicates itself mid-string is trimmed to its
// second half. Ported from rewrite_youtube.py's parse_srt.
func parseSRT(text string) string {
	blocks := blankLineRe.Split(strings.TrimSpace(text), -1)

	var linesSeen []string
	for _, block := range blocks {
		for _, row := range strings.Split(strings.TrimSpace(block), "\n") {
			line := strings.TrimSpace(row)
			if line == "" || isAllDigits(line) || strings.Contains(line, "-->") {
				continue
			}
			if len(linesSeen) == 0 || line != linesSeen[len(linesSeen)-1] {
				linesSeen = append(linesSeen, line)
			}
		}
	}

	cleaned := make([]string, 0, len(linesSeen))
	for _, line := range linesSeen {
		if collapsed := collapseSelfDuplicate(line); collapsed != "" {
			cleaned = append(cleaned, collapsed)
		}
	}
	return strings.Join(cleaned, " ")
}

var blankLineRe = regexp.MustCompile(`\n\s*\n`)

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func collapseSelfDuplicate(line string) string {
	r := []rune(line)
	if len(r) > 20 {
		half := len(r) / 2
		first := strings.TrimSpace(string(r[:half]))
		rest := string(r[half:])
		if strings.Contains(rest, first) {
			line = strings.TrimSpace(rest)
		}
	}
	return line
}

var (
	stemPrefixRe = regexp.MustCompile(`^\d+_`)
	stemSuffixRe = regexp.MustCompile(`\.en\.srt$|\.srt$`)
	whitespaceRe = regexp.MustCompile(`\s+`)
	unsafePathRe = regexp.MustCompile(`[<>:"/\\|?*]`)
)

var stemReplacements = map[string]string{
	"：": " -", "？": "", "＂": "", "＊": "x",
	"＆": "and", "！": "", "）": "", "（": "", "’": "'",
}

// makeStem turns a downloaded filename like "003_Some Title.en.srt" into a
// clean stem for the output .txt file: strips the autonumber prefix and
// .en.srt/.srt suffix, swaps fullwidth punctuation for plain ASCII, and
// drops characters that aren't safe in a filename. Ported from
// rewrite_youtube.py's make_stem.
func makeStem(rawName string) string {
	name := stemPrefixRe.ReplaceAllString(rawName, "")
	name = stemSuffixRe.ReplaceAllString(name, "")
	for k, v := range stemReplacements {
		name = strings.ReplaceAll(name, k, v)
	}
	name = strings.TrimSpace(whitespaceRe.ReplaceAllString(name, " "))
	if utf8.RuneCountInString(name) > 60 {
		r := []rune(name)
		name = string(r[:60])
		if idx := strings.LastIndex(name, " "); idx >= 0 {
			name = name[:idx]
		}
	}
	return strings.TrimSpace(unsafePathRe.ReplaceAllString(name, ""))
}
