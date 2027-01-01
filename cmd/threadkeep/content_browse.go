// content browse: replaces the Tampermonkey userscript (userscript/
// 4chan-media-tools.user.js) with a native tool -- fetches threads/catalogs
// via the same JSON API archive.go already uses and serves a small local
// web page as the *only* display surface, rather than injecting script into
// the real site's own page. No per-site DOM to guess at (we generate our
// own simple HTML from structured JSON data), no browser extension to
// install/reinstall/go stale, nothing that needs devtools to debug --
// anything wrong here is a Go-side bug, reproducible and fixable without a
// remote machine's browser at all.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func runBrowse(argv []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	// No argument -> the curated 6-board home page. An explicit URL keeps
	// working exactly as before -- the home page is additive quick-access,
	// not a replacement for browsing anything else this tool supports.
	startPath := "/home"
	if len(argv) >= 1 {
		target := argv[0]
		if isNSFWURL(target) {
			fmt.Fprintf(os.Stderr, "error: %v\n", errNSFWURL)
			os.Exit(1)
		}
		// Decide the starting page the same way the CLI argument always
		// has -- try a thread URL first (parseThreadURL, archive.go), fall
		// back to a board/catalog URL. Once the server's running both
		// routes exist regardless of which one this resolves to; catalog
		// thread links lead straight into /thread on this same server, no
		// new process needed.
		if ref, terr := parseThreadURL(target, ""); terr == nil && ref.Board != "" && ref.ID != "" {
			u, _ := url.Parse(target)
			startPath = "/thread?" + threadQuery(u.Host, ref)
		} else if host, board, berr := parseBoardURL(target); berr == nil {
			startPath = "/catalog?host=" + url.QueryEscape(host) + "&board=" + url.QueryEscape(board)
		} else {
			fmt.Fprintf(os.Stderr, "error: %q doesn't look like a thread or board URL\n", target)
			os.Exit(1)
		}
	}

	// Said once at startup as well as shown in the UI, because this process
	// usually runs as a systemd service nobody is watching -- and a reboot is
	// precisely what leaves the storage locked while this keeps running. Not
	// fatal: browsing is still perfectly useful with saving switched off.
	if err := storageLockedErr(mediaRoot(home)); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
		fmt.Fprintln(os.Stderr, "warning: saving is disabled until then; "+
			"browsing and reading work as normal")
	}

	// Usage recording is browse-only: `content archive` from a terminal is a
	// different activity from sitting and reading, and folding them into one
	// number would make both meaningless.
	usageRec = newUsageRecorder(home)
	go usageRec.Run()

	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: refuseNSFWRedirect}
	// Media (images/video) is fundamentally larger and slower to fetch than
	// the JSON API calls above share this client's timeout with -- conflating
	// the two was a real bug (2026-07-24): on a slow upstream link, legitimate
	// media fetches were getting killed by the same 20s budget meant for
	// catalog/thread JSON, which should stay fast and fail fast. 120s covers
	// realistic media sizes with real headroom while still bounding a truly
	// stuck request. Also used for /save, which fetches the same kind of
	// files.
	mediaClient := mediaHTTPClient()

	// Once-a-day "is there a newer version?" notice. Its own client: one
	// small JSON request to api.github.com, nothing else. See updatecheck.go.
	go runUpdateChecks(&http.Client{Timeout: 15 * time.Second, CheckRedirect: refuseNSFWRedirect}, home)
	mediaCacheDir := filepath.Join(home, ".cache", "content-browse", "media")

	// Interactive one-off use (the default) keeps today's exact behavior --
	// a random localhost port, printed for you to open by hand, Ctrl+C to
	// stop. CONTENT_BROWSE_LISTEN overrides this for a persistent/LAN-
	// reachable deployment (e.g. "0.0.0.0:8090" for an always-on systemd
	// service) without adding a CLI flag for something only ever set once
	// per install (2026-07-23).
	ln, err := listenBrowse()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	interactive := os.Getenv("CONTENT_BROWSE_LISTEN") == ""

	mux := http.NewServeMux()
	srv := &http.Server{Handler: mux}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, startPath, http.StatusSeeOther)
	})
	mux.HandleFunc("/home", func(w http.ResponseWriter, r *http.Request) { handleBrowseHome(w, r, home) })
	mux.HandleFunc("/boards/add", func(w http.ResponseWriter, r *http.Request) { handleBoardsAdd(w, r, home) })
	mux.HandleFunc("/boards/remove", func(w http.ResponseWriter, r *http.Request) { handleBoardsRemove(w, r, home) })
	mux.HandleFunc("/boards/pack", func(w http.ResponseWriter, r *http.Request) { handleBoardsPack(w, r, home) })
	mux.HandleFunc("/open", func(w http.ResponseWriter, r *http.Request) { handleBrowseOpen(w, r, client, home) })
	mux.HandleFunc("/settings", func(w http.ResponseWriter, r *http.Request) { handleBrowseSettings(w, r, home) })
	mux.HandleFunc("/quit", func(w http.ResponseWriter, r *http.Request) {
		handleBrowseQuit(w, r, interactive, func() { _ = srv.Close() })
	})
	mux.HandleFunc("/radar", func(w http.ResponseWriter, r *http.Request) { handleBrowseRadar(w, r, client, home) })
	mux.HandleFunc("/radar/save", func(w http.ResponseWriter, r *http.Request) { handleBrowseRadarSave(w, r, home) })
	mux.HandleFunc("/thread", func(w http.ResponseWriter, r *http.Request) { handleBrowseThread(w, r, client, home) })
	mux.HandleFunc("/api/thread", func(w http.ResponseWriter, r *http.Request) { handleBrowseThreadAPI(w, r, client, home) })
	mux.HandleFunc("/catalog", func(w http.ResponseWriter, r *http.Request) { handleBrowseCatalog(w, r, client, home) })
	mux.HandleFunc("/blocklist", func(w http.ResponseWriter, r *http.Request) { handleBrowseBlocklist(w, r, home) })
	mux.HandleFunc("/allowlist", func(w http.ResponseWriter, r *http.Request) { handleBrowseAllowlist(w, r, home) })
	mux.HandleFunc("/ban", func(w http.ResponseWriter, r *http.Request) { handleBrowseBan(w, r, home) })
	mux.HandleFunc("/unsave", func(w http.ResponseWriter, r *http.Request) { handleBrowseUnsave(w, r, home) })
	mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) { handleBrowseStats(w, r, home) })
	mux.HandleFunc("/save", func(w http.ResponseWriter, r *http.Request) { handleBrowseSave(w, r, mediaClient, home) })
	mux.HandleFunc("/savetext", func(w http.ResponseWriter, r *http.Request) { handleBrowseSaveText(w, r, client, home) })
	mux.HandleFunc("/capsule", func(w http.ResponseWriter, r *http.Request) { handleBrowseCapsule(w, r, client, mediaClient, home) })
	mux.HandleFunc("/capsule/view/", func(w http.ResponseWriter, r *http.Request) { handleCapsuleView(w, r, home) })
	mux.HandleFunc("/img", func(w http.ResponseWriter, r *http.Request) { handleBrowseImg(w, r, mediaClient, mediaCacheDir) })
	// The saved collection, on the same server as the browsing. `content
	// review` still works and serves the identical pages; it just should not
	// be the ONLY way in, on a random port, from a second terminal.
	mux.HandleFunc("/saved", func(w http.ResponseWriter, r *http.Request) { handleReviewIndex(w, r, home) })
	mux.HandleFunc("/move", func(w http.ResponseWriter, r *http.Request) { handleReviewMove(w, r, home) })
	mux.HandleFunc("/delete", func(w http.ResponseWriter, r *http.Request) { handleReviewDelete(w, r, home) })
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) { handleReviewDownload(w, r, home) })
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) { handleReviewFile(w, r, home) })

	openURL := fmt.Sprintf("http://%s%s", ln.Addr().String(), startPath)
	fmt.Printf("content browse -- open %s  (Ctrl+C to stop)\n", openURL)
	if interactive {
		go openBrowser(openURL)
	}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// listenBrowse binds CONTENT_BROWSE_LISTEN when set (services and wrappers),
