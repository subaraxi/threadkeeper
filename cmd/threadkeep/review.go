// content review: a small local web UI for what collection holds -- thread
// archives from `content archive` and media saved from the browse page --
// showing each item, letting you file it into a folder or throw it away.
//
// It goes nowhere. Until 2026-08-19 this published into external reader: it wrote
// .md entries into the reader's content folder using the reader's front-matter and
// gaze-item conventions and copied media into the reader's own media/images, so
// the reader's Importer would pick them up. That is gone at the owner's request.
// collection is for this machine, nothing else reads it, and filing something now
// means moving it into a folder inside the storage where it stays encrypted.
//
// Reads and writes exactly two places, both inside CONTENT_SAVE_ROOT:
// threads/ and downloads/. Serves on 127.0.0.1 with a random port, no
// persistence of its own, and refuses anything outside those two roots.
package main

import (
	"bufio"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"encoding/base64"
)

type reviewItem struct {
	Kind       string // "thread", "media", or "capsule"
	MediaType  string // "image", "video", "thread", "capsule", or "other"
	Path       string // absolute path
	Title      string
	Date       string
	Folder     string // subfolder under its root, "" when it sits at the top
	Note       string // what the post said, if it was kept alongside
	CapsuleDir string // folder name under capsules/, for Kind == "capsule"
}

func runReview(argv []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { handleReviewIndex(w, r, home) })
	mux.HandleFunc("/move", func(w http.ResponseWriter, r *http.Request) { handleReviewMove(w, r, home) })
	mux.HandleFunc("/delete", func(w http.ResponseWriter, r *http.Request) { handleReviewDelete(w, r, home) })
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) { handleReviewDownload(w, r, home) })
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) { handleReviewFile(w, r, home) })

	if storageLocked(mediaRoot(home)) {
		fmt.Fprintln(os.Stderr, "warning: the storage path is not mounted, so there is nothing to "+
			"review — mount the storage path and reload the page")
	}
	fmt.Printf("content review -- open http://%s  (Ctrl+C to stop)\n", ln.Addr().String())
	if err := http.Serve(ln, mux); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// threadHeadingRe matches saveMarkdown()'s own first-line format (archive.go)
// -- "# /board/ #id: Title" -- so the review list and the assigned entry's
// title show the human title, not the raw heading line.
var threadHeadingRe = regexp.MustCompile(`^#\s+/\S+/\s+#\d+:\s*(.+)$`)
var savedDateRe = regexp.MustCompile(`\*\*Saved:\*\*\s*(\d{4}-\d{2}-\d{2})`)

func parseThreadTitle(text, fallback string) string {
	firstLine := strings.SplitN(text, "\n", 2)[0]
	if m := threadHeadingRe.FindStringSubmatch(firstLine); m != nil {
		return strings.TrimSpace(m[1])
	}
	t := strings.TrimSpace(strings.TrimPrefix(firstLine, "#"))
	if t == "" {
		return fallback
	}
	return t
}

func parseThreadDate(text string, fallback time.Time) string {
	if m := savedDateRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return fallback.UTC().Format("2006-01-02")
}

func threadsRoot(home string) string  { return filepath.Join(dataDir(home), "threads") }
func capsulesRoot(home string) string { return filepath.Join(dataDir(home), "capsules") }

func mediaRoot(home string) string {
	if v := os.Getenv("CONTENT_SAVE_ROOT"); v != "" {
		return filepath.Join(v, "downloads")
	}
	if s := loadUserSettings(home); s.SaveDir != "" {
		return filepath.Join(s.SaveDir, "downloads")
	}
	return filepath.Join(home, "Downloads/threadkeep")
}

func threadItems(home string) ([]reviewItem, error) {
	root := threadsRoot(home)
	var items []reviewItem
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // one unreadable entry shouldn't sink the whole scan
		}
		if info.IsDir() || filepath.Ext(path) != ".md" || info.Name() == "_index.md" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		text := string(data)
		items = append(items, reviewItem{
			Kind:      "thread",
			MediaType: "thread",
			Path:      path,
			Title:     parseThreadTitle(text, filepath.Base(path)),
			Date:      parseThreadDate(text, info.ModTime()),
		})
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	return items, err
}

func mediaItems(home string) ([]reviewItem, error) {
	root := mediaRoot(home)
	var items []reviewItem
	// Walk, not ReadDir -- the browse save button can now put a file in a
	// user-chosen subfolder (content_browse.go's /save "folder" field), same
	// as threadItems already handles archive.go's --category subfolders.
	// ReadDir alone silently skipped anything not directly at the top level
	// (found 2026-07-24: a file saved into a subfolder was invisible here,
	// no error, just never showed up).
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // one unreadable entry shouldn't sink the whole scan
		}
		if info.IsDir() {
			return nil
		}
		// A .md beside a picture is that picture's own text (see
		// writeCompanionText), not a separate thing to look at. It belongs on
		// the picture's tile, which is what companionNote does below -- listing
		// it as its own entry would double the length of the collection and
		// show a text file where a picture should be.
		if strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		mtype := "other"
		switch {
		case imageExts[ext]:
			mtype = "image"
		case videoExts[ext]:
			mtype = "video"
		}
		items = append(items, reviewItem{
			Kind:      "media",
			MediaType: mtype,
			Path:      path,
			Title:     info.Name(),
			Date:      info.ModTime().UTC().Format("2006-01-02"),
			Note:      companionNote(path),
		})
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	return items, err
}

func allReviewItems(home string) ([]reviewItem, error) {
	threads, err := threadItems(home)
	if err != nil {
		return nil, err
	}
	media, err := mediaItems(home)
	if err != nil {
		return nil, err
	}
	capsules, err := capsuleItems(home)
	if err != nil {
		return nil, err
	}
	items := append(threads, media...)
	items = append(items, capsules...)
	// Filled here rather than in each walker: both roots answer the same
	// question the same way, and the page needs to show where a thing already
	// is before you can sensibly decide to move it.
	for i := range items {
		if items[i].Kind == "capsule" {
			continue
		}
		root := mediaRoot(home)
		if items[i].Kind == "thread" {
			root = threadsRoot(home)
		}
		if rel, err := filepath.Rel(root, filepath.Dir(items[i].Path)); err == nil && rel != "." {
			items[i].Folder = rel
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Date > items[j].Date })
	return items, nil
}

