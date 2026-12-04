// Thread-archiving logic, ported from thread_archiver (10-Repo/thread_archiver):
// fetch, reply-tree building, text cleanup, and markdown/collection-save. The
// CLI orchestration (flag parsing, the terminal viewer, --watch) lives in
// content_archive.go/archive_view.go -- this file is the data layer both
// build on, always writing into collection's threads drop-zone under a
// safe-word category (see categories.go) instead of the real board name.
package main

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxResponseBytes = 20 << 20 // 20MB, generous ceiling on a single thread's JSON
const maxImageBytes = 20 << 20    // generous ceiling on a single attachment

type ExtraFile struct {
	Tim int64  `json:"tim"`
	Ext string `json:"ext"`
}

type Post struct {
	No         uint64      `json:"no"`
	Time       int64       `json:"time"`
	Sub        string      `json:"sub"`
	Com        string      `json:"com"`
	Tim        int64       `json:"tim"`
	Ext        string      `json:"ext"`
	ExtraFiles []ExtraFile `json:"extra_files"`
}

type apiThread struct {
	Posts []json.RawMessage `json:"posts"`
}

// ThreadRef identifies one thread to fetch. JSONURL is empty for real
// 4chan (fetchThread builds the a.4cdn.org URL itself, same as before);
// for every other site it's the same-origin JSON URL to fetch directly.
type ThreadRef struct {
	Board   string
	ID      string
	JSONURL string
}

// fourchanHosts are the only hosts ever served from 4chan's own
// a.4cdn.org/i.4cdn.org CDNs -- every vichan/lynxchan/jschan-descended
// board covered by the userscript's site list exposes the same
// 4chan-compatible read-only JSON API (and images) at its own origin
// instead. Mirrors imageboard-extension's background.js FOURCHAN_HOSTS.
var fourchanHosts = map[string]bool{
	"boards.4chan.org": true, "boards.4channel.org": true,
	"4chan.org": true, "www.4chan.org": true,
}

var threadShapeRe = regexp.MustCompile(`/([a-zA-Z0-9_]+)/thread/(\d+)`)
var resShapeRe = regexp.MustCompile(`/([a-zA-Z0-9_]+)/res/(\d+)\.html`)

// parseThreadURL extracts a ThreadRef from a full thread URL -- 4chan/
// jschan shape (/board/thread/id) or vichan/lynxchan shape
// (/board/res/id.html), checked in that order -- or treats the input as a
// bare thread id against defaultBoard on real 4chan (this command's
// original "content archive <id> <board>" usage, unchanged).
func parseThreadURL(src, defaultBoard string) (ThreadRef, error) {
	u, err := url.Parse(src)
	if err != nil || u.Host == "" {
		// A bare id is always on real 4chan.
		if isNSFWSlug(defaultBoard) {
			return ThreadRef{}, errNSFWBoard(defaultBoard)
		}
		return ThreadRef{Board: defaultBoard, ID: src}, nil
	}

	if m := threadShapeRe.FindStringSubmatch(u.Path); m != nil {
		if isNSFWBoard(u.Host, m[1]) {
			return ThreadRef{}, errNSFWBoard(m[1])
		}
		return buildThreadRef(u, m[1], m[2], "thread"), nil
	}
	if m := resShapeRe.FindStringSubmatch(u.Path); m != nil {
		if isNSFWBoard(u.Host, m[1]) {
			return ThreadRef{}, errNSFWBoard(m[1])
		}
		return buildThreadRef(u, m[1], m[2], "res"), nil
	}
	return ThreadRef{}, fmt.Errorf("couldn't find a board/thread id in %q", src)
}

func buildThreadRef(u *url.URL, board, id, shape string) ThreadRef {
	if fourchanHosts[u.Host] {
		return ThreadRef{Board: board, ID: id}
	}
	jsonURL := (&url.URL{
		Scheme: u.Scheme, Host: u.Host,
		Path: fmt.Sprintf("/%s/%s/%s.json", board, shape, id),
	}).String()
	return ThreadRef{Board: board, ID: id, JSONURL: jsonURL}
}

func fetchThread(client *http.Client, ref ThreadRef) ([]byte, error) {
	target := ref.JSONURL
	if target == "" {
		target = fmt.Sprintf("https://a.4cdn.org/%s/thread/%s.json", ref.Board, ref.ID)
	}
	if isNSFWURL(target) {
		return nil, errNSFWURL
	}

	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "content-ext/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
}