// or tries the friendly local port 127.0.0.1:8787 first for double-click runs
// so bookmarks keep working across restarts, falling back to any free port.
func listenBrowse() (net.Listener, error) {
	if v := os.Getenv("CONTENT_BROWSE_LISTEN"); v != "" {
		return net.Listen("tcp", v)
	}
	if ln, err := net.Listen("tcp", "127.0.0.1:8787"); err == nil {
		return ln, nil
	}
	return net.Listen("tcp", "127.0.0.1:0")
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func handleBrowseQuit(w http.ResponseWriter, r *http.Request, interactive bool, shutdown func()) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !interactive || !isLoopbackRemote(r.RemoteAddr) {
		http.Error(w, "quit is only available in local interactive mode", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>threadkeep stopped</title><style>body{font-family:sans-serif;max-width:520px;margin:4rem auto;padding:1rem;background:#111;color:#eee;text-align:center}p{color:#aaa}</style></head><body><h1>Threadkeep stopped</h1><p>You can safely close this browser tab.</p></body></html>`)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if shutdown != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			shutdown()
		}()
	}
}

// --- query-string <-> ThreadRef ------------------------------------------

func threadQuery(host string, ref ThreadRef) string {
	v := url.Values{"host": {host}, "board": {ref.Board}, "id": {ref.ID}}
	return v.Encode()
}

// refFromRequest reconstructs a ThreadRef from ?host=&board=&id= by
// building the same URL shape parseThreadURL (archive.go) already
// understands and feeding it straight back through that one function --
// rather than re-deriving fourchanHosts/shape branching a second time here,
// this guarantees identical behavior to a freshly-typed thread URL. Shape
// defaults to "res" for non-4chan hosts (catalog.json doesn't say which
// shape a given vichan-family site prefers; "res" matches the dominant
// convention across the ~125-site list, same acknowledged best-effort as
// archive.go's own catalog-URL guess for non-4chan boardIndexToCatalogUrl).
func refFromRequest(r *http.Request) (ThreadRef, error) {
	host, board, id := r.URL.Query().Get("host"), r.URL.Query().Get("board"), r.URL.Query().Get("id")
	if host == "" || board == "" || id == "" {
		return ThreadRef{}, fmt.Errorf("missing host/board/id")
	}
	shape := "thread"
	if !fourchanHosts[host] {
		shape = "res"
	}
	full := fmt.Sprintf("https://%s/%s/%s/%s", host, board, shape, id)
	if shape == "res" {
		full += ".html"
	}
	return parseThreadURL(full, "")
}

// --- home page ---------------------------------------------------------

// renderNavBar is shown on every page (home, catalog, thread) -- quick
// one-click switching between the 6 curated boards is the whole point of
// the home page existing, so it stays reachable everywhere, not just from
// home itself.
func renderNavBar(home string) string {
	var b strings.Builder
	b.WriteString(`<nav class="boardnav"><a href="/home">home</a>`)
	for _, cb := range resolvedBoards(home) {
		q := "host=" + url.QueryEscape(cb.Host) + "&board=" + url.QueryEscape(cb.Slug)
		fmt.Fprintf(&b, ` &middot; <a href="/catalog?%s">/%s/</a>`, q, html.EscapeString(cb.Slug))
	}
	b.WriteString(` &middot; <a href="/saved">saved</a>`)
	b.WriteString(` &middot; <a href="/radar">radar</a>`)
	b.WriteString(` &middot; <a href="/stats">stats</a>`)
	b.WriteString(` &middot; <a href="/settings">settings</a>`)
	b.WriteString(renderUsagePill())
	b.WriteString(`<form class="urlbar" method="post" action="/open"><input type="text" name="target" placeholder="board (mu) or paste URL..."><button type="submit" name="action" value="open">Open</button><button type="submit" name="action" value="archive" title="Save this thread offline">Save</button></form>`)
	b.WriteString("</nav>\n")
	b.WriteString(renderRateLimitBanner())
	b.WriteString(renderStorageBanner())
	return b.String()
}

func renderRateLimitBanner() string {
	d := gate.coolingFor()
	if d <= 0 {
		return ""
	}
	return fmt.Sprintf(`<div class="storage-banner">the board is refusing requests `+
		`(rate limit) — pictures already saved still load, new ones resume in about %ds. `+
		`nothing is broken.</div>`+"\n", int(d.Seconds()+0.5))
}

func renderStorageBanner() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if !storageLocked(mediaRoot(home)) {
		return ""
	}
	return `<div class="storage-banner">storage path is not mounted — saving is off. ` +
		`(browsing and reading are unaffected)</div>` + "\n"
}

func handleBrowseHome(w http.ResponseWriter, r *http.Request, home string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, renderBrowseHead(home))
	fmt.Fprint(w, renderNavBar(home))
	fmt.Fprint(w, `<div class="topbar"><span class="title">threadkeep</span></div>`)
	fmt.Fprint(w, renderUpdateNotice(home))
	if msg := r.URL.Query().Get("msg"); msg != "" {
		fmt.Fprintf(w, `<div class="notice-ok">%s</div>`, html.EscapeString(msg))
	}
	if errMsg := r.URL.Query().Get("err"); errMsg != "" {
		fmt.Fprintf(w, `<div class="notice-err">%s</div>`, html.EscapeString(errMsg))
	}

	envManaged := strings.TrimSpace(os.Getenv("CONTENT_BOARDS")) != ""
	boards := resolvedBoards(home)
	fmt.Fprint(w, `<div class="board-grid">`)
	for _, cb := range boards {
		q := "host=" + url.QueryEscape(cb.Host) + "&board=" + url.QueryEscape(cb.Slug)
		hostLabel := ""
		if cb.Host != "boards.4chan.org" {
			hostLabel = `<span class="board-host">` + html.EscapeString(cb.Host) + `</span>`
		}
		rmBtn := ""
		if !envManaged {
			rmBtn = fmt.Sprintf(`<form method="post" action="/boards/remove"><input type="hidden" name="host" value="%s"><input type="hidden" name="slug" value="%s"><button type="submit" class="board-rm" title="Remove /%s/">&times;</button></form>`,
				html.EscapeString(cb.Host), html.EscapeString(cb.Slug), html.EscapeString(cb.Slug))
		}
		fmt.Fprintf(w, `<div class="board-tile">%s<a class="board-card" href="/catalog?%s"><span class="board-slug">/%s/</span>%s</a></div>`,
			rmBtn, q, html.EscapeString(cb.Slug), hostLabel)
	}
	fmt.Fprint(w, `</div>`)

	if !envManaged {
		fmt.Fprint(w, `<div class="home-panel"><h2>Add any board or site URL</h2>
<form class="add-form" method="post" action="/boards/add">
<input type="text" name="board" placeholder="Type a board like an, mu, p, lit — or paste any board URL">
<button type="submit">+ Add board</button>
</form></div>`)

		settings := loadUserSettings(home)
		_, customized := loadUserBoards(home)
		openAttr := ""
		if !settings.PacksDismissed && (!customized || len(boards) == 0) {
			openAttr = " open"
		}
		fmt.Fprintf(w, `<details class="home-panel"%s><summary><strong>Starter packs</strong> (one-click board collections)</summary><div class="pack-grid">`, openAttr)
		for _, p := range starterPacks {
			slugs := make([]string, 0, len(p.Boards))
			for _, b := range p.Boards {
				slugs = append(slugs, "/"+b.Slug+"/")
			}
			fmt.Fprintf(w, `<div class="pack-card"><strong>%s</strong><small>%s (%s)</small><form method="post" action="/boards/pack"><input type="hidden" name="pack" value="%s"><button type="submit" class="pack-btn">Add pack</button></form></div>`,
				html.EscapeString(p.Title), html.EscapeString(p.Desc), html.EscapeString(strings.Join(slugs, " ")), html.EscapeString(p.ID))
		}
		fmt.Fprint(w, `</div><div class="pack-actions"><form method="post" action="/boards/pack"><input type="hidden" name="pack" value="clear"><button type="submit" class="pack-btn pack-btn--muted">Start empty</button></form><form method="post" action="/boards/pack"><input type="hidden" name="pack" value="dismiss"><button type="submit" class="pack-btn pack-btn--muted">Hide packs</button></form></div></details>`)
	}

	fmt.Fprint(w, renderFocusTimerFooter(home))
	fmt.Fprint(w, browsePageFooterPlain)
}

// --- thread view -----------------------------------------------------------

func handleBrowseThread(w http.ResponseWriter, r *http.Request, client *http.Client, home string) {
	ref, err := refFromRequest(r)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	usageRec.Touch(ref.Board, ref.ID)
	body, err := fetchThread(client, ref)
	if err != nil {
		http.Error(w, "fetching thread: "+err.Error(), 502)
		return
	}
	posts, err := extractPosts(body)
	if err != nil || len(posts) == 0 {
		http.Error(w, "couldn't parse thread", 502)
		return
	}

	op := posts[0]
	title := html.EscapeString(oneLine(stripHTML(op.Sub)))
	if title == "" {
		title = fmt.Sprintf("#%d", op.No)
	}
	lastNo := posts[len(posts)-1].No

	settings := loadUserSettings(home)
	autoplay := settings.autoplayEnabled()
	hl := computeThreadHighlights(posts)
	var topBtns strings.Builder
	if hl.HighlightCount < hl.TotalCount {
		fmt.Fprintf(&topBtns, `<button type="button" id="highlights-toggle" class="topbtn" data-highlights="%d" data-total="%d" title="Show only the OP, most-replied, and most substantive posts">Highlights only (%d/%d)</button>`,
			hl.HighlightCount, hl.TotalCount, hl.HighlightCount, hl.TotalCount)
	}
	fmt.Fprintf(&topBtns, `<button type="button" id="capsule-btn" class="topbtn" title="Save complete self-contained offline HTML + media folder">Keep offline</button>`)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, renderBrowseHead(home))
	fmt.Fprint(w, renderNavBar(home))
	fmt.Fprint(w, renderFolderDatalist(home))
	fmt.Fprintf(w, browseThreadTopbarTmpl, title, topBtns.String(),
		html.EscapeString(r.URL.Query().Get("host")),
		html.EscapeString(ref.Board),
		html.EscapeString(ref.ID))
	saved := savedNames(home)
	for _, p := range posts {
		ph := hl.ByNo[p.No]
		fmt.Fprint(w, renderPostWithOpts(ref, p, saved, postRenderOpts{
			Autoplay:  autoplay,
			Highlight: ph.Highlight,
			Replies:   ph.Replies,
		}))
	}
	if !settings.autoRefreshEnabled() {
		fmt.Fprint(w, `<script>window.TK_NO_POLL=true;</script>`)
	}
	fmt.Fprint(w, renderFocusTimerFooter(home))
	fmt.Fprintf(w, browseThreadFooterTmpl, r.URL.Query().Get("host"), ref.Board, ref.ID, lastNo)
}