// companionNote reads the words saved beside a picture, if any. Only the
// post's text -- the header writeCompanionText adds is provenance for reading
// the file directly, and repeating it on a tile that already shows the
// filename and date would be noise.
func companionNote(mediaPath string) string {
	base := strings.TrimSuffix(mediaPath, filepath.Ext(mediaPath))
	b, err := os.ReadFile(base + ".md")
	if err != nil {
		return ""
	}
	text := string(b)
	// Everything after the blank line that ends the front block.
	if i := strings.Index(text, "**Saved:**"); i >= 0 {
		if j := strings.Index(text[i:], "\n\n"); j >= 0 {
			text = text[i+j+2:]
		}
	}
	return strings.TrimSpace(text)
}

func encodeItemID(path string) string { return base64.RawURLEncoding.EncodeToString([]byte(path)) }

func decodeItemID(id string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(id)
	return string(b), err
}

// isUnderDataDir guards every decoded item ID from a POST body -- it's just a
// base64'd file path, so this confirms the path actually resolves inside one
// of the two real collection locations before any read/write/delete touches it.
func isUnderDataDir(home, path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	for _, root := range []string{threadsRoot(home), mediaRoot(home), capsulesRoot(home)} {
		rootAbs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if abs == rootAbs || strings.HasPrefix(abs, rootAbs+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func renderReviewHeader(home string) string {
	extra := ""
	if loadUserSettings(home).Theme == "light" {
		extra = reviewLightCSS
	}
	return strings.Replace(reviewPageHeader, "</style>", extra+"</style>", 1)
}

func handleReviewIndex(w http.ResponseWriter, r *http.Request, home string) {
	items, err := allReviewItems(home)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, renderReviewHeader(home))
	if r.URL.Path == "/saved" {
		fmt.Fprint(w, `<div class="saved-nav"><a href="/home">&larr; home</a> &middot; <a href="/radar">radar</a> &middot; <a href="/stats">stats</a> &middot; <a href="/settings">settings</a></div>`)
	}
	switch {
	case len(items) == 0 && storageLocked(mediaRoot(home)):
		// Distinguish the two ways this page can be empty. They look identical
		// and mean opposite things: one is "you have nothing saved", the other
		// is "everything you saved is right there, sealed".
		fmt.Fprint(w, `<p class="empty">the storage path is not mounted, so there is nothing to show.<br>`+
			`mount the storage path and reload — your saves are still there.</p>`)
	case len(items) == 0:
		fmt.Fprint(w, `<p class="empty">No saved items yet.</p>`)
		fmt.Fprint(w, noTextPanel(home, html.EscapeString(r.URL.Path), 0, 0))
	default:
		folders := reviewFolders(home)
		counts := map[string]int{"image": 0, "video": 0, "thread": 0, "capsule": 0}
		for _, it := range items {
			counts[it.MediaType]++
		}
		// The count is in its own span so a delete can decrement it in place.
		fmt.Fprintf(w, `<p class="count"><span id="count">%d</span> items · %d folders</p>`,
			len(items), len(folders))
		fmt.Fprintf(w, `<div class="filterbar" id="filterbar">
<div class="chips" role="group" aria-label="Filter by type">
  <button type="button" class="chip active" data-filter-type="all">All (%d)</button>
  <button type="button" class="chip" data-filter-type="image">Images (%d)</button>
  <button type="button" class="chip" data-filter-type="video">Videos (%d)</button>
  <button type="button" class="chip" data-filter-type="thread">Threads (%d)</button>
  <button type="button" class="chip" data-filter-type="capsule">Capsules (%d)</button>
</div>`, len(items), counts["image"], counts["video"], counts["thread"], counts["capsule"])
		if len(folders) > 0 {
			fmt.Fprint(w, `<div class="chips" role="group" aria-label="Filter by folder">
  <button type="button" class="chip active" data-filter-folder="*">All folders</button>
  <button type="button" class="chip" data-filter-folder="">Unfiled</button>`)
			for _, f := range folders {
				fmt.Fprintf(w, `<button type="button" class="chip" data-filter-folder="%s">%s</button>`,
					html.EscapeString(f), html.EscapeString(f))
			}
			fmt.Fprint(w, `</div>`)
		}
		fmt.Fprint(w, `<input type="search" id="saved-search" class="saved-search" placeholder="Search saved titles, notes, or folders..."></div>`)
		// Where a plain form post should land afterwards. The same handler
		// serves this page at "/" under `content review` and at "/saved"
		// inside browse, and only the request knows which one it is.
		back := html.EscapeString(r.URL.Path)
		plain, leftBehind := picturesWithoutText(home, items)
		noText := make(map[string]bool, len(plain))
		for _, p := range plain {
			noText[p] = true
		}
		fmt.Fprint(w, noTextPanel(home, back, len(plain), leftBehind))
		// One datalist for the whole page rather than one per tile: with
		// hundreds of items the repetition would dwarf the page itself.
		fmt.Fprint(w, `<datalist id="folders">`)
		for _, f := range folders {
			fmt.Fprintf(w, `<option value="%s">`, html.EscapeString(f))
		}
		fmt.Fprint(w, `</datalist><div class="grid">`)
		for _, it := range items {
			id := encodeItemID(it.Path)
			searchText := strings.ToLower(strings.TrimSpace(it.Title + " " + it.Note + " " + it.Folder + " " + it.Kind))
			mark := ""
			if noText[it.Path] {
				mark = ` data-notext="1"`
			}
			fmt.Fprintf(w, reviewRowTmpl, mark,
				html.EscapeString(it.MediaType),
				html.EscapeString(it.Folder),
				html.EscapeString(searchText),
				reviewThumb(it, id),
				html.EscapeString(it.Kind), folderTag(it.Folder),
				html.EscapeString(it.Title), html.EscapeString(it.Date),
				noteTag(it.Note), id, back, id, back, id, back)
		}
		fmt.Fprint(w, `</div>`)
	}
	fmt.Fprint(w, reviewPageFooter[:strings.LastIndex(reviewPageFooter, "</body>")]+selectUI+"</body></html>")
}

// Which extensions render inline comes from archive.go's imageExts and the
// videoExts below it -- the same two lists the archiver already decides with,
// rather than a third one here that would drift out of step with them.
//
// reviewThumb is the point of the page. Before this it listed filenames --
// "media1786538860509716.jpg" -- and asked you to choose between two
// categories and delete, without showing you the thing you were choosing
// about. You cannot review what you cannot see, so the list was really just an
// inventory. Now each item shows itself, and the buttons mean something.
//
// loading="lazy" is not a nicety at this size: there are hundreds of files
// here and several are megabytes, so fetching and decoding them all at once
// would stall the page on the very machine serving it.
func reviewThumb(it reviewItem, id string) string {
	if it.Kind == "capsule" && it.CapsuleDir != "" {
		href := "/capsule/view/" + html.EscapeString(it.CapsuleDir) + "/index.html"
		return fmt.Sprintf(`<a class="thumb thumb--text thumb--capsule" href="%s" target="_blank" rel="noopener">OFFLINE</a>`, href)
	}
	ext := strings.ToLower(filepath.Ext(it.Path))
	switch {
	case imageExts[ext]:
		return fmt.Sprintf(
			`<a class="thumb" href="/file?item=%s" data-lightbox="image" data-title="%s" data-date="%s" data-note="%s" target="_blank" rel="noopener">`+
				`<img src="/file?item=%s" loading="lazy" decoding="async" alt=""></a>`,
			id, html.EscapeString(it.Title), html.EscapeString(it.Date), html.EscapeString(it.Note), id)
	case videoExts[ext]:
		// preload="metadata" fetches enough for a first frame and duration,
		// not the whole file.
		return fmt.Sprintf(
			`<a class="thumb" href="/file?item=%s" data-lightbox="video" data-title="%s" data-date="%s" data-note="%s" target="_blank" rel="noopener">`+
				`<video src="/file?item=%s" preload="metadata" muted></video>`+
				`<span class="play">&#9654;</span></a>`,
			id, html.EscapeString(it.Title), html.EscapeString(it.Date), html.EscapeString(it.Note), id)
	default:
		label := strings.ToUpper(strings.TrimPrefix(ext, "."))
		if label == "" {
			label = "FILE"
		}
		return `<div class="thumb thumb--text">` + html.EscapeString(label) + `</div>`
	}
}

// handleReviewFile serves one saved file to the page's own <img>/<video> tags.
// The path arrives from the client, so it goes through the same isUnderDataDir
// check delete and assign already use -- the server is bound to localhost, but
// "only I can reach it" is not a reason to serve arbitrary paths off the disk.
//
// With ?dl=1 the same file comes back as a download instead of something the
// browser renders. Getting a copy out used to mean opening the picture in a
// tab and using the browser's own save dialogue, which is several steps and
// lands wherever that dialogue was last pointed. A link the browser treats as
// a download is one click and goes to Downloads.
func handleReviewFile(w http.ResponseWriter, r *http.Request, home string) {
	path, err := decodeItemID(r.URL.Query().Get("item"))
	if err != nil || !isUnderDataDir(home, path) {
		http.Error(w, "bad item", 400)
		return
	}
	if fi, statErr := os.Stat(path); statErr != nil || fi.IsDir() {
		http.Error(w, "not found", 404)
		return
	}
	if r.URL.Query().Get("dl") != "" {
		w.Header().Set("Content-Disposition",
			`attachment; filename="`+attachmentName(filepath.Base(path))+`"`)
	}
	http.ServeFile(w, r, path)
}

// attachmentName keeps a filename usable inside the quoted form of a
// Content-Disposition header. Board filenames are timestamps and thread
// archives are named from post numbers, so in practice nothing here needs
// escaping -- but the name reaches a header either way, and a quote or a
// newline in one is how a filename turns into a second header.
func attachmentName(name string) string {
	var b strings.Builder
	for _, c := range name {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('_')
		case c < 0x20 || c == 0x7f:
			b.WriteByte('_')
		default:
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "download"
	}
	return b.String()
}

// --- taking a copy out ----------------------------------------------------
//
// A web page cannot choose which folder a download lands in, and it cannot
// rename around a name already taken there -- the browser owns both, and the
// Save As dialogue offers to REPLACE rather than to number. That is why this
// is done here instead: the program is running on the same machine as the
// folders, so it can put the file exactly where it belongs under a name that
// is free, and the page only has to say it happened.
//
// Worth being plain about: the copy is unencrypted. Everything under
// CONTENT_SAVE_ROOT is inside the storage and readable only while it is
// unlocked; a copy in Pictures is an ordinary file on the real disk that
// survives locking the storage. That is what "in the file manager" means and it
// is what was asked for -- but it is the same shape as the leak of
// 2026-08-19, so it should be a decision rather than a surprise.

// xdgUserDir returns the user's configured folder for key ("PICTURES",
// "VIDEOS", "DOWNLOAD"), or ~/fallback when the desktop has not declared one.
// Reading user-dirs.dirs rather than assuming English folder names: on a
// French or German desktop these are Images and Vidéos, and writing to a
// hardcoded ~/Pictures would quietly create a second folder nobody looks in.
func xdgUserDir(home, key, fallback string) string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	f, err := os.Open(filepath.Join(base, "user-dirs.dirs"))
	if err != nil {
		return filepath.Join(home, fallback)
	}
	defer f.Close()

	want := "XDG_" + key + "_DIR="
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, want) {
			continue
		}
		v := strings.Trim(strings.TrimPrefix(line, want), `"`)
		v = strings.Replace(v, "$HOME", home, 1)
		v = filepath.Clean(v)
		// XDG_DESKTOP_DIR="$HOME/" is how a desktop says "no separate folder",
		// and honouring it literally would drop pictures in the home directory.
		if v == "" || v == "." || v == filepath.Clean(home) {
			break
		}
		return v
	}
	return filepath.Join(home, fallback)
}