// imageExts matches bridge_server.py's IMAGE_EXTS exactly -- still images
// only. webm/mp4 attachments are skipped, same as imageboard-extension's
// own _save_post_images() and for the same reason: a thread archive here
// is text+images, no video player involved.
var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true,
	".webp": true, ".bmp": true, ".jfif": true, ".avif": true,
}

type imageRef struct {
	Tim int64
	Ext string
}

// postImages returns a post's own still-image attachment(s): the main
// tim/ext field (when it's a still image, not e.g. a webm) plus any
// extra_files (multi-file posts) -- same shape imageboard-extension's own
// _save_post_images() reads.
func postImages(p Post) []imageRef {
	var out []imageRef
	if p.Tim != 0 && imageExts[strings.ToLower(p.Ext)] {
		out = append(out, imageRef{p.Tim, p.Ext})
	}
	for _, f := range p.ExtraFiles {
		if f.Tim != 0 && imageExts[strings.ToLower(f.Ext)] {
			out = append(out, imageRef{f.Tim, f.Ext})
		}
	}
	return out
}

// imageURL mirrors bridge_server.py's _post_image_url: real 4chan images
// always live on the i.4cdn.org CDN regardless of page hostname; every
// vichan/lynxchan-descended board serves its own images same-origin at the
// standard Tinyboard/vichan webroot layout, board/src/<tim><ext>.
func imageURL(ref ThreadRef, im imageRef) string {
	if ref.JSONURL == "" {
		return fmt.Sprintf("https://i.4cdn.org/%s/%d%s", ref.Board, im.Tim, im.Ext)
	}
	origin, err := url.Parse(ref.JSONURL)
	if err != nil {
		return fmt.Sprintf("https://i.4cdn.org/%s/%d%s", ref.Board, im.Tim, im.Ext)
	}
	return fmt.Sprintf("%s://%s/%s/src/%d%s", origin.Scheme, origin.Host, ref.Board, im.Tim, im.Ext)
}

func downloadImage(client *http.Client, imgURL string) ([]byte, error) {
	if isNSFWURL(imgURL) {
		return nil, errNSFWURL
	}
	req, err := http.NewRequest(http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "content-ext/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxImageBytes))
}

// downloadPostImages downloads every post's still-image attachment(s) into
// imagesDir, skipping ones already saved there (by filename -- matters for
// --watch, which re-saves on every new-post batch and shouldn't re-fetch
// images it already has), and tolerates individual failures: one broken or
// removed attachment shouldn't sink the whole archive, matching
// bridge_server.py's own _save_post_images() behavior exactly. Returns a
// post-number -> saved-filename(s) lookup for saveMarkdown to reference.
func downloadPostImages(client *http.Client, ref ThreadRef, posts []Post, imagesDir string) map[uint64][]string {
	saved := make(map[uint64][]string)
	for _, p := range posts {
		imgs := postImages(p)
		if len(imgs) == 0 {
			continue
		}
		var names []string
		for _, im := range imgs {
			name := fmt.Sprintf("%d%s", im.Tim, im.Ext)
			dest := filepath.Join(imagesDir, name)
			if _, err := os.Stat(dest); err != nil {
				data, dlErr := downloadImage(client, imageURL(ref, im))
				if dlErr != nil {
					continue
				}
				if err := os.MkdirAll(imagesDir, 0o755); err != nil {
					continue
				}
				if err := os.WriteFile(dest, data, 0o644); err != nil {
					continue
				}
			}
			names = append(names, name)
		}
		if len(names) > 0 {
			saved[p.No] = names
		}
	}
	return saved
}

func extractPosts(body []byte) ([]Post, error) {
	var raw apiThread
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	posts := make([]Post, 0, len(raw.Posts))
	for _, r := range raw.Posts {
		var p Post
		if err := json.Unmarshal(r, &p); err != nil || p.No == 0 {
			continue
		}
		posts = append(posts, p)
	}
	return posts, nil
}

// --- reply tree -------------------------------------------------------

var refRe = regexp.MustCompile(`&gt;&gt;(\d+)`)

type Tree struct {
	Children map[uint64][]uint64
	Replies  map[uint64]int
	Index    map[uint64]int
}

func buildTree(posts []Post) *Tree {
	t := &Tree{
		Children: make(map[uint64][]uint64, len(posts)),
		Replies:  make(map[uint64]int, len(posts)),
		Index:    make(map[uint64]int, len(posts)),
	}
	for i, p := range posts {
		t.Index[p.No] = i
	}
	for _, p := range posts {
		seenRef := make(map[uint64]bool)
		for _, m := range refRe.FindAllStringSubmatch(p.Com, -1) {
			ref, _ := strconv.ParseUint(m[1], 10, 64)
			if seenRef[ref] {
				continue
			}
			if _, exists := t.Index[ref]; !exists {
				continue
			}
			seenRef[ref] = true
			t.Children[ref] = append(t.Children[ref], p.No)
			t.Replies[ref]++
		}
	}
	return t
}

// walkTree visits opNo first, then any posts unreachable from it (orphans),
// calling visit(post, depth) for each exactly once.
func walkTree(posts []Post, tree *Tree, visit func(p Post, depth int)) {
	if len(posts) == 0 {
		return
	}
	opNo := posts[0].No
	visited := make(map[uint64]bool, len(posts))

	var walk func(no uint64, depth int)
	walk = func(no uint64, depth int) {
		if visited[no] {
			return
		}
		visited[no] = true
		idx, ok := tree.Index[no]
		if !ok {
			return
		}
		visit(posts[idx], depth)
		for _, child := range tree.Children[no] {
			walk(child, depth+1)
		}
	}

	walk(opNo, 0)
	for _, p := range posts {
		if !visited[p.No] {
			walk(p.No, 0)
		}
	}
}

type rankedEntry struct {
	no    uint64
	count int
}

func rankByReplies(replies map[uint64]int) []rankedEntry {
	ranked := make([]rankedEntry, 0, len(replies))
	for no, count := range replies {
		ranked = append(ranked, rankedEntry{no, count})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].count != ranked[j].count {
			return ranked[i].count > ranked[j].count
		}
		return ranked[i].no < ranked[j].no
	})
	return ranked
}