// handleBrowseThreadAPI backs the polling JS in browseThreadHeader: returns
// only posts numbered after ?since=, pre-rendered as an HTML fragment, so
// all rendering logic stays in Go (one implementation, not one in Go and a
// second reimplemented in JS) and the client just appends whatever comes
// back.
func handleBrowseThreadAPI(w http.ResponseWriter, r *http.Request, client *http.Client, home string) {
	ref, err := refFromRequest(r)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	// active=1 means the tab was in front AND touched recently -- see the
	// poll loop. A poll that isn't active still refreshes the thread, it
	// just doesn't count as reading.
	if r.URL.Query().Get("active") == "1" {
		usageRec.Touch(ref.Board, ref.ID)
	}

	body, err := fetchThread(client, ref)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	posts, err := extractPosts(body)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}

	saved := savedNames(home)
	autoplay := loadUserSettings(home).autoplayEnabled()
	var frag strings.Builder
	last := since
	for _, p := range posts {
		if p.No <= since {
			continue
		}
		frag.WriteString(renderPostWithOpts(ref, p, saved, postRenderOpts{
			Autoplay: autoplay,
			Live:     true,
		}))
		if p.No > last {
			last = p.No
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]any{
		"html": frag.String(), "lastNo": last,
		// Piggybacked on the poll that already runs every 10s rather than a
		// second timer hitting a second endpoint.
		"todaySecs":   usageRec.Today().Seconds,
		"sessionSecs": usageRec.SessionSeconds(ref.Board, ref.ID),
		"avgSecs":     usageRec.AverageSeconds(14),
	})
}

// renderUsagePill is the whole of the "push back" feature, and it pushes back
// by doing nothing except being visible. No limit, no block, no nagging: the
// number is simply always on screen while you read, so not knowing stops being
// an option. Any change is then yours to make.
//
// Today's figure is shown against your recent average because the raw number
// means nothing alone -- "2h 14m" only reads as a lot or a little next to
// "usually 1h 20m".
func renderUsagePill() string {
	if usageRec == nil {
		return ""
	}
	today := usageRec.Today().Seconds
	avg := usageRec.AverageSeconds(14)
	txt := usageFmtDuration(today) + " today"
	if avg > 0 {
		txt += " &middot; usually " + usageFmtDuration(avg)
	}
	return `<span class="usage-pill" id="usage-pill">` + txt + `</span>`
}

func renderPostBody(com string) string {
	text := stripHTML(com)
	escaped := html.EscapeString(text)
	return strings.ReplaceAll(escaped, "\n", "<br>\n")
}

// savedNames is the set of media filenames already in the storage, by base name.
//
// 4chan names every file by its upload timestamp, which is unique across the
// whole site, so the base name alone identifies a picture -- no need to know
// which folder it was filed into. That is what makes "have I saved this?"
// answerable at all.
//
// Walks on each page render rather than caching: a few hundred names off a
// local SSD costs nothing next to fetching the thread itself, and a stale
// cache here would show "save" on something already saved, which is the exact
// confusion this is meant to remove.
func savedNames(home string) map[string]bool {
	out := map[string]bool{}
	roots := []string{mediaRoot(home), filepath.Join(dataDir(home), "posts")}
	for _, root := range roots {
		filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() {
				return nil
			}
			out[fi.Name()] = true
			return nil
		})
	}
	return out
}

// postTextName is the filename a post's text is saved under. Board and thread
// are in it so the same post number on two boards can never collide.
func postTextName(board, thread string, no uint64) string {
	return fmt.Sprintf("%s-%s-%d.md", board, thread, no)
}

type postRenderOpts struct {
	Autoplay  bool
	Highlight bool
	Live      bool
	Replies   int
}

func renderPostMedia(ref ThreadRef, p Post, saved map[string]bool) string {
	return renderPostMediaWithOpts(ref, p, saved, false)
}

func renderPostMediaWithOpts(ref ThreadRef, p Post, saved map[string]bool, autoplay bool) string {
	var b strings.Builder
	for _, im := range postMedia(p) {
		u := imageURL(ref, im)
		name := fmt.Sprintf("%d%s", im.Tim, im.Ext)
		// Proxied through our own /img endpoint rather than hotlinked
		// directly at i.4cdn.org -- the save button already worked (it's
		// this program's own HTTP client fetching server-side), but a plain
		// <img src="https://i.4cdn.org/..."> is fetched by the *browser*
		// itself, with a Referer header pointing at 127.0.0.1 instead of
		// 4chan's own domain -- CDN hotlink protection blocks exactly that,
		// confirmed live (save worked, inline images didn't, on the host
		// 5). Routing through /img means the browser only ever talks to
		// this server, which is the one making the real outbound request.
		proxied := "/img?url=" + url.QueryEscape(u)

		// Full size, always. Thumbnails were tried on 2026-08-26 and removed
		// the same day at the owner's instruction: they are much cheaper on a
		// slow link, and they are not what he wants to look at. Speed is not
		// worth changing what the tool shows him.
		//
		// The thumbnail URL is still used below, as a video's poster frame.
		thumb := postThumbURL(ref, im)
		tag := fmt.Sprintf(`<img src="%s" loading="lazy">`, html.EscapeString(proxied))
		if videoFileExts[strings.ToLower(im.Ext)] {
			// preload="none" by default so opening a thread with many videos
			// does not saturate a slow link. When the user opts in via
			// /settings (autoplay_video), muted looping autoplay is enabled.
			poster := ""
			if thumb != "" {
				poster = fmt.Sprintf(` poster="/img?url=%s"`, html.EscapeString(url.QueryEscape(thumb)))
			}
			if autoplay {
				tag = fmt.Sprintf(`<video src="%s"%s controls autoplay muted loop playsinline preload="metadata"></video>`,
					html.EscapeString(proxied), poster)
			} else {
				tag = fmt.Sprintf(`<video src="%s"%s controls preload="none"></video>`,
					html.EscapeString(proxied), poster)
			}
		}
		// BOTH states are rendered, and CSS shows one. The alternative --
		// building the save controls in JavaScript after an unsave -- means
		// keeping the url, name, board, thread and post number somewhere to
		// rebuild them from, which is what the markup already is.
		state := "unsaved"
		if saved[name] {
			state = "saved"
		}
		// board/thread ride along so a save can be attributed to where it
		// came from -- without them "saves per board" isn't computable at all.
		fmt.Fprintf(&b, `<div class="media">%s<span class="saverow" data-state="%s">`+
			`<input type="text" class="folder" list="folder-suggestions" placeholder="folder (optional)">`+
			`<button class="savebtn" data-url="%s" data-name="%s" data-board="%s" data-thread="%s" data-no="%d">save</button>`+
			`<button class="unsavebtn saved" data-name="%s" title="remove it from the storage">saved</button>`+
			`</span></div>`,
			tag, state, html.EscapeString(u), html.EscapeString(name),
			html.EscapeString(ref.Board), html.EscapeString(ref.ID), p.No,
			html.EscapeString(name))
	}
	return b.String()
}

// renderSaveText is the "keep what anon wrote" button -- the alternative to
// screenshotting a post to keep its words. Saves the text itself, which is
// searchable, weighs nothing next to an image, and does not go blurry.
func renderSaveText(ref ThreadRef, p Post, saved map[string]bool) string {
	if strings.TrimSpace(stripHTML(p.Com)) == "" {
		return "" // nothing said; nothing to keep
	}
	name := postTextName(ref.Board, ref.ID, p.No)
	state := "unsaved"
	if saved[name] {
		state = "saved"
	}
	return fmt.Sprintf(
		`<span class="saverow textrow" data-state="%s">`+
			`<button class="textbtn" data-board="%s" data-thread="%s" data-no="%d">save text</button>`+
			`<button class="unsavebtn saved" data-name="%s" title="remove it from the storage">text saved</button>`+
			`</span>`,
		state, html.EscapeString(ref.Board), html.EscapeString(ref.ID), p.No,
		html.EscapeString(name))
}

func renderPost(ref ThreadRef, p Post, saved map[string]bool) string {
	return renderPostWithOpts(ref, p, saved, postRenderOpts{})
}

func renderPostWithOpts(ref ThreadRef, p Post, saved map[string]bool, opts postRenderOpts) string {
	var attrs strings.Builder
	if opts.Highlight {
		attrs.WriteString(` data-highlight="1"`)
	}
	if opts.Live {
		attrs.WriteString(` data-live="1"`)
	}
	badge := ""
	if opts.Replies == 1 {
		badge = ` <span class="reply-badge">1 reply</span>`
	} else if opts.Replies > 1 {
		badge = fmt.Sprintf(` <span class="reply-badge">%d replies</span>`, opts.Replies)
	}
	return fmt.Sprintf(browsePostTmpl, p.No, attrs.String(), p.No, fmtDate(p.Time),
		badge+renderSaveText(ref, p, saved),
		renderPostMediaWithOpts(ref, p, saved, opts.Autoplay), renderPostBody(p.Com))
}