// downloadDirFor picks where a copy lands, by what the file is: still images
// to Pictures, video to Videos -- and .gif to Videos as well, at the owner's
// instruction, because a gif is a clip he wants beside the webms rather than
// a picture. Anything else, a thread archive being the only case today, goes
// to Downloads rather than nowhere.
func downloadDirFor(home, path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case ext == ".gif" || videoExts[ext]:
		return xdgUserDir(home, "VIDEOS", "Videos")
	case imageExts[ext]:
		return xdgUserDir(home, "PICTURES", "Pictures")
	default:
		return xdgUserDir(home, "DOWNLOAD", "Downloads")
	}
}

// uniqueDownloadPath numbers a name that is taken: 123.jpg, then 123(2).jpg.
//
// Deliberately not uniquePath, which spells the same idea "123-2.jpg". That
// one names files INSIDE the storage, where the tool is the only writer; this
// one names files in folders a person and a file manager also use, so it uses
// the form both of those already produce.
func uniqueDownloadPath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for n := 2; n < 10000; n++ {
		candidate := fmt.Sprintf("%s(%d)%s", base, n, ext)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return "" // caller reports; ten thousand copies is not a naming problem
}

// copyOut copies one saved file into its folder and returns where it landed.
func copyOut(home, src string) (string, error) {
	dir := downloadDirFor(home, src)
	// Pictures is not normally inside a storage, but if someone has declared it
	// as one then writing there while it is locked is the leak all over again.
	if err := storageLockedErr(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dest := uniqueDownloadPath(filepath.Join(dir, filepath.Base(src)))
	if dest == "" {
		return "", fmt.Errorf("there are already thousands of copies of %s there",
			filepath.Base(src))
	}
	return dest, copyFileTo(src, dest)
}

// copyFileTo copies src to dest, which must not exist yet.
func copyFileTo(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	// Through a temporary file in the same folder, then rename. A copy that
	// fails halfway must leave nothing rather than a truncated picture that
	// looks like the real one -- which is exactly how the media cache started
	// serving 0-byte videos on 2026-08-19.
	//
	// CreateTemp's 0600 is kept rather than widened to 0644: this came out of
	// an encrypted storage, and the copy having to leave it is no reason for it
	// to also become readable to everything else on the machine.
	tmp, err := os.CreateTemp(filepath.Dir(dest), "download-*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func handleReviewDownload(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	switch r.FormValue("set") {
	case "notext", "selected":
		handleCopyOut(w, r, home, r.FormValue("set") == "selected")
		return
	case "putback":
		handlePutBack(w, r, home)
		return
	}
	path, err := decodeItemID(r.FormValue("item"))
	if err != nil || !isUnderDataDir(home, path) {
		http.Error(w, "bad item", 400)
		return
	}
	if fi, statErr := os.Stat(path); statErr != nil || fi.IsDir() {
		http.Error(w, "not found", 404)
		return
	}
	dest, err := copyOut(home, path)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// The page shows where it went and under what name. The name is the point
	// of answering at all: a second copy is deliberately NOT the same name,
	// and silently landing as 123(2).jpg would be its own small mystery.
	if r.FormValue("ajax") != "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, dest)
		return
	}
	http.Redirect(w, r, reviewBackTo(r), http.StatusSeeOther)
}

