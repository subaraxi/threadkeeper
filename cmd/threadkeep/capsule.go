package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	capsuleTitleRe = regexp.MustCompile(`(?i)<title>([^<]+)</title>`)
	capsuleQuoteRe = regexp.MustCompile(`&gt;&gt;(\d+)`)
)

func capsuleDirName(board, threadID string) string {
	return board + "-" + threadID
}

func isCapsuleIndexPath(home, path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rootAbs, err := filepath.Abs(capsulesRoot(home))
	if err != nil {
		return false
	}
	if !strings.HasPrefix(abs, rootAbs+string(filepath.Separator)) {
		return false
	}
	return filepath.Base(abs) == "index.html"
}

func capsuleItems(home string) ([]reviewItem, error) {
	root := capsulesRoot(home)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []reviewItem
	for _, e := range entries {
		if !e.IsDir() || !isSafePathComponent(e.Name()) {
			continue
		}
		indexPath := filepath.Join(root, e.Name(), "index.html")
		fi, statErr := os.Stat(indexPath)
		if statErr != nil || fi.IsDir() {
			continue
		}
		title := e.Name()
		if b, rerr := os.ReadFile(indexPath); rerr == nil {
			if m := capsuleTitleRe.FindSubmatch(b); m != nil {
				if t := strings.TrimSpace(html.UnescapeString(string(m[1]))); t != "" {
					title = t
				}
			}
		}
		items = append(items, reviewItem{
			Kind:       "capsule",
			MediaType:  "capsule",
			Path:       indexPath,
			Title:      title,
			Date:       fi.ModTime().UTC().Format("2006-01-02"),
			CapsuleDir: e.Name(),
		})
	}
	return items, nil
}

type capsuleResult struct {
	Dir        string `json:"dir"`
	URL        string `json:"url"`
	IndexPath  string `json:"index_path"`
	PostCount  int    `json:"posts"`
	MediaCount int    `json:"media"`
}