// folderSuggestions lists the existing single-level subfolders under the
// save destination (mediaRoot, review.go) -- purely for the save form's
// <datalist> autocomplete, so a folder you've already used once is a
// one-click pick instead of retyped by hand every time. Best-effort: an
// unreadable/missing root just means no suggestions, not an error.
func folderSuggestions(home string) []string {
	entries, err := os.ReadDir(mediaRoot(home))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

func renderFolderDatalist(home string) string {
	var b strings.Builder
	b.WriteString(`<datalist id="folder-suggestions">`)
	for _, name := range folderSuggestions(home) {
		fmt.Fprintf(&b, `<option value="%s">`, html.EscapeString(name))
	}
	b.WriteString(`</datalist>`)
	return b.String()
}

// --- catalog view ----------------------------------------------------------

func handleBrowseCatalog(w http.ResponseWriter, r *http.Request, client *http.Client, home string) {
	host, board := r.URL.Query().Get("host"), r.URL.Query().Get("board")
	if host == "" || board == "" {
		http.Error(w, "missing host/board", 400)
		return
	}
	if isNSFWSlug(board) {
		http.Error(w, errNSFWBoard(board).Error(), http.StatusForbidden)
		return
	}

	usageRec.Catalog(board)

	threads, err := fetchCatalog(client, host, board)
	if err != nil {
		http.Error(w, "fetching catalog: "+err.Error(), 502)
		return
	}
	blocklist, err := loadBlocklist(home)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// Every board's entries, applying to every board. See blockedWords.
	words := blockedWords(blocklist)

	// This board's allowlist, if it has one. Per board, unlike the blocklist:
	// see allowlistPath.
	allowAll, err := loadAllowlist(home)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	allowed := allowAll[board]

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, renderBrowseHead(home))
	fmt.Fprint(w, renderNavBar(home))
	fmt.Fprintf(w, browseCatalogTopbarTmpl, html.EscapeString(board),
		html.EscapeString(host), html.EscapeString(board),
		html.EscapeString(strings.Join(words, ", ")),
		html.EscapeString(host), html.EscapeString(board),
		html.EscapeString(strings.Join(allowed, "\n")))

	fmt.Fprint(w, `<div class="catalog-grid">`)
	shown, blocked := 0, 0
	for _, t := range threads {
		// An allowlist, where a board has one, decides what is even a
		// candidate; the blocklist then still removes from what is left. So a
		// title can be allowed and banned, and banned wins -- which is the
		// order that lets you keep a general and still drop one instance of it.
		if len(allowed) > 0 && !matchesAny(t.Sub, t.Com, allowed) {
			blocked++
			continue
		}
		if isBlocked(t.Sub, t.Com, words) {
			blocked++
			continue
		}
		shown++
		title := oneLine(stripHTML(t.Sub))
		if title == "" {
			title = utf8SafeTruncate(oneLine(stripHTML(t.Com)), 80)
		}
		if title == "" {
			title = fmt.Sprintf("#%d", t.No)
		}
		q := threadQuery(host, ThreadRef{Board: board, ID: fmt.Sprintf("%d", t.No)})
		// A text-only OP (no image at all) used to just omit the <img>
		// entirely, leaving that card visibly shorter than the rest of the
		// grid -- always reserving the same 160px slot, placeholder or not,
		// keeps every card the same height regardless of content.
		thumb := `<div class="cnoimg">no image</div>`
		if tu := catalogThumbURL(host, board, t); tu != "" {
			thumb = fmt.Sprintf(`<img src="/img?url=%s" loading="lazy">`, html.EscapeString(url.QueryEscape(tu)))
		}
		fmt.Fprintf(w, browseCatalogCardTmpl,
			html.EscapeString(host), html.EscapeString(board), fmt.Sprintf("%d", t.No),
			html.EscapeString(title), q, thumb,
			html.EscapeString(title), t.Replies)
	}
	fmt.Fprint(w, `</div>`)
	fmt.Fprintf(w, browseCatalogFooter, shown, blocked)
}

func handleBrowseBlocklist(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	host, board := r.FormValue("host"), r.FormValue("board")
	if board == "" {
		http.Error(w, "missing board", 400)
		return
	}
	var words []string
	for _, w := range strings.Split(r.FormValue("words"), ",") {
		w = strings.ToLower(strings.TrimSpace(w))
		if w != "" {
			words = append(words, w)
		}
	}

	// One list, replacing whatever was there. The form shows the whole list
	// and submits the whole list, so writing a single key -- rather than
	// merging into per-board ones -- is what keeps the file saying exactly
	// what the page said. Any older per-board keys are folded in by
	// blockedWords when the form is drawn, so nothing is dropped by this.
	blocklist := map[string][]string{}
	if len(words) > 0 {
		blocklist[blocklistGlobalKey] = words
	}
	if err := saveBlocklist(home, blocklist); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	http.Redirect(w, r, "/catalog?host="+url.QueryEscape(host)+"&board="+url.QueryEscape(board), http.StatusSeeOther)
}

// handleBrowseAllowlist replaces this board's "show only these" list. One
// title per line rather than comma-separated: real thread titles contain
// commas ("/vent/ - VENT & HELP THREAD", "Brit / UK thread"), and splitting on
// them would quietly cut entries in half.
func handleBrowseAllowlist(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	host, board := r.FormValue("host"), r.FormValue("board")
	if board == "" {
		http.Error(w, "missing board", 400)
		return
	}
	var titles []string
	for _, line := range strings.Split(r.FormValue("titles"), "\n") {
		if t := strings.TrimSpace(line); t != "" && blockNormalize(t) != " " {
			titles = append(titles, t)
		}
	}

	all, err := loadAllowlist(home)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if len(titles) == 0 {
		delete(all, board) // no list means no filtering, not "allow nothing"
	} else {
		all[board] = titles
	}
	if err := saveAllowlist(home, all); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	http.Redirect(w, r, "/catalog?host="+url.QueryEscape(host)+"&board="+url.QueryEscape(board),
		http.StatusSeeOther)
}

// --- save ------------------------------------------------------------------

const maxSaveBytes = 50 << 20 // more generous than archive.go's maxImageBytes -- browse saves video too

func downloadForSave(client *http.Client, mediaURL string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, mediaURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "content-ext/1.0")
	resp, err := fetchMedia(client, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		// Say what it means and what to do, rather than "http 429". Nothing
		// is wrong with the file or the storage -- the board is asking for a
		// pause, and the picture is still there afterwards.
		wait := gate.coolingFor()
		if wait <= 0 {
			wait = mediaDefaultCooldown
		}
		return nil, fmt.Errorf("the board is rate-limiting us — wait about %ds and try again",
			int(wait.Seconds()+0.5))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxSaveBytes))
}

func sanitizeFilename(name string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
}

var mediaContentTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp",
	".jfif": "image/jpeg", ".avif": "image/avif",
	".webm": "video/webm", ".mp4": "video/mp4", ".mov": "video/quicktime",
	".avi": "video/x-msvideo", ".m4v": "video/mp4",
}

// mediaCachePath derives a stable local cache filename for a media URL --
// SHA-256 of the full URL (avoids any path-traversal/filename-collision
// concerns from untrusted URL content) plus the original extension (so
// Content-Type can still be inferred the same way as an uncached fetch).
func mediaCachePath(cacheDir, mediaURL string) string {
	ext := filepath.Ext(mediaURL)
	if i := strings.IndexAny(ext, "?#"); i >= 0 {
		ext = ext[:i]
	}
	sum := sha256.Sum256([]byte(mediaURL))
	return filepath.Join(cacheDir, hex.EncodeToString(sum[:])+ext)
}