func handleReviewDelete(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	path, err := decodeItemID(r.FormValue("item"))
	if err != nil || !isUnderDataDir(home, path) {
		http.Error(w, "bad item", 400)
		return
	}
	// A locked storage has nothing in it to delete, so this cannot normally be
	// reached -- but "cannot normally be reached" is not a guarantee, and a
	// delete aimed at a locked storage would be removing something from the real
	// disk rather than from the encrypted view.
	if err := storageLockedErr(filepath.Dir(path)); err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	if isCapsuleIndexPath(home, path) {
		if err := os.RemoveAll(filepath.Dir(path)); err != nil && !os.IsNotExist(err) {
			http.Error(w, err.Error(), 500)
			return
		}
	} else {
		if imgs := threadImagesDir(path); imgs != "" {
			os.RemoveAll(imgs) // a thread's pictures go with the thread
		}
		// And a picture's own text goes with the picture; leaving it behind would
		// leave a note about something that is no longer there.
		if ext := filepath.Ext(path); ext != "" && !strings.EqualFold(ext, ".md") {
			os.Remove(strings.TrimSuffix(path, ext) + ".md")
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			http.Error(w, err.Error(), 500)
			return
		}
	}
	// The page deletes with fetch() and takes the tile away itself, so there is
	// nothing to redirect to. Without this the whole collection reloaded after
	// every single delete: hundreds of items refetched, and the scroll position
	// back at the top, so clearing out ten pictures meant scrolling back down
	// ten times.
	if r.FormValue("ajax") != "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, reviewBackTo(r), http.StatusSeeOther)
}

// reviewBackTo is where a form post returns to when the page's own JavaScript
// is not doing the work.
//
// It used to be "/" unconditionally. That is correct for `content review`,
// which serves the collection at "/" -- and wrong inside browse, where the
// collection is at /saved and "/" is the board list. Deleting one picture from
// the saved page therefore threw you out of the collection entirely.
//
// Whitelisted rather than reflected: this value arrives in a POST body, and
// redirecting to whatever a request asks for is an open redirect.
func reviewBackTo(r *http.Request) string {
	if r.FormValue("back") == "/saved" {
		return "/saved"
	}
	return "/"
}

// --- filing things away, locally ------------------------------------------
//
// This used to publish into external reader: the two buttons wrote a .md entry
// into ~/.local/share/external/content/based/<section> using the reader's own
// front-matter and gaze-item conventions, and copied media into the reader's
// media/images so its Importer would pick them up. Removed on 2026-08-19 at
// the owner's request -- collection is for this machine and nothing else reads it.
// About 170 lines went with it: assignThread, assignMedia, frontMatter, the
// markdown image-reference rewriting, and two hardcoded section names.
//
// What replaced it keeps the workflow and drops the destination. Filing an
// item now moves it into a folder INSIDE the storage, so it stays encrypted,
// stays on this machine, and stays visible on this same page. Folders are
// whatever you type; the two fixed sections were never the point, having
// somewhere to put things was.
//
// It also lands on paths /save already writes to -- content_browse.go's save
// form has had an optional `folder` field since 2026-07-24, and mediaItems
// walks subfolders. A folder made here and one made at save time are the same
// thing, which is why this needed no new concept.