// buildTimeCapsule downloads all post media into <capsulesRoot>/<board>-<id>/media/
// and writes a completely self-contained offline index.html with relative links
// and clickable reply jumps.
func buildTimeCapsule(mediaClient *http.Client, ref ThreadRef, posts []Post, home string) (capsuleResult, error) {
	if len(posts) == 0 {
		return capsuleResult{}, fmt.Errorf("thread has no posts")
	}
	if !isSafePathComponent(ref.Board) || !isSafePathComponent(ref.ID) {
		return capsuleResult{}, fmt.Errorf("invalid board or thread id")
	}
	root := capsulesRoot(home)
	if err := storageLockedErr(root); err != nil {
		return capsuleResult{}, err
	}

	dirName := capsuleDirName(ref.Board, ref.ID)
	capsuleDir := filepath.Join(root, dirName)
	mediaDir := filepath.Join(capsuleDir, "media")
	if err := os.MkdirAll(capsuleDir, 0o755); err != nil {
		return capsuleResult{}, err
	}

	savedMedia := make(map[uint64][]string)
	mediaCount := 0
	for _, p := range posts {
		for _, im := range postMedia(p) {
			name := sanitizeFilename(fmt.Sprintf("%d%s", im.Tim, im.Ext))
			dest := filepath.Join(mediaDir, name)
			if _, err := os.Stat(dest); err != nil {
				data, dlErr := downloadForSave(mediaClient, imageURL(ref, im))
				if dlErr != nil {
					continue
				}
				if err := os.MkdirAll(mediaDir, 0o755); err != nil {
					continue
				}
				if err := os.WriteFile(dest, data, 0o644); err != nil {
					continue
				}
			}
			savedMedia[p.No] = append(savedMedia[p.No], name)
			mediaCount++
		}
	}

	tree := buildTree(posts)
	htmlDoc := renderCapsuleHTML(ref, posts, tree, savedMedia, time.Now().UTC())
	indexPath := filepath.Join(capsuleDir, "index.html")
	tmp, err := os.CreateTemp(capsuleDir, ".capsule-*")
	if err != nil {
		return capsuleResult{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(htmlDoc); err != nil {
		tmp.Close()
		return capsuleResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return capsuleResult{}, err
	}
	if err := os.Rename(tmpName, indexPath); err != nil {
		return capsuleResult{}, err
	}

	return capsuleResult{
		Dir:        dirName,
		URL:        "/capsule/view/" + dirName + "/index.html",
		IndexPath:  indexPath,
		PostCount:  len(posts),
		MediaCount: mediaCount,
	}, nil
}

func renderCapsuleBody(com string, known map[uint64]int) string {
	escaped := html.EscapeString(stripHTML(com))
	linked := capsuleQuoteRe.ReplaceAllStringFunc(escaped, func(m string) string {
		sub := capsuleQuoteRe.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		return fmt.Sprintf(`<a class="qref" href="#p%s">&gt;&gt;%s</a>`, sub[1], sub[1])
	})
	var lines []string
	for _, line := range strings.Split(linked, "\n") {
		if strings.HasPrefix(line, "&gt;") && !strings.HasPrefix(line, "&gt;&gt;") {
			lines = append(lines, `<span class="quote">`+line+`</span>`)
		} else {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "<br>\n")
}

func renderCapsuleHTML(ref ThreadRef, posts []Post, tree *Tree, media map[uint64][]string, savedAt time.Time) string {
	op := posts[0]
	title := oneLine(stripHTML(op.Sub))
	if title == "" {
		title = fmt.Sprintf("/%s/ #%d", ref.Board, op.No)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<style>
body { font-family: system-ui, -apple-system, sans-serif; max-width: 900px; margin: 0 auto 4rem; padding: 1rem; background: #111; color: #eee; line-height: 1.5; }
header { border-bottom: 1px solid #333; padding-bottom: 0.8rem; margin-bottom: 1.2rem; }
header h1 { margin: 0 0 0.35rem; font-size: 1.25rem; }
header .sub { color: #9aa0a8; font-size: 0.82rem; }
.post { background: #181818; border: 1px solid #2b2b2b; border-radius: 6px; padding: 0.85rem 1rem; margin-bottom: 0.75rem; }
.post:target { border-color: #8ab4f8; box-shadow: 0 0 0 2px rgba(138,180,248,0.25); }
.meta { color: #999; font-size: 0.8rem; margin-bottom: 0.45rem; display: flex; flex-wrap: wrap; gap: 0.5rem; align-items: center; }
.meta .id { color: #8ab4f8; font-weight: bold; }
.replies { display: inline-flex; flex-wrap: wrap; gap: 0.3rem; }
.replies a, .qref { color: #8ab4f8; text-decoration: none; font-size: 0.78rem; }
.replies a:hover, .qref:hover { text-decoration: underline; }
.quote { color: #8be08b; }
.media { margin: 0.5rem 0; }
.media img, .media video { max-width: 100%%; max-height: 75vh; display: block; border-radius: 4px; }
.body { overflow-wrap: anywhere; }
@media (prefers-color-scheme: light) {
  body { background: #f6f7f9; color: #1b222c; }
  .post { background: #fff; border-color: #d6dce4; }
  header { border-color: #d6dce4; }
  .meta, header .sub { color: #5b6675; }
  .meta .id, .replies a, .qref { color: #1858a8; }
  .quote { color: #2b7038; }
}
</style></head><body>
<header>
  <h1>%s</h1>
  <div class="sub">/%s/ &middot; Thread #%s &middot; %d posts &middot; Saved offline %s</div>
</header>
<main>
`, html.EscapeString(title), html.EscapeString(title),
		html.EscapeString(ref.Board), html.EscapeString(ref.ID),
		len(posts), savedAt.Format("2006-01-02 15:04 UTC"))

	for _, p := range posts {
		fmt.Fprintf(&b, `<article class="post" id="p%d"><div class="meta"><span class="id">#%d</span><span>%s</span>`,
			p.No, p.No, fmtDate(p.Time))
		if kids := tree.Children[p.No]; len(kids) > 0 {
			b.WriteString(`<span class="replies">`)
			for _, kid := range kids {
				fmt.Fprintf(&b, `<a href="#p%d">&gt;&gt;%d</a>`, kid, kid)
			}
			b.WriteString(`</span>`)
		}
		b.WriteString(`</div>`)
		for _, fname := range media[p.No] {
			rel := "media/" + html.EscapeString(fname)
			if videoFileExts[strings.ToLower(filepath.Ext(fname))] {
				fmt.Fprintf(&b, `<div class="media"><video src="%s" controls preload="metadata"></video></div>`, rel)
			} else {
				fmt.Fprintf(&b, `<div class="media"><a href="%s" target="_blank"><img src="%s" loading="lazy" alt=""></a></div>`, rel, rel)
			}
		}
		fmt.Fprintf(&b, `<div class="body">%s</div></article>`+"\n", renderCapsuleBody(p.Com, tree.Index))
	}
	b.WriteString("</main></body></html>\n")
	return b.String()
}

func handleBrowseCapsule(w http.ResponseWriter, r *http.Request, apiClient, mediaClient *http.Client, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := storageLockedErr(capsulesRoot(home)); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	host := strings.TrimSpace(r.FormValue("host"))
	board := strings.TrimSpace(r.FormValue("board"))
	id := strings.TrimSpace(r.FormValue("id"))
	if host == "" || board == "" || id == "" {
		http.Error(w, "missing host/board/id", http.StatusBadRequest)
		return
	}
	if !isSafePathComponent(board) || !isSafePathComponent(id) {
		http.Error(w, "invalid board/id", http.StatusBadRequest)
		return
	}
	shape := "thread"
	if !fourchanHosts[host] {
		shape = "res"
	}
	full := fmt.Sprintf("https://%s/%s/%s/%s", host, board, shape, id)
	if shape == "res" {
		full += ".html"
	}
	ref, err := parseThreadURL(full, "")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body, err := fetchThread(apiClient, ref)
	if err != nil {
		http.Error(w, "fetching thread: "+err.Error(), http.StatusBadGateway)
		return
	}
	posts, err := extractPosts(body)
	if err != nil || len(posts) == 0 {
		http.Error(w, "couldn't parse thread", http.StatusBadGateway)
		return
	}
	res, err := buildTimeCapsule(mediaClient, ref, posts, home)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(res)
}

func handleCapsuleView(w http.ResponseWriter, r *http.Request, home string) {
	const prefix = "/capsule/view/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.SplitN(rel, "/", 2)
	if len(parts) < 1 || !isSafePathComponent(parts[0]) {
		http.Error(w, "bad capsule path", http.StatusBadRequest)
		return
	}
	subPath := "index.html"
	if len(parts) == 2 && parts[1] != "" {
		subPath = parts[1]
	}
	cleanSub := filepath.Clean("/" + subPath)
	cleanSub = strings.TrimPrefix(cleanSub, "/")
	if cleanSub == "" || strings.HasPrefix(cleanSub, "..") {
		http.Error(w, "bad capsule path", http.StatusBadRequest)
		return
	}
	rootAbs, err := filepath.Abs(capsulesRoot(home))
	if err != nil {
		http.Error(w, "bad root", http.StatusInternalServerError)
		return
	}
	target := filepath.Join(rootAbs, parts[0], filepath.FromSlash(cleanSub))
	targetAbs, err := filepath.Abs(target)
	if err != nil || !strings.HasPrefix(targetAbs, rootAbs+string(filepath.Separator)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	f, err := os.Open(targetAbs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, statErr := f.Stat()
	if statErr != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, filepath.Base(targetAbs), fi.ModTime(), f)
}