// handleBrowseImg proxies a single image/video through this server instead
// of the browser hotlinking i.4cdn.org directly -- confirmed live on the
// the host that a direct <img src="https://i.4cdn.org/..."> silently fails
// to load (almost certainly Referer-based hotlink protection: the browser's
// own fetch carries a Referer of this local page, not 4chan's own domain),
// while the /save endpoint using this exact same downloadForSave() already
// worked fine, since that request comes from this program's own HTTP
// client, not the browser.
//
// Streams the origin response directly rather than buffering the whole file
// first (2026-07-24 -- the original buffer-then-Write() version is what
// downloadForSave()/the /save endpoint still correctly does, since saving to
// disk genuinely needs a full byte slice; this handler doesn't). Two real,
// reported symptoms traced to that buffering: images visibly slow to appear
// (zero bytes reached the browser until the *entire* file finished
// downloading server-side first), and videos not playing at all (browsers'
// <video> engines require a server that honors Range requests -- responds
// 206 with Content-Range -- to consider a URL playable to begin with, not
// just slow to seek in). Fixed by forwarding the browser's Range header to
// the origin and mirroring whatever status/Range headers it sends back.
//
// Local disk cache added same day, alongside a much longer mediaClient
// timeout (see runBrowse()) -- both needed together. Root cause of "some
// images slow, others invisible": confirmed this machine's real bandwidth to
// i.4cdn.org is ~146KB/s, and a 2.7MB file took 18.8s -- just under the old
// shared 20s timeout every request used. Files just under that size squeaked
// through (slow); anything larger or with added latency was killed outright
// (invisible). The longer timeout fixes first loads; the cache here fixes
// every load *after* the first, since URLs never change content -- no
// invalidation needed, purely additive. Cache hits are served via
// http.ServeContent, which already correctly implements Range/206 against a
// local file, so cached media gets proper seeking for free without
// reimplementing any of the logic below for that path. Only a full
// (non-Range) fetch populates the cache -- keeps the write path simple, and
// covers the common case (a thread's images/videos loading top-to-bottom,
// always full requests) without adding partial-file cache-merging logic for
// the rarer cold-scrub-before-fully-loaded case.
func handleBrowseImg(w http.ResponseWriter, r *http.Request, client *http.Client, cacheDir string) {
	mediaURL := r.URL.Query().Get("url")
	u, err := url.Parse(mediaURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		http.Error(w, "bad url", 400)
		return
	}
	if isNSFWURL(mediaURL) {
		http.Error(w, errNSFWURL.Error(), http.StatusForbidden)
		return
	}

	started := time.Now()
	cachePath := mediaCachePath(cacheDir, mediaURL)
	if fi, statErr := os.Stat(cachePath); statErr == nil {
		f, openErr := os.Open(cachePath)
		if openErr == nil {
			defer f.Close()
			w.Header().Set("Cache-Control", "private, max-age=3600")
			http.ServeContent(w, r, filepath.Base(cachePath), fi.ModTime(), f)
			mediaLog(mediaURL, r.Header.Get("Range"), "cache-hit", fi.Size(), started, nil)
			return
		}
	}

	req, err := http.NewRequest(http.MethodGet, mediaURL, nil)
	if err != nil {
		http.Error(w, "bad request", 500)
		return
	}
	req.Header.Set("User-Agent", "content-ext/1.0")
	rangeReq := r.Header.Get("Range")
	// "bytes=0-" is what a media element asks for the moment you press play:
	// the whole file, expressed as a range. Answering it with a range fetch
	// means the cache is never filled and the next request downloads the same
	// video again -- over a ~146KB/s link that is the difference between
	// watching something once slowly and watching it slowly every time.
	//
	// So ask the origin for the whole file, answer 206 covering all of it, and
	// tee it into the cache on the way past. One download, playback still
	// starts as the bytes arrive, and every later request is served off disk.
	// Any other range (a seek into an uncached file) is passed through as-is.
	wholeFileRange := rangeReq == "bytes=0-"
	if rangeReq != "" && !wholeFileRange {
		req.Header.Set("Range", rangeReq)
	}

	resp, err := fetchMedia(client, req)
	if err != nil {
		mediaLog(mediaURL, rangeReq, "fetch-failed", 0, started, err)
		http.Error(w, "fetch failed: "+err.Error(), 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		mediaLog(mediaURL, rangeReq, fmt.Sprintf("upstream-%d", resp.StatusCode), 0, started, nil)
		http.Error(w, fmt.Sprintf("upstream http %d", resp.StatusCode), 502)
		return
	}

	ct := mediaContentTypes[strings.ToLower(filepath.Ext(u.Path))]
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Accept-Ranges", "bytes")
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		w.Header().Set("Content-Range", cr)
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		w.Header().Set("Content-Length", cl)
	}
	status := resp.StatusCode
	if wholeFileRange && status == http.StatusOK && resp.ContentLength > 0 {
		// The browser asked for a range; give it one that happens to be the
		// entire file, which is what it wanted anyway.
		w.Header().Set("Content-Range",
			fmt.Sprintf("bytes 0-%d/%d", resp.ContentLength-1, resp.ContentLength))
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)

	if (rangeReq == "" || wholeFileRange) && resp.StatusCode == http.StatusOK {
		n, cerr := cacheFrom(resp.Body, w, cacheDir, cachePath, resp.ContentLength)
		what := "fetched+cached"
		if cerr != nil {
			what = "fetched-INCOMPLETE-not-cached"
		}
		mediaLog(mediaURL, rangeReq, what, n, started, cerr)
		return
	}
	n, cpErr := io.Copy(w, io.LimitReader(resp.Body, maxSaveBytes))
	mediaLog(mediaURL, rangeReq, "passed-through", n, started, cpErr)
}

// mediaLog is how a media problem becomes visible without a browser's
// developer tools open. Every fetch says what was asked for, what came back,
// how many bytes arrived and how long it took, so `journalctl --user -u
// content-browse` answers "why will this video not play" on its own.
//
// One line per media request is a lot of lines while a page loads; that is the
// point. Video failures here have twice looked identical from the outside
// (blank player, no error) while being completely different underneath.
func mediaLog(mediaURL, rangeReq, what string, n int64, started time.Time, err error) {
	if rangeReq == "" {
		rangeReq = "-"
	}
	msg := fmt.Sprintf("media %s range=%s bytes=%d in=%s url=%s",
		what, rangeReq, n, time.Since(started).Round(time.Millisecond), mediaURL)
	if err != nil {
		msg += " err=" + err.Error()
	}
	if d := gate.coolingFor(); d > 0 {
		msg += fmt.Sprintf(" RATE-LIMITED-for=%s", d.Round(time.Second))
	}
	// stdout, not stderr. Under systemd these lines went nowhere: the startup
	// banner (stdout) reached the journal while every media line (stderr) did
	// not, so `journalctl` showed an empty log for a server that was demonstrably
	// serving requests -- and an empty log reads like "the browser never asked",
	// which is a wrong answer rather than no answer. Running the same binary in
	// a terminal printed them fine, which is what gave it away.
	//
	// These are not errors anyway. They are a record of what was fetched.
	fmt.Println(msg)
}

// clientMayHangUp wraps the browser's ResponseWriter so that it going away
// stops the writes to IT without stopping the copy. Everything downstream --
// filling the cache -- carries on.
//
// This is the whole video bug. io.MultiWriter aborts the copy at the FIRST
// writer that errors, and a browser that navigated away, scrolled a lazy image
// out of view, or simply moved on from a video errors immediately. The old
// code ignored io.Copy's error and renamed the temp file into the cache
// regardless, so an interrupted load left a TRUNCATED -- usually zero-byte --
// entry in the cache, and every request afterwards was served that file from
// disk. A truncated jpeg still draws something; a truncated webm does not play
// at all, which is exactly what it looked like from the outside.
type clientMayHangUp struct {
	w    io.Writer
	gone bool
}

func (c *clientMayHangUp) Write(p []byte) (int, error) {
	if c.gone {
		return len(p), nil
	}
	if _, err := c.w.Write(p); err != nil {
		c.gone = true
	}
	return len(p), nil
}

// cacheFrom streams `src` to the browser and to a temp file at once, and moves
// that temp file into the cache ONLY if the copy completed and the byte count
// matches what the origin promised. A short read leaves nothing behind.
func cacheFrom(src io.Reader, w io.Writer, cacheDir, cachePath string, want int64) (int64, error) {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		n, cpErr := io.Copy(w, io.LimitReader(src, maxSaveBytes))
		return n, cpErr
	}
	tmp, err := os.CreateTemp(cacheDir, "download-*")
	if err != nil {
		n, cpErr := io.Copy(w, io.LimitReader(src, maxSaveBytes))
		return n, cpErr
	}
	client := &clientMayHangUp{w: w}
	n, cpErr := io.Copy(io.MultiWriter(client, tmp), io.LimitReader(src, maxSaveBytes))
	closeErr := tmp.Close()

	// want < 0 means the origin sent no Content-Length; then a clean copy is
	// the only evidence available and has to be enough.
	switch {
	case cpErr != nil:
		os.Remove(tmp.Name())
		return n, cpErr
	case closeErr != nil:
		os.Remove(tmp.Name())
		return n, closeErr
	case want >= 0 && n != want:
		os.Remove(tmp.Name())
		return n, fmt.Errorf("short read: got %d of %d bytes", n, want)
	}
	return n, os.Rename(tmp.Name(), cachePath)
}

func handleBrowseSaveText(w http.ResponseWriter, r *http.Request, client *http.Client, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	board, thread := r.FormValue("board"), r.FormValue("thread")
	no, convErr := strconv.ParseUint(r.FormValue("no"), 10, 64)
	if board == "" || thread == "" || convErr != nil {
		http.Error(w, "missing board/thread/no", 400)
		return
	}
	if !isSafePathComponent(board) || !isSafePathComponent(thread) {
		http.Error(w, "bad board/thread", 400)
		return
	}
	dir := filepath.Join(dataDir(home), "posts")
	if err := storageLockedErr(dir); err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	dest := filepath.Join(dir, postTextName(board, thread, no))
	if _, err := os.Stat(dest); err == nil {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, "already saved")
		return
	}

	ref, err := refFromRequest(r)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	body, err := fetchThread(client, ref)
	if err != nil {
		http.Error(w, "could not re-read the thread: "+err.Error(), 502)
		return
	}
	posts, err := extractPosts(body)
	if err != nil {
		http.Error(w, "couldn't parse thread", 502)
		return
	}
	var post *Post
	for i := range posts {
		if posts[i].No == no {
			post = &posts[i]
			break
		}
	}
	if post == nil {
		http.Error(w, "that post is no longer in the thread", 404)
		return
	}
	text := strings.TrimSpace(stripHTML(post.Com))
	if text == "" {
		http.Error(w, "that post has no text", 400)
		return
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// Same heading shape saveMarkdown (archive.go) writes, so a saved post and
	// a saved thread read the same way and review.go parses both.
	md := fmt.Sprintf("# /%s/ #%d\n\n**Thread:** %s  \n**Posted:** %s  \n**Saved:** %s\n\n%s\n",
		board, no, thread, fmtDate(post.Time),
		time.Now().UTC().Format("2006-01-02"), text)
	if err := os.WriteFile(dest, []byte(md), 0o600); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	usageRec.Save(board, thread, ".md", int64(len(md)), "posts")

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "text saved")
}