// moveItem moves `path` into `folder` under whichever root it already lives
// in: media stays under downloads, a thread stays under threads. An empty
// folder moves it back up to that root.
func moveItem(home, path, folder string) error {
	root := mediaRoot(home)
	if strings.HasPrefix(path, threadsRoot(home)+string(filepath.Separator)) {
		root = threadsRoot(home)
	}
	dest := root
	if folder != "" {
		dest = filepath.Join(root, folder)
	}
	// Writing into the storage, so the same question everything else asks: is it
	// actually mounted. Without this, a move while locked would pull the file
	// out of the encrypted view and drop it on the real disk in the clear --
	// the original bug wearing a different hat.
	if err := storageLockedErr(dest); err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	if filepath.Clean(dest) == filepath.Dir(path) {
		return nil // already where it was asked to go
	}
	if filepath.Ext(path) != ".md" {
		_, err := moveMedia(path, dest)
		return err
	}
	target := uniquePath(filepath.Join(dest, filepath.Base(path)))
	// A thread archive owns a sibling "<postno>-images" directory. Move it
	// too, or the archive arrives in its new folder with every picture missing.
	if imgs := threadImagesDir(path); imgs != "" {
		if _, err := os.Stat(imgs); err == nil {
			if err := os.Rename(imgs, filepath.Join(dest, filepath.Base(imgs))); err != nil {
				return err
			}
		}
	}
	return os.Rename(path, target)
}

// threadImagesDir returns the "<postno>-images" directory archive.go writes
// beside a thread's markdown, or "" if `path` is not a thread archive.
func threadImagesDir(path string) string {
	if filepath.Ext(path) != ".md" {
		return ""
	}
	base := strings.TrimSuffix(filepath.Base(path), ".md")
	return filepath.Join(filepath.Dir(path), base+"-images")
}

// folderTag renders where an item currently sits, next to its kind. Empty for
// anything still at the top -- an "in: (none)" on most of the page would be
// noise, and the absence reads fine.
// noteTag shows what the post said, on the tile with the picture it said it
// about. That pairing is the whole reason the text is kept.
func noteTag(note string) string {
	if note == "" {
		return ""
	}
	return `<span class="note">` + html.EscapeString(note) + `</span>`
}

func folderTag(folder string) string {
	if folder == "" {
		return ""
	}
	return ` · <span class="folder">` + html.EscapeString(folder) + `</span>`
}