func topEntries(tree *Tree, n int) []rankedEntry {
	out := make([]rankedEntry, 0, n)
	for _, e := range rankByReplies(tree.Replies) {
		if len(out) >= n || e.count == 0 {
			break
		}
		out = append(out, e)
	}
	return out
}

// --- text cleanup -------------------------------------------------------

// stripHTML: <br...> becomes a newline, every other tag is dropped, then
// entities are decoded.
func stripHTML(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		rest := s[i:]
		if len(rest) >= 3 && rest[1] == 'b' && rest[2] == 'r' &&
			(len(rest) == 3 || rest[3] == '>' || rest[3] == ' ' || rest[3] == '/') {
			b.WriteByte('\n')
		}
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			break
		}
		s = rest[end+1:]
	}
	return strings.TrimSpace(html.UnescapeString(b.String()))
}

func oneLine(s string) string {
	return strings.ReplaceAll(s, "\n", " ")
}

func utf8SafeTruncate(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func refsLabel(comHTML string, opNo uint64) string {
	matches := refRe.FindAllStringSubmatch(comHTML, -1)
	if len(matches) == 0 {
		return "OP"
	}
	parts := make([]string, len(matches))
	for i, m := range matches {
		n, _ := strconv.ParseUint(m[1], 10, 64)
		if n == opNo {
			parts[i] = "OP"
		} else {
			parts[i] = "#" + m[1]
		}
	}
	return strings.Join(parts, ", ")
}

func fmtDate(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("2006-01-02")
}

// --- collection save -------------------------------------------------------

// isSafePathComponent guards the path construction below: board and
// category are raw CLI arguments concatenated straight into a filesystem
// path. A real board slug (or a sane category label) is always short and
// alphanumeric, so anything else (e.g. "../../escaped") is rejected before
// it's ever used in a path.
func isSafePathComponent(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// saveMarkdown's output format ("# /board/ #id: Title" first line,
// "**Saved:** YYYY-MM-DD" line) matches what collection's threads drop-zone
// importer expects. The heading still names the real board -- only the
// filesystem path (see saveOutput) uses the safe word -- since this file
// only ever lives locally under that safe-word directory, never in git.
//
// images (post number -> saved filename(s), from downloadPostImages) is
// nil for the plain --save FILE export path, which never gets image refs
// -- an arbitrary external path has no reason to expect a sibling
// "<id>-images/" folder to travel with it. When present, each post's own
// image(s) are referenced right after that post's text using plain
// Markdown image syntax (renders in any Markdown viewer) rather than raw
// HTML -- this file is meant to be a plain, portable text archive first.
// content review used to parse these references back out to re-embed them
// when publishing into external reader; that publishing was removed on
// 2026-08-19, so nothing reads them now except a human and any Markdown
// viewer, which is the point.
func saveMarkdown(path, board string, posts []Post, tree *Tree, images map[uint64][]string) error {
	if len(posts) == 0 {
		return nil
	}
	op := posts[0]
	opNo := op.No
	titleSrc := op.Sub
	if titleSrc == "" {
		titleSrc = op.Com
	}
	title := oneLine(stripHTML(titleSrc))

	var b strings.Builder
	saved := fmtDate(time.Now().Unix())
	fmt.Fprintf(&b, "# /%s/ #%d: %s\n**Posts:** %d  ·  **Saved:** %s\n\n## Top Posts\n\n",
		board, opNo, title, len(posts), saved)

	for _, e := range topEntries(tree, 5) {
		idx, ok := tree.Index[e.no]
		if !ok {
			continue
		}
		text := oneLine(stripHTML(posts[idx].Com))
		if len(text) > 200 {
			text = utf8SafeTruncate(text, 200)
		}
		fmt.Fprintf(&b, "**#%d** (%d replies): %s  \n\n", e.no, e.count, text)
	}

	b.WriteString("## Conversation Tree\n\n")

	walkTree(posts, tree, func(p Post, depth int) {
		refs := "OP"
		if p.No != opNo {
			refs = refsLabel(p.Com, opNo)
		}
		b.WriteString(strings.Repeat("  ", depth))
		fmt.Fprintf(&b, "- **#%d** (→ %s", p.No, refs)
		if r := tree.Replies[p.No]; r > 0 {
			rep := "y"
			if r != 1 {
				rep = "ies"
			}
			fmt.Fprintf(&b, " · %d repl%s", r, rep)
		}
		fmt.Fprintf(&b, "): %s\n", oneLine(stripHTML(p.Com)))
		for _, name := range images[p.No] {
			b.WriteString(strings.Repeat("  ", depth))
			fmt.Fprintf(&b, "  ![%s](%d-images/%s)\n", name, opNo, name)
		}
	})

	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// saveOutput writes straight into collection's threads drop-zone: the board's
// safe word (see categories.go, never the real board name) becomes the
// folder (or sub-folder, when category is set), the thread's own id becomes
// the filename (stable, so re-archiving the same thread overwrites rather
// than duplicating).
//
// category, when set (--category), overrides what's otherwise the sole
// top-level folder: threads/<category>/<safe-word>/<id>.md instead of
// threads/<safe-word>/<id>.md. The safe word still guards the board's real
// name either way -- category is a deliberate, non-sensitive label the user
// picks (e.g. "stories"/"quotes"/"topics"), not something that itself needs
// hiding, so it's used as-is once past the same path-safety check as board.
func saveOutput(client *http.Client, ref ThreadRef, posts []Post, tree *Tree, home, category string) (string, error) {
	if !isSafePathComponent(ref.Board) {
		return "", fmt.Errorf("refusing unsafe board name %q", ref.Board)
	}
	if category != "" && !isSafePathComponent(category) {
		return "", fmt.Errorf("refusing unsafe category name %q", category)
	}
	word, err := safeWordFor(home, ref.Board)
	if err != nil {
		return "", err
	}
	threads := filepath.Join(dataDir(home), "threads")
	dir := filepath.Join(threads, word)
	if category != "" {
		dir = filepath.Join(threads, category, word)
	}
	// A locked storage's mountpoint is a writable directory like any other, so
	// MkdirAll below would succeed and write the thread in the clear.
	if err := storageLockedErr(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	opNo := posts[0].No
	imagesDir := filepath.Join(dir, fmt.Sprintf("%d-images", opNo))
	images := downloadPostImages(client, ref, posts, imagesDir)

	path := filepath.Join(dir, fmt.Sprintf("%d.md", opNo))
	if err := saveMarkdown(path, ref.Board, posts, tree, images); err != nil {
		return "", err
	}
	return path, nil
}

// saveAttach copies attachPath's file into dir -- the same folder the
// thread's own markdown just landed in -- prefixed with the thread's post
// number so multiple threads' attachments sharing a folder never collide,
// and so it's obvious at a glance which thread an attachment belongs to.
func saveAttach(attachPath, dir string, threadNo uint64) (string, error) {
	data, err := os.ReadFile(attachPath)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", attachPath, err)
	}
	name := fmt.Sprintf("%d-%s", threadNo, filepath.Base(attachPath))
	dest := filepath.Join(dir, name)
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return "", fmt.Errorf("writing %s: %w", dest, err)
	}
	return dest, nil
}