func handleBrowseSave(w http.ResponseWriter, r *http.Request, client *http.Client, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	mediaURL, name, folder := r.FormValue("url"), r.FormValue("name"), r.FormValue("folder")
	board, thread := r.FormValue("board"), r.FormValue("thread")
	if mediaURL == "" || name == "" {
		http.Error(w, "missing url/name", 400)
		return
	}
	// Same single-segment whitelist archive.go's --category already uses --
	// one flat label, no nested paths, so there's no way for a typed-in
	// folder name to ever mean "../.." or an absolute path.
	if folder != "" && !isSafePathComponent(folder) {
		http.Error(w, "folder name can only contain letters, digits, - and _", 400)
		return
	}
	u, err := url.Parse(mediaURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		http.Error(w, "bad url", 400)
		return
	}
	if isNSFWURL(mediaURL) || isNSFWSlug(board) {
		http.Error(w, errNSFWURL.Error(), http.StatusForbidden)
		return
	}
	// Checked before spending a download on it. A locked storage means this save
	// would land as plaintext on the real disk (see mountguard.go). 503 rather
	// than 500: it is a temporary condition the user fixes in one command.
	if err := storageLockedErr(mediaRoot(home)); err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	// Already have it. The page hides the button for anything saved, so this
	// is the case where the same picture is posted twice in a thread, or two
	// tabs are open on it -- without this, uniquePath below quietly wrote a
	// second copy as "<name>-2.jpg". There are several such pairs in the storage
	// from before this check existed.
	if savedNames(home)[sanitizeFilename(name)] {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, "already saved")
		return
	}

	data, err := downloadForSave(client, mediaURL)
	if err != nil {
		http.Error(w, "download failed: "+err.Error(), 502)
		return
	}
	dir := mediaRoot(home)
	if folder != "" {
		dir = filepath.Join(dir, folder)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	dest := uniquePath(filepath.Join(dir, sanitizeFilename(name)))
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// The post's own words, kept beside the picture under the same name.
	// A picture on its own loses what it was a reply to, who said what about
	// it, and which thread it came from -- all of which is in the post and
	// costs a few hundred bytes to keep.
	if said := strings.TrimSpace(r.FormValue("text")); said != "" {
		writeCompanionText(dest, board, thread, r.FormValue("no"), said)
	}
	usageRec.Save(board, thread, strings.ToLower(filepath.Ext(dest)), int64(len(data)), folder)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "saved %s", filepath.Base(dest))
}

// --- HTML/CSS/JS templates --------------------------------------------------
// Plain string templates + fmt.Sprintf/Fprintf, same convention review.go
// already uses (not html/template) -- every value interpolated into one of
// these is passed through html.EscapeString at the call site first, same
// discipline review.go's own handlers already follow.

const browseCSS = `
body { font-family: sans-serif; max-width: 900px; margin: 0 auto 4rem; background: #111; color: #eee; padding: 0 1rem; }
.boardnav { position: sticky; top: 0; background: #181818; padding: 0.5rem 1rem; margin: 0 -1rem; border-bottom: 1px solid #333; font-size: 0.85rem; z-index: 11; overflow-x: auto; white-space: nowrap; }
.boardnav a { color: #8ab4f8; text-decoration: none; margin-right: 0.2rem; }
.boardnav a:hover { text-decoration: underline; }
.storage-banner { background: #3a1d1d; border: 1px solid #7a3b3b; color: #ffb4a8; padding: 0.5rem 0.8rem;
                margin: 0.5rem -1rem 0; font-size: 0.85rem; }
.storage-banner code { background: #1c1010; padding: 0.05rem 0.3rem; border-radius: 3px; color: #ffd9d2; }
.usage-pill { float: right; color: #9aa0a8; font-size: 0.8rem; padding: 0.05rem 0.5rem;
              border: 1px solid #333; border-radius: 10px; background: #141414; }
.usage-pill .here { color: #f8b48a; }
.topbar { position: sticky; top: 2rem; background: #111; padding: 0.75rem 0; border-bottom: 1px solid #333; display: flex; justify-content: space-between; align-items: center; z-index: 10; }
.topbar a { color: #8ab4f8; text-decoration: none; }
.title { color: #aaa; font-size: 0.9rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.post { border-bottom: 1px solid #222; padding: 1rem 0; }
.post .meta { color: #888; font-size: 0.8rem; margin-bottom: 0.4rem; }
.post .body { line-height: 1.4; overflow-wrap: anywhere; }
.media { margin: 0.5rem 0; }
.media img, .media video { max-width: 100%; max-height: 70vh; display: block; border-radius: 4px; }
.saverow { display: inline-block; margin-top: 0.3rem; }
.media button, .textbtn { cursor: pointer; padding: 0.3rem 0.6rem; background: #222; color: #eee; border: 1px solid #444; border-radius: 4px; font-size: 0.8rem; }
.media button:hover, .textbtn:hover { background: #333; }
.media input.folder { width: 8rem; padding: 0.3rem 0.4rem; background: #222; color: #eee; border: 1px solid #444; border-radius: 4px; font-size: 0.8rem; margin-right: 0.3rem; }
/* The whole point of the in-place flip: after saving, the control becomes a
   fact rather than another button. Same box, so nothing jumps. */
.saved { display: inline-block; margin-top: 0.3rem; padding: 0.3rem 0.6rem; font-size: 0.8rem;
         color: #7fd18b; border: 1px solid #2f5c37; border-radius: 4px; background: #16211a; }
/* One row, two states, CSS picks. Saved hides the folder box and the save
   button; unsaved hides the "saved" badge. Flipping is one attribute. */
.saverow[data-state=saved] > input.folder,
.saverow[data-state=saved] > .savebtn,
.saverow[data-state=saved] > .textbtn { display: none; }
.saverow[data-state=unsaved] > .unsavebtn { display: none; }
.unsavebtn { cursor: pointer; }
.unsavebtn:hover { background: #2a1a1a; border-color: #7a3b3b; color: #f8a08a; }
.textrow { margin-left: 0.4rem; }
.textrow > .unsavebtn, .meta .saved { margin-top: 0; padding: 0.1rem 0.4rem; font-size: 0.72rem; }
.saved::before { content: "\2713\00a0"; }
.savefail { color: #f8a08a; border-color: #6b3226; background: #251512; }
.savefail::before { content: "\2715\00a0"; }
.textbtn { margin-left: 0.4rem; font-size: 0.72rem; padding: 0.15rem 0.45rem; }
.meta .saved { margin-top: 0; margin-left: 0.4rem; padding: 0.1rem 0.4rem; font-size: 0.72rem; }
.blocklist-form { padding: 1rem 0; border-bottom: 1px solid #333; margin-bottom: 0.5rem; }
.filters { margin: 0.5rem 0 1rem; }
.filters summary { cursor: pointer; color: #8ab4f8; font-size: 0.85rem; }
.blocklist-form textarea { width: 100%; background: #1a1a1a; color: #eee; border: 1px solid #444;
                           border-radius: 4px; padding: 0.4rem; font-family: inherit; font-size: 0.8rem; }
.blocklist-form input[type=text] { width: 70%; background: #222; color: #eee; border: 1px solid #444; border-radius: 4px; padding: 0.4rem; }
.blocklist-form button { cursor: pointer; padding: 0.4rem 0.8rem; background: #222; color: #eee; border: 1px solid #444; border-radius: 4px; }
.stats { color: #888; font-size: 0.8rem; padding: 0.5rem 0; }
.board-grid, .catalog-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(160px, 1fr)); gap: 0.75rem; padding: 1rem 0; }
.board-card { display: flex; flex-direction: column; gap: 0.3rem; background: #1a1a1a; border: 1px solid #333; border-radius: 6px; padding: 1.5rem 1rem; text-decoration: none; text-align: center; }
.board-card:hover { border-color: #8ab4f8; }
.board-slug { color: #8ab4f8; font-size: 1.1rem; font-weight: bold; }
.catalog-card { display: flex; flex-direction: column; background: #1a1a1a; border: 1px solid #333; border-radius: 6px; overflow: hidden; text-decoration: none; color: #eee; }
.catalog-card:hover { border-color: #8ab4f8; }
/* Sits over the card's top-right corner, faint until the card is hovered, so
   it is one click away without being the thing your eye lands on. */
.catalog-cell { position: relative; }
.banbtn { position: absolute; top: 0.3rem; right: 0.3rem; z-index: 2; cursor: pointer;
          padding: 0.1rem 0.4rem; font-size: 0.7rem; border-radius: 3px;
          background: rgba(20,20,20,.85); color: #f8a08a; border: 1px solid #5a2f28;
          opacity: 0; transition: opacity .12s; }
.catalog-cell:hover .banbtn { opacity: 1; }
.banbtn:hover { background: #3a1d1d; }
.catalog-cell.banned { opacity: .35; }
.catalog-cell.banned .catalog-card { pointer-events: none; }
.catalog-card img { width: 100%; height: 160px; object-fit: cover; background: #000; display: block; }
.catalog-card .cnoimg { width: 100%; height: 160px; background: #0a0a0a; display: flex; align-items: center; justify-content: center; color: #555; font-size: 0.75rem; }
.catalog-card .ctitle { font-size: 0.8rem; padding: 0.4rem 0.5rem; overflow-wrap: anywhere; flex: 1; }
.catalog-card .creplies { font-size: 0.7rem; color: #888; padding: 0 0.5rem 0.4rem; }
.poll-status { display: none; position: fixed; bottom: 16px; left: 16px; z-index: 2147483647; background: #402020; color: #f88; font-size: 0.8rem; padding: 8px 12px; border-radius: 6px; box-shadow: 0 2px 8px rgba(0,0,0,.4); }
`

// browseHeadCSS is written via fmt.Fprint (never Fprintf) specifically
// because browseCSS contains literal "%" characters (e.g. "max-width: 100%")
// -- go vet caught this the first time around, when it was concatenated
// into a Printf-style template and every stray "%" broke format-string
// parsing. Keeping it as its own plain, non-templated constant avoids that
// entirely rather than escaping every "%" as "%%" by hand.
const browseHeadCSS = `<!doctype html>
<html><head><meta charset="utf-8"><title>content browse</title>
<style>` + browseCSS + `</style></head><body>
`