// reviewFolders lists folders that already exist under either root, so the
// page can offer them instead of making you retype a name exactly.
func reviewFolders(home string) []string {
	seen := map[string]bool{}
	for _, root := range []string{mediaRoot(home), threadsRoot(home)} {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !strings.HasSuffix(e.Name(), "-images") {
				seen[e.Name()] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func handleReviewMove(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	path, err := decodeItemID(r.FormValue("item"))
	if err != nil || !isUnderDataDir(home, path) {
		http.Error(w, "bad item", 400)
		return
	}
	// One flat label, no nested paths -- the same whitelist /save and
	// `archive --category` already apply, so a typed folder name can never
	// mean "../.." or an absolute path.
	folder := strings.TrimSpace(r.FormValue("folder"))
	if folder != "" && !isSafePathComponent(folder) {
		http.Error(w, "folder name can only contain letters, digits, - and _", 400)
		return
	}
	if err := moveItem(home, path, folder); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	http.Redirect(w, r, reviewBackTo(r), http.StatusSeeOther)
}

var videoExts = map[string]bool{".mp4": true, ".webm": true, ".mov": true, ".mkv": true, ".avi": true, ".m4v": true}

func uniquePath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d%s", base, n, ext)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}

const reviewPageHeader = `<!doctype html>
<html><head><meta charset="utf-8"><title>Saved collection</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
body { font-family: sans-serif; max-width: 1600px; margin: 1.5rem auto; padding: 0 1rem; background: #111; color: #eee; }
h1 { font-size: 1.2rem; color: #aaa; margin-bottom: 0.2rem; }
.count { color: #888; font-size: 0.85rem; margin: 0 0 1.2rem; }

/* auto-fill rather than a fixed column count: the window decides how many fit,
   which is what you want when the whole job is scanning a lot of pictures. */
.grid { display: grid; gap: 0.9rem; grid-template-columns: repeat(auto-fill, minmax(210px, 1fr)); }
.row { display: flex; flex-direction: column; background: #191919; border: 1px solid #2c2c2c; border-radius: 6px; overflow: hidden; }

.thumb { position: relative; display: block; height: 210px; background: #0b0b0b; }
.thumb img, .thumb video { width: 100%; height: 100%; object-fit: contain; display: block; }
.thumb--text { display: flex; align-items: center; justify-content: center; color: #666; font-size: 1.6rem; letter-spacing: .08em; }
.play { position: absolute; right: 0.5rem; bottom: 0.5rem; color: #eee; background: rgba(0,0,0,.65);
        border-radius: 3px; padding: 0.05rem 0.4rem; font-size: 0.8rem; }

.meta { display: flex; flex-direction: column; gap: 0.15rem; min-width: 0; padding: 0.5rem 0.6rem 0.35rem; }
.kind { font-size: 0.65rem; text-transform: uppercase; color: #777; letter-spacing: 0.05em; }
.title { font-size: 0.78rem; color: #bbb; overflow-wrap: anywhere; }
.date { font-size: 0.72rem; color: #777; }
/* The post's own words, under the picture they were said about. Clamped: the
   tile is for recognising something, not for reading it whole. */
.note { font-size: 0.75rem; color: #9aa8b5; line-height: 1.35; margin-top: 0.2rem;
        display: -webkit-box; -webkit-line-clamp: 4; -webkit-box-orient: vertical;
        overflow: hidden; }
.actions { display: flex; gap: 0.3rem; padding: 0 0.6rem 0.6rem; }
.actions form { display: contents; }
.actions button { cursor: pointer; flex: 1; padding: 0.35rem 0.2rem; font-size: 0.72rem; background: #222; color: #ddd; border: 1px solid #3a3a3a; border-radius: 4px; }
.actions button:hover { background: #2e2e2e; }
.actions input { flex: 1; min-width: 0; padding: 0.3rem 0.35rem; font-size: 0.72rem; background: #141414; color: #ddd; border: 1px solid #3a3a3a; border-radius: 4px; }
.actions input::placeholder { color: #666; }
.folder { color: #8ab4f8; }
.actions .danger { color: #f88; flex: 0 0 auto; padding: 0.35rem 0.55rem; }
/* Two rows of actions: move on its own, because its text field needs the
   width, then download and delete together. */
.actions:not(:last-child) { padding-bottom: 0.3rem; }
.actions button.done { color: #9d9; border-color: #2f5c2f; }
.actions button.bad { color: #f88; border-color: #5c2f2f; }
.row.going { opacity: 0.35; }
.empty { color: #888; padding: 3rem 0; text-align: center; line-height: 1.7; }
.empty code { background: #222; padding: 0.1rem 0.35rem; border-radius: 3px; color: #ddd; }
.saved-nav { font-size: 0.85rem; margin: 0 0 0.8rem; }
.saved-nav a { color: #8ab4f8; text-decoration: none; }
.saved-nav a:hover { text-decoration: underline; }
.filterbar { display: flex; flex-direction: column; gap: 0.5rem; margin: 0 0 1rem; }
.chips { display: flex; flex-wrap: wrap; gap: 0.35rem; }
.chip { cursor: pointer; background: #1c1c1c; color: #ccc; border: 1px solid #353535; border-radius: 999px; padding: 0.25rem 0.7rem; font-size: 0.78rem; }
.chip:hover { border-color: #8ab4f8; color: #fff; }
.chip.active { background: #1c3148; color: #dceeff; border-color: #4f86c6; }
.saved-search { max-width: 380px; background: #181818; color: #eee; border: 1px solid #3a3a3a; border-radius: 6px; padding: 0.4rem 0.65rem; font-size: 0.84rem; }
.row.hidden { display: none; }
.thumb--capsule { text-decoration: none; color: #8de0aa; background: #13241a; font-size: 1rem; font-weight: bold; }
.thumb--capsule:hover { background: #193123; }
#lightbox { display: none; position: fixed; inset: 0; z-index: 3000; background: rgba(0,0,0,0.92); flex-direction: column; align-items: center; justify-content: center; padding: 1.2rem; }
#lightbox.open { display: flex; }
/* On the window, not beside the picture, so they stay put whatever its size.
   The picture's own width leaves room for them. */
.lb-arrow { position: fixed; top: 50%; transform: translateY(-50%); z-index: 1; width: 3.5rem; height: 7rem; cursor: pointer; background: rgba(34,34,34,.85); color: #eee; border: 1px solid #444; border-radius: 8px; font-size: 1.8rem; }
.lb-arrow:hover { border-color: #8ab4f8; }
#lb-prev { left: 0.8rem; }
#lb-next { right: 0.8rem; }
.thumb:focus-visible { outline: 3px solid #8ab4f8; outline-offset: -3px; }
.bulk { margin: 0 0 1rem; font-size: 0.84rem; color: #bbb; }
.bulk summary { cursor: pointer; color: #8ab4f8; width: fit-content; }
.bulk p { margin: 0.4rem 0; }
.bulk button { cursor: pointer; padding: 0.4rem 0.9rem; background: #1c3148; color: #dceeff; border: 1px solid #4f86c6; border-radius: 5px; }
.bulk button:disabled { opacity: 0.5; cursor: default; }
#lb-stage { max-width: 92vw; max-height: 78vh; display: flex; align-items: center; justify-content: center; }
#lb-stage img, #lb-stage video { max-width: calc(100vw - 10rem); max-height: 78vh; object-fit: contain; border-radius: 6px; box-shadow: 0 6px 32px rgba(0,0,0,0.65); }
#lb-bar { margin-top: 0.75rem; max-width: 90vw; text-align: center; color: #ddd; font-size: 0.84rem; display: flex; flex-direction: column; gap: 0.25rem; align-items: center; }
#lb-note { color: #9eb4c9; font-size: 0.8rem; max-width: 720px; }
#lb-controls { display: flex; gap: 0.5rem; margin-top: 0.35rem; align-items: center; }
#lb-controls button, #lb-controls a { cursor: pointer; background: #222; color: #eee; border: 1px solid #444; border-radius: 5px; padding: 0.3rem 0.7rem; font-size: 0.8rem; text-decoration: none; }
#lb-controls button:hover, #lb-controls a:hover { border-color: #8ab4f8; }
</style></head><body>
<h1>Saved collection</h1>
`

const reviewLightCSS = `
body { background: #f6f7f9; color: #1b222c; }
h1, .count, .date, .kind { color: #5b6675; }
.row { background: #ffffff; border-color: #d6dce4; }
.thumb { background: #eceff3; }
.title { color: #1b222c; }
.note { color: #475569; }
.actions button, .chip { background: #eef1f5; color: #1b222c; border-color: #bfc8d4; }
.chip.active { background: #d9e8fc; color: #1858a8; border-color: #6b9ce6; }
.actions input, .saved-search { background: #ffffff; color: #1b222c; border-color: #bfc8d4; }
.saved-nav a, .folder, .bulk summary { color: #1858a8; }
.bulk { color: #475569; }
`

const reviewRowTmpl = `<div class="row"%s data-type="%s" data-folder="%s" data-search="%s">
  %s
  <div class="meta">
    <span class="kind">%s%s</span>
    <span class="title">%s</span>
    <span class="date">%s</span>
    %s
  </div>
  <div class="actions">
    <form method="post" action="/move">
      <input type="hidden" name="item" value="%s">
      <input type="hidden" name="back" value="%s">
      <input type="text" name="folder" list="folders" placeholder="folder" autocomplete="off">
      <button type="submit" title="move into this folder inside the storage">move</button>
    </form>
  </div>
  <div class="actions">
    <form method="post" action="/download" class="dlform">
      <input type="hidden" name="item" value="%s">
      <input type="hidden" name="back" value="%s">
      <button type="submit" title="copy into Pictures or Videos — a plain copy, outside the storage">download</button>
    </form>
    <form method="post" action="/delete" class="delform">
      <input type="hidden" name="item" value="%s">
      <input type="hidden" name="back" value="%s">
      <button type="submit" class="danger" title="delete">&#10005;</button>
    </form>
  </div>
</div>
`

// Delete the tile, not the page. The form still posts on its own if this
// script never runs -- handleReviewDelete redirects back to whichever page
// sent it -- so nothing here is load-bearing, it just spares a reload of a
// collection that is hundreds of pictures long.
const reviewPageFooter = `<div id="lightbox" role="dialog" aria-modal="true" aria-label="Media lightbox">
  <button type="button" class="lb-arrow" id="lb-prev" aria-label="Previous">&larr;</button>
  <button type="button" class="lb-arrow" id="lb-next" aria-label="Next">&rarr;</button>
  <div id="lb-stage"></div>
  <div id="lb-bar">
    <div id="lb-title"></div>
    <div id="lb-note"></div>
    <div id="lb-controls">
      <span id="lb-pos"></span>
      <a id="lb-raw" href="#" target="_blank" rel="noopener">Open file</a>
      <button type="button" id="lb-close">Close (Esc)</button>
    </div>
  </div>
</div>
<script>
(function () {
  var activeType = 'all';
  var activeFolder = '*';
  var searchQuery = '';

  function applyFilters() {
    var rows = document.querySelectorAll('.grid .row');
    var shown = 0;
    rows.forEach(function (row) {
      var okType = (activeType === 'all') || (row.dataset.type === activeType);
      var okFolder = (activeFolder === '*') || ((row.dataset.folder || '') === activeFolder);
      var okSearch = !searchQuery || ((row.dataset.search || '').indexOf(searchQuery) >= 0);
      var visible = okType && okFolder && okSearch;
      row.classList.toggle('hidden', !visible);
      if (!visible) row.classList.remove('sel'); // never act on what is not shown
      if (visible) shown++;
    });
    var n = document.getElementById('count');
    if (n) n.textContent = String(shown);
    document.dispatchEvent(new Event('savedchange'));
  }

  var fb = document.getElementById('filterbar');
  if (fb) {
    fb.addEventListener('click', function (e) {
      var btn = e.target.closest('.chip');
      if (!btn) return;
      if (btn.dataset.filterType !== undefined) {
        activeType = btn.dataset.filterType;
        fb.querySelectorAll('[data-filter-type]').forEach(function (b) { b.classList.toggle('active', b === btn); });
        applyFilters();
      } else if (btn.dataset.filterFolder !== undefined) {
        activeFolder = btn.dataset.filterFolder;
        fb.querySelectorAll('[data-filter-folder]').forEach(function (b) { b.classList.toggle('active', b === btn); });
        applyFilters();
      }
    });
    var inp = document.getElementById('saved-search');
    if (inp) {
      inp.addEventListener('input', function () {
        searchQuery = inp.value.trim().toLowerCase();
        applyFilters();
      });
    }
  }

  // Lightbox gallery for visible image & video items.
  var lb = document.getElementById('lightbox');
  var lbStage = document.getElementById('lb-stage');
  var lbTitle = document.getElementById('lb-title');
  var lbNote = document.getElementById('lb-note');
  var lbPos = document.getElementById('lb-pos');
  var lbRaw = document.getElementById('lb-raw');
  var lbItems = [];
  var lbIndex = -1;

  function visibleMediaThumbs() {
    var list = [];
    document.querySelectorAll('.grid .row:not(.hidden) a.thumb[data-lightbox]').forEach(function (a) {
      list.push(a);
    });
    return list;
  }

  function stopStageMedia() {
    var v = lbStage.querySelector('video');
    if (v) { try { v.pause(); } catch (_) {} }
    lbStage.innerHTML = '';
  }

  function showLightbox(idx) {
    if (!lbItems.length) return;
    lbIndex = (idx + lbItems.length) % lbItems.length;
    var a = lbItems[lbIndex];
    stopStageMedia();
    if (a.dataset.lightbox === 'video') {
      var vid = document.createElement('video');
      vid.src = a.getAttribute('href');
      vid.controls = true;
      vid.autoplay = true;
      lbStage.appendChild(vid);
    } else {
      var img = document.createElement('img');
      img.src = a.getAttribute('href');
      img.alt = a.dataset.title || '';
      lbStage.appendChild(img);
    }
    lbTitle.textContent = (a.dataset.title || '') + (a.dataset.date ? '  ·  ' + a.dataset.date : '');
    lbNote.textContent = a.dataset.note || '';
    lbPos.textContent = (lbIndex + 1) + ' / ' + lbItems.length;
    lbRaw.href = a.getAttribute('href');
    lb.classList.add('open');
  }

  // Left and Right on the page itself: step the focus from picture to picture.
  // Enter then opens the focused one, because it is a link.
  function moveSelection(e) {
    var step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
    if (!step || e.target.closest('input, textarea, select, video')) return;
    var list = visibleMediaThumbs();
    if (!list.length) return;
    var at = list.indexOf(document.activeElement);
    var next;
    if (at >= 0) {
      next = list[Math.min(list.length - 1, Math.max(0, at + step))];
    } else {
      // Nothing chosen yet: start with the first picture on the screen.
      next = list.find(function (a) { return a.getBoundingClientRect().top >= 0; }) || list[0];
    }
    e.preventDefault();
    next.focus({ preventScroll: true });
    next.scrollIntoView({ block: 'nearest' });
  }

  function closeLightbox() {
    stopStageMedia();
    lb.classList.remove('open');
    lbIndex = -1;
  }

  document.addEventListener('click', function (e) {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button === 1) return;
    var thumb = e.target.closest('a.thumb[data-lightbox]');
    if (thumb) {
      e.preventDefault();
      lbItems = visibleMediaThumbs();
      var idx = lbItems.indexOf(thumb);
      if (idx >= 0) showLightbox(idx);
    }
  });

  if (lb) {
    lb.addEventListener('click', function (e) {
      if (e.target === lb) closeLightbox();
    });
    document.getElementById('lb-prev').addEventListener('click', function () { showLightbox(lbIndex - 1); });
    document.getElementById('lb-next').addEventListener('click', function () { showLightbox(lbIndex + 1); });
    document.getElementById('lb-close').addEventListener('click', closeLightbox);
    document.addEventListener('keydown', function (e) {
      if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return; // Alt+Left is "back"
      if (!lb.classList.contains('open')) { moveSelection(e); return; }
      // The picture opened from still has the focus behind this one, so Enter
      // would jump back to it.
      if (e.key === 'Enter' && e.target.closest('a.thumb')) { e.preventDefault(); }
      if (e.key === 'Escape') { closeLightbox(); }
      else if (e.key === 'ArrowLeft') { e.preventDefault(); showLightbox(lbIndex - 1); }
      else if (e.key === 'ArrowRight') { e.preventDefault(); showLightbox(lbIndex + 1); }
    });
  }
})();
// Take the tiles of copied-out pictures away, and bring the numbers up to date.
function savedGone(r) {
  var gone = {};
  (r.gone || []).forEach(function (id) { gone[id] = true; });
  document.querySelectorAll('.grid .row').forEach(function (row) {
    if (gone[row.querySelector('input[name="item"]').value]) row.remove();
  });
  document.getElementById('count').textContent = document.querySelectorAll('.grid .row:not(.hidden)').length;
  var removed = document.getElementById('removed-count');
  if (!removed) return; // the panel is not on this page yet
  document.getElementById('notext-count').textContent = document.querySelectorAll('.row[data-notext]').length;
  removed.textContent = Number(removed.textContent) + (r.gone || []).length;
  document.getElementById('putback').hidden = removed.textContent === '0';
}
(function () {
  var form = document.getElementById('bulkform');
  if (!form || !document.getElementById('count')) return;
  form.addEventListener('submit', function (e) {
    e.preventDefault();
    var btn = form.querySelector('button');
    var out = document.getElementById('bulk-result');
    btn.disabled = true;
    out.textContent = 'Copying…';
    fetch('/download', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: 'set=notext&ajax=1'
    }).then(function (resp) {
      if (!resp.ok) return resp.text().then(function (t) { throw new Error(t.trim() || ('http ' + resp.status)); });
      return resp.json();
    }).then(function (r) {
      out.textContent = 'Copied ' + r.copied + '. Already there: ' + r.already + '.' +
        ' Taken off this page: ' + (r.gone || []).length + '.' +
        (r.failed ? ' Still here because of an error: ' + r.failed + ' (' + r.error + ')' : '');
      savedGone(r);
    }).catch(function (err) {
      out.textContent = 'Stopped: ' + ((err && err.message) || err);
    }).then(function () { btn.disabled = false; });
  });
})();
document.addEventListener('submit', function (e) {
  var form = e.target;
  if (!form.classList) return;
  var del = form.classList.contains('delform');
  var down = form.classList.contains('dlform');
  if (!del && !down) return;
  e.preventDefault();

  var row = form.closest('.row');
  var btn = form.querySelector('button');
  var label = btn.textContent;

  function fail(why) {
    if (row) row.classList.remove('going');
    btn.disabled = false;
    btn.textContent = label;
    btn.classList.add('bad');
    btn.title = (del ? 'not deleted: ' : 'not downloaded: ') + why;
  }

  // querySelector, and NOT a named lookup on form.elements.
  //
  // form.elements is an HTMLFormControlsCollection, which inherits item()
  // from HTMLCollection. A named lookup there is only visible when nothing on
  // the prototype chain already owns that name -- and "item" is owned. So it
  // returns the METHOD, .value on it is undefined, and URLSearchParams sends
  // the string "undefined": nine characters, an impossible length for base64,
  // so the server could not decode it and answered "bad item" on every
  // delete. Shipped 2026-09-04, caught the same day by driving this page in a
  // real browser, which is the only thing that could have caught it.
  var field = form.querySelector('input[name="item"]');
  if (!field || !field.value) {
    fail('this tile has no item id');
    return;
  }

  btn.disabled = true;
  btn.classList.remove('bad');
  if (del && row) row.classList.add('going');
  if (down) btn.textContent = '…';

  var body = new URLSearchParams();
  body.set('item', field.value);
  body.set('ajax', '1');

  fetch(del ? '/delete' : '/download', {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: body.toString()
  }).then(function (resp) {
    return resp.text().then(function (text) {
      if (!resp.ok) throw new Error(text.trim() || ('http ' + resp.status));
      return text.trim();
    });
  }).then(function (where) {
    if (del) {
      if (row) row.remove();
      document.dispatchEvent(new Event('savedchange'));
      var n = document.getElementById('count');
      if (n) n.textContent = Math.max(0, (parseInt(n.textContent, 10) || 0) - 1);
      var plain = document.getElementById('notext-count');
      if (plain) plain.textContent = document.querySelectorAll('.row[data-notext]').length;
      return;
    }
    // Which folder it went to, and under what name. The name matters: a
    // second copy of the same picture is deliberately not the same name, and
    // landing as 123(2).jpg without saying so is its own small mystery.
    var parts = where.split('/');
    var name = parts.pop();
    var folder = parts.pop() || '';
    btn.textContent = '✓ ' + folder;
    btn.classList.add('done');
    btn.title = 'saved as ' + name + '\n' + where;
    // Clickable again. A button that succeeds once and then goes dead cannot
    // take a second copy, and taking a second copy without overwriting the
    // first is the entire reason the numbering exists.
    btn.disabled = false;
  }).catch(function (err) {
    // Say what went wrong on the tile itself. Either of these silently doing
    // nothing is worse than failing loudly.
    fail((err && err.message) ? err.message : err);
  });
});
</script>
</body></html>`