const browseThreadTopbarTmpl = `<div class="topbar"><a href="javascript:history.back()">&larr; back</a><span class="title">%s</span><span class="topbar-actions">%s</span></div>
<div id="posts" data-host="%s" data-board="%s" data-thread-id="%s">
`

const browsePostTmpl = `<div class="post" id="p%d"%s>
<div class="meta">#%d &middot; %s %s</div>
%s
<div class="body">%s</div>
</div>
`

// browseThreadFooterTmpl closes out the thread page and starts the polling
// loop -- host/board/id/lastNo baked in as JS string/number literals via
// %q/%d (safe here: all four are plain alphanumeric board/host/id values
// that already passed through parseThreadURL, not arbitrary user text).
//
// Previously a failed poll (thread pruned/404s, network hiccup) hit
// .catch(function(){}) and did nothing else -- confirmed live that the
// server's own error response isn't valid JSON, so r.json() throws, and
// that catch swallowed it silently: auto-updates just stopped forever with
// no visible sign anything went wrong. Now checks r.ok before parsing,
// and on any failure shows a visible status line and stops the interval
// outright -- no point retrying a thread that's actually gone, and no more
// silently pretending everything's still fine.
const browseThreadFooterTmpl = `</div>
<div id="poll-status" class="poll-status"></div>
<script>
(function () {
  var host = %q, board = %q, id = %q, lastNo = %d;
  var timer = null;
  var lastActivity = Date.now();
  ['mousemove','keydown','scroll','click','touchstart','wheel'].forEach(function (ev) {
    window.addEventListener(ev, function () { lastActivity = Date.now(); }, {passive: true});
  });
  // Two separate questions, deliberately. Is this tab in front? If not, don't
  // fetch at all -- no point hammering the upstream site for a page nobody is
  // looking at, and one catch-up request on return fetches everything missed.
  // Is it also being touched? If not we still refresh, so a long read without
  // moving keeps updating, but the server is told not to count it -- otherwise
  // a tab left open on a lit screen in an empty room reads as six hours of
  // attention.
  function isVisible() { return document.visibilityState === 'visible'; }
  function isActive() { return isVisible() && (Date.now() - lastActivity) < 300000; }
  // Mirrors usageFmtDuration in usage.go -- kept in step by the shapes being
  // trivial; if either grows a case the other needs the same one.
  function fmtDur(s) {
    if (s < 60) return 'under a minute';
    if (s < 3600) return Math.floor(s / 60) + 'm';
    var m = Math.floor((s %% 3600) / 60);
    return Math.floor(s / 3600) + 'h ' + (m < 10 ? '0' : '') + m + 'm';
  }
  function showStatus(msg) {
    var el = document.getElementById('poll-status');
    el.textContent = msg;
    el.style.display = 'block';
  }
  function poll() {
    if (window.TK_NO_POLL || !isVisible()) return;
    fetch('/api/thread?host=' + encodeURIComponent(host) + '&board=' + encodeURIComponent(board) +
          '&id=' + encodeURIComponent(id) + '&since=' + lastNo + '&active=' + (isActive() ? '1' : '0'))
      .then(function (r) {
        if (!r.ok) throw new Error('http ' + r.status);
        return r.json();
      })
      .then(function (data) {
        if (data.html) document.getElementById('posts').insertAdjacentHTML('beforeend', data.html);
        if (data.lastNo) lastNo = data.lastNo;
        var pill = document.getElementById('usage-pill');
        if (pill && typeof data.todaySecs === 'number') {
          var t = fmtDur(data.todaySecs) + ' today';
          if (data.avgSecs > 0) t += ' \u00b7 usually ' + fmtDur(data.avgSecs);
          if (data.sessionSecs >= 60) t += ' \u00b7 <span class="here">' + fmtDur(data.sessionSecs) + ' here</span>';
          pill.innerHTML = t;
        }
      })
      .catch(function () {
        showStatus('Auto-updates stopped (thread unreachable) -- reload to retry.');
        if (timer) clearInterval(timer);
      });
  }
  var hlBtn = document.getElementById('highlights-toggle');
  if (hlBtn) {
    hlBtn.addEventListener('click', function () {
      var postsEl = document.getElementById('posts');
      if (!postsEl) return;
      var on = postsEl.classList.toggle('highlights-only');
      hlBtn.classList.toggle('active', on);
      if (on) {
        hlBtn.textContent = 'Show all (' + hlBtn.dataset.total + ')';
      } else {
        hlBtn.textContent = 'Highlights only (' + hlBtn.dataset.highlights + '/' + hlBtn.dataset.total + ')';
      }
    });
  }
  var capBtn = document.getElementById('capsule-btn');
  if (capBtn) {
    capBtn.addEventListener('click', function () {
      if (capBtn.disabled) return;
      capBtn.disabled = true;
      capBtn.textContent = 'Saving offline...';
      var body = new URLSearchParams();
      body.set('host', host);
      body.set('board', board);
      body.set('id', id);
      fetch('/capsule', {method: 'POST', body: body})
        .then(function (r) {
          return r.text().then(function (t) { return {ok: r.ok, code: r.status, text: t}; });
        })
        .then(function (res) {
          capBtn.disabled = false;
          if (!res.ok) {
            capBtn.textContent = 'Failed (' + res.code + ')';
            capBtn.title = res.text.slice(0, 160);
            return;
          }
          var info = {};
          try { info = JSON.parse(res.text); } catch (_) {}
          capBtn.classList.add('active');
          capBtn.textContent = 'Saved offline (' + (info.media || 0) + ' media)';
          if (info.url && !document.getElementById('capsule-open-link')) {
            var a = document.createElement('a');
            a.id = 'capsule-open-link';
            a.className = 'topbtn';
            a.href = info.url;
            a.target = '_blank';
            a.rel = 'noopener';
            a.textContent = 'Open offline';
            capBtn.insertAdjacentElement('afterend', a);
          }
        })
        .catch(function (e) {
          capBtn.disabled = false;
          capBtn.textContent = 'Keep offline';
          alert('Offline save failed: ' + e.message);
        });
    });
  }
  timer = setInterval(poll, 10000);
})();
</script>
` + browseSaveJS + `
</body></html>`

// browseSaveJS is why saving no longer navigates. A form POST replaced the
// whole page with the server's plain-text reply -- a black page reading
// "saved 1786538860509716.jpg" and a Back button to get your thread again.
// The save was fine; the page was the problem.
//
// Now the button posts in place and becomes the word "saved". Event
// delegation on document, not a listener per button, so posts arriving from
// the 10-second poll are covered without rebinding anything.
//
// No % verbs in here: this is concatenated into a template that goes through
// Fprintf, and a stray one would be read as a format directive.
const browseSaveJS = `<script>
(function () {
  // Which board this page is showing, read from the URL. The ban button needs
  // it and the catalog page has no other JS to carry it.
  var BOARD = new URLSearchParams(window.location.search).get('board') || '';
  // The same normalisation blockNormalize does in Go: lowercase, every run of
  // non-alphanumeric collapsed to one space, padded at both ends. Kept in step
  // by hand -- if the two ever disagree, the page hides a slightly different
  // set than the server does, which shows up on the very next load.
  function norm(s) {
    return ' ' + String(s || '').toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ').trim() + ' ';
  }
  // Flip the row rather than replace it: both states are already in the
  // markup, so this is one attribute, and it flips back just as easily.
  function setState(el, state) {
    var row = el.closest('.saverow');
    if (row) row.dataset.state = state;
  }
  function failed(el, text) {
    var row = el.closest('.saverow') || el;
    var span = document.createElement('span');
    span.className = 'saved savefail';
    span.textContent = text;
    row.replaceWith(span);
  }

  document.addEventListener('click', function (ev) {
    // Ban a thread from the catalog, without opening it.
    var ban = ev.target.closest('.banbtn');
    if (ban) {
      ev.preventDefault();
      if (ban.disabled) return;
      ban.disabled = true;
      var was = ban.textContent;
      ban.textContent = '...';
      var body = new URLSearchParams();
      var cell = ban.closest('.catalog-cell');
      body.set('board', (cell && cell.dataset.board) || BOARD);
      body.set('title', ban.dataset.title);
      fetch('/ban', {method: 'POST', body: body})
        .then(function (r) { return r.text().then(function (t) { return {ok: r.ok, text: t}; }); })
        .then(function (res) {
          if (!res.ok) { ban.disabled = false; ban.textContent = was; alert(res.text); return; }
          // Left on the page, faded and unclickable, so you can see what you
          // just did. It is gone for good on the next load.
          var cell = ban.closest('.catalog-cell');
          if (cell) cell.classList.add('banned');
          ban.textContent = 'banned';
        })
        .catch(function (e) { ban.disabled = false; ban.textContent = was; alert(e.message); });
      return;
    }

    // Un-save: take it back out of the storage, and offer to save it again.
    var un = ev.target.closest('.unsavebtn');
    if (un) {
      ev.preventDefault();
      if (un.disabled) return;
      un.disabled = true;
      var unWas = un.textContent;
      un.textContent = 'removing...';
      var ubody = new URLSearchParams();
      ubody.set('name', un.dataset.name);
      fetch('/unsave', {method: 'POST', body: ubody})
        .then(function (r) { return r.text().then(function (t) { return {ok: r.ok, text: t}; }); })
        .then(function (res) {
          un.disabled = false;
          un.textContent = unWas;
          if (res.ok) { setState(un, 'unsaved'); return; }
          failed(un, res.text.slice(0, 120));
        })
        .catch(function (e) { un.disabled = false; un.textContent = unWas; failed(un, e.message); });
      return;
    }

    var btn = ev.target.closest('.savebtn, .textbtn');
    if (!btn) return;
    ev.preventDefault();
    if (btn.disabled) return;
    btn.disabled = true;
    var was = btn.textContent;
    btn.textContent = 'saving...';

    var body = new URLSearchParams();
    var url, isText = btn.classList.contains('textbtn');
    if (isText) {
      url = '/savetext' + window.location.search;
      body.set('board', btn.dataset.board);
      body.set('thread', btn.dataset.thread);
      body.set('no', btn.dataset.no);
    } else {
      url = '/save';
      body.set('url', btn.dataset.url);
      body.set('name', btn.dataset.name);
      body.set('board', btn.dataset.board);
      body.set('thread', btn.dataset.thread);
      body.set('no', btn.dataset.no);
      // What the post said, taken from this same page rather than fetched
      // again: the board sent it seconds ago and asking twice on a link this
      // slow -- and this rate-limited -- costs more than it is worth.
      var post = btn.closest('.post');
      var said = post ? post.querySelector('.body') : null;
      if (said && said.innerText.trim()) body.set('text', said.innerText.trim());
      var f = btn.parentElement.querySelector('input.folder');
      if (f && f.value.trim()) body.set('folder', f.value.trim());
    }

    fetch(url, {method: 'POST', body: body})
      .then(function (r) {
        return r.text().then(function (t) { return {ok: r.ok, code: r.status, text: t}; });
      })
      .then(function (res) {
        // 409 means it is already in the storage -- that is the desired end
        // state, not a failure, so it reads the same as a fresh save.
        btn.disabled = false;
        btn.textContent = was;
        // 409 means it is already in the storage -- that is the desired end
        // state, not a failure, so it reads the same as a fresh save.
        if (res.ok || res.code === 409) {
          setState(btn, 'saved');
          return;
        }
        failed(btn, res.text.slice(0, 120) || ('failed (' + res.code + ')'));
      })
      .catch(function (e) {
        btn.disabled = false;
        btn.textContent = was;
        failed(btn, 'failed: ' + e.message);
      });
  });

  // Enter saves the picture or video under the mouse, with its own save button.
  // Never un-saves: on something already saved it does nothing.
  document.addEventListener('keydown', function (ev) {
    if (ev.key !== 'Enter' || ev.ctrlKey || ev.altKey || ev.shiftKey || ev.metaKey) return;
    if (ev.target.closest && ev.target.closest('input, textarea, select, [contenteditable]')) return;
    var pic = document.querySelector('.media > img:hover, .media > video:hover');
    if (!pic) return;
    // Also stops Enter from pressing the button that was clicked last ("saved" would un-save).
    ev.preventDefault();
    if (ev.repeat) return;
    var btn = pic.parentElement.querySelector('.saverow[data-state="unsaved"] > .savebtn');
    if (btn) btn.click();
  });
})();
</script>`

const browseCatalogTopbarTmpl = `<div class="topbar"><span class="title">/%s/</span></div>
<details class="filters"><summary>filters</summary>
<form class="blocklist-form" method="post" action="/blocklist">
  <input type="hidden" name="host" value="%s">
  <input type="hidden" name="board" value="%s">
  <label>Blocked words, applied to every board (comma-separated): </label><br>
  <input type="text" name="words" value="%s">
  <button type="submit">save</button>
</form>
<form class="blocklist-form" method="post" action="/allowlist">
  <input type="hidden" name="host" value="%s">
  <input type="hidden" name="board" value="%s">
  <label>Show ONLY these on this board, one per line. Empty = show everything.</label><br>
  <textarea name="titles" rows="8">%s</textarea>
  <button type="submit">save</button>
</form>
</details>
`

// The ban button sits OUTSIDE the anchor, not inside it: a <button> nested in
// an <a> is invalid HTML and, worse, clicking it would follow the link into the
// thread you were trying to avoid opening.
const browseCatalogCardTmpl = `<div class="catalog-cell" data-host="%s" data-board="%s" data-thread-id="%s">
<button class="banbtn" data-title="%s" title="never show threads with this title again">ban</button>
<a class="catalog-card" href="/thread?%s">%s<div class="ctitle">%s</div><div class="creplies">%d replies</div></a>
</div>
`

// The catalog needs browseSaveJS too, for the ban button. Only the thread page
// used to carry it, so a ban button here would have been decoration.
const browseCatalogFooter = `<div class="stats">%d shown, %d hidden</div>
` + browseSaveJS + `
</body></html>`

const browsePageFooterPlain = `</body></html>`

// NOT a Client.Timeout. That one bounds the whole request including
// reading the body, so it is a cap on how long a DOWNLOAD may take -- and
// a video is exactly the thing that legitimately takes a while. At the
// ~146KB/s this machine gets to i.4cdn.org, a 6MB webm needs about 40
// seconds of healthy transfer; a slower moment, a bigger file, or a
// second video sharing the link pushes it past any fixed ceiling, and
// then the transfer is killed mid-stream. The browser receives a
// truncated file and will not play it, nothing is cached because the copy
// did not finish, and the next attempt starts from zero and dies the same
// way. A video past the ceiling can never succeed, no matter how often
// you try.
//
// What actually wants bounding is a server that stops answering, so:
// ResponseHeaderTimeout for the wait before the first byte, and no limit
// on how long the bytes themselves may take to arrive.
func mediaHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: refuseNSFWRedirect,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConnsPerHost:   4,
		},
	}
}

// writeCompanionText saves a post's words next to the file that came from it:
// "1786538860509716.jpg" gets "1786538860509716.md" in the same folder. Same
// base name so they sort together and neither can be mistaken for the other's
// neighbour, and .md rather than .txt so review.go treats it as a thread-ish
// document rather than another download.
//
// Failure here never fails the save. The picture is what was asked for; the
// text is a bonus, and losing it must not lose the thing it describes.
func writeCompanionText(mediaPath, board, thread, no, said string) {
	base := strings.TrimSuffix(mediaPath, filepath.Ext(mediaPath))
	dest := base + ".md"
	if _, err := os.Stat(dest); err == nil {
		return // already there; do not overwrite what may have been edited
	}
	body := fmt.Sprintf("# /%s/ #%s\n\n**Thread:** %s  \n**File:** %s  \n**Saved:** %s\n\n%s\n",
		board, no, thread, filepath.Base(mediaPath),
		time.Now().UTC().Format("2006-01-02"), said)
	os.WriteFile(dest, []byte(body), 0o600)
}

// handleBrowseBan adds one thread's title to its board's blocked list, so that
// thread and every future one with the same title disappear from the catalog.
//
// For a board like /wg/ where the same handful of titles come round day after
// day, typing them into the blocklist box is the wrong shape of work: you are
// looking at the thread you want gone, and the answer is on the card. One
// click, and it is on the list for good.
//
// The title goes in verbatim. isBlocked matches whole words and whole phrases,
// so a title is a phrase and matches only itself -- banning "desktop general"
// does not ban every thread mentioning desktop.
func handleBrowseBan(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	board := r.FormValue("board")
	title := strings.TrimSpace(r.FormValue("title"))
	if board == "" || title == "" {
		http.Error(w, "missing board/title", 400)
		return
	}
	// A title of nothing but punctuation normalises to nothing, and an entry
	// that matches nothing would sit in the list forever looking like it works.
	if blockNormalize(title) == " " {
		http.Error(w, "that title has no words in it to ban", 400)
		return
	}

	list, err := loadBlocklist(home)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// Against the whole list, not this board's part of it: a title banned on
	// /wg must not be addable again from /b/.
	for _, existing := range blockedWords(list) {
		if blockNormalize(existing) == blockNormalize(title) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprint(w, "already banned")
			return
		}
	}
	list[blocklistGlobalKey] = append(list[blocklistGlobalKey], title)
	if err := saveBlocklist(home, list); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "banned")
}

// handleBrowseUnsave removes something from the storage that was saved before,
// so the button in a thread reads "saved" and can be pressed to make it "save"
// again.
//
// Found by base name, because that is all the page knows and all it needs to:
// 4chan names every file by its upload timestamp, unique site-wide, so one
// name means one file wherever it was filed. A picture's companion text goes
// with it, the same way deleting from the collection does -- a note about a
// picture that is no longer there is worse than no note.
func handleBrowseUnsave(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	name := filepath.Base(strings.TrimSpace(r.FormValue("name")))
	if name == "" || name == "." || name == string(filepath.Separator) {
		http.Error(w, "missing name", 400)
		return
	}
	roots := []string{mediaRoot(home), filepath.Join(dataDir(home), "posts")}
	for _, root := range roots {
		if err := storageLockedErr(root); err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
	}

	removed := 0
	for _, root := range roots {
		filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() || fi.Name() != name {
				return nil
			}
			// Guard the same way review.go does: the name arrives from the
			// page, and a walk that found it under a known root is not by
			// itself a promise that the path resolves inside one.
			if !isUnderDataDir(home, path) {
				return nil
			}
			if os.Remove(path) == nil {
				removed++
				if ext := filepath.Ext(path); ext != "" && !strings.EqualFold(ext, ".md") {
					os.Remove(strings.TrimSuffix(path, ext) + ".md")
				}
			}
			return nil
		})
	}
	if removed == 0 {
		// Already gone. The end state is what was asked for, so this is not a
		// failure -- the page should still flip to "save".
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, "not in the storage")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "removed")
}
