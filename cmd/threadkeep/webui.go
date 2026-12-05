package main

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const uiExtraCSS = `
.urlbar { display: inline-flex; gap: 0.35rem; align-items: center; margin-left: auto; flex-wrap: wrap; }
.urlbar input { background: #1a1a1a; color: #eee; border: 1px solid #3a3a3a; border-radius: 4px; padding: 0.25rem 0.5rem; font-size: 0.8rem; width: 220px; max-width: 60vw; }
.urlbar button { cursor: pointer; background: #222; color: #eee; border: 1px solid #444; border-radius: 4px; padding: 0.25rem 0.55rem; font-size: 0.78rem; }
.urlbar button:hover { border-color: #8ab4f8; }
.board-tile { position: relative; }
.board-rm { position: absolute; top: 0.3rem; right: 0.3rem; background: transparent; color: #888; border: 0; cursor: pointer; font-size: 0.9rem; line-height: 1; padding: 0.15rem 0.35rem; border-radius: 4px; }
.board-rm:hover { background: #3a1d1d; color: #f8a08a; }
.board-host { font-size: 0.7rem; color: #888; overflow-wrap: anywhere; }
.home-panel { background: #181818; border: 1px solid #2e2e2e; border-radius: 8px; padding: 1rem; margin: 1rem 0; }
.home-panel h2 { font-size: 0.95rem; margin: 0 0 0.6rem; color: #ccc; }
.add-form { display: flex; gap: 0.5rem; flex-wrap: wrap; }
.add-form input { flex: 1; min-width: 220px; background: #111; color: #eee; border: 1px solid #444; border-radius: 4px; padding: 0.45rem 0.6rem; font-size: 0.88rem; }
.add-form button, .pack-btn, .save-settings-btn { cursor: pointer; background: #1e3348; color: #dceeff; border: 1px solid #3f6d99; border-radius: 5px; padding: 0.45rem 0.85rem; font-size: 0.85rem; }
.add-form button:hover, .pack-btn:hover, .save-settings-btn:hover { background: #264360; }
.pack-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(210px, 1fr)); gap: 0.7rem; margin-top: 0.6rem; }
.pack-card { background: #131313; border: 1px solid #2f2f2f; border-radius: 6px; padding: 0.75rem; display: flex; flex-direction: column; gap: 0.35rem; }
.pack-card strong { font-size: 0.9rem; }
.pack-card small { color: #999; font-size: 0.78rem; }
.pack-actions { display: flex; gap: 0.5rem; margin-top: 0.75rem; flex-wrap: wrap; }
.pack-btn--muted { background: #222; color: #bbb; border-color: #444; }
.notice-ok { background: #182b20; border: 1px solid #2f6b47; color: #b7f0cc; padding: 0.5rem 0.75rem; border-radius: 5px; margin: 0.6rem 0; font-size: 0.85rem; }
.notice-ok a { color: inherit; font-weight: 600; text-decoration: underline; }
.notice-err { background: #2e1818; border: 1px solid #7a3333; color: #f6b0a6; padding: 0.5rem 0.75rem; border-radius: 5px; margin: 0.6rem 0; font-size: 0.85rem; }
.settings-form { display: flex; flex-direction: column; gap: 0.9rem; max-width: 560px; }
.settings-form label { display: flex; flex-direction: column; gap: 0.3rem; font-size: 0.88rem; }
.settings-form label.check { flex-direction: row; align-items: center; gap: 0.5rem; }
.settings-form input[type=text], .settings-form input[type=number], .settings-form select { background: #111; color: #eee; border: 1px solid #444; border-radius: 4px; padding: 0.45rem 0.6rem; font-size: 0.88rem; }
.settings-hint { color: #888; font-size: 0.78rem; }
#focus-toast { display: none; position: fixed; right: 16px; bottom: 16px; z-index: 2000; background: #1c2c24; color: #d5f5e3; border: 1px solid #488565; border-radius: 8px; padding: 0.75rem 1rem; font-size: 0.85rem; box-shadow: 0 4px 16px rgba(0,0,0,.45); max-width: 300px; }
#focus-toast button { margin-top: 0.4rem; cursor: pointer; background: #2d4c3c; color: #fff; border: 1px solid #5aa37e; border-radius: 4px; padding: 0.25rem 0.6rem; font-size: 0.78rem; }
.topbar { gap: 0.6rem; flex-wrap: wrap; }
.topbar-actions { display: inline-flex; gap: 0.4rem; align-items: center; flex-wrap: wrap; }
.topbtn { cursor: pointer; background: #1c2530; color: #cfe2ff; border: 1px solid #35516f; border-radius: 5px; padding: 0.28rem 0.65rem; font-size: 0.78rem; white-space: nowrap; }
.topbtn:hover { background: #243547; border-color: #8ab4f8; }
.topbtn.active { background: #1b3b2a; color: #b7f0cc; border-color: #3f8a60; }
.topbtn:disabled { opacity: 0.6; cursor: wait; }
.reply-badge { display: inline-block; margin-left: 0.35rem; padding: 0.05rem 0.4rem; border-radius: 10px; font-size: 0.72rem; color: #a7d0ff; background: #1a2533; border: 1px solid #2c435c; }
#posts.highlights-only .post:not([data-highlight="1"]):not([data-live="1"]) { display: none; }
.radar-meta { display: flex; justify-content: space-between; align-items: center; gap: 0.35rem; padding: 0.35rem 0.5rem 0; font-size: 0.7rem; }
.radar-board { color: #8ab4f8; font-weight: bold; }
.radar-hit { color: #8de0aa; background: #162b1f; border: 1px solid #2e5e40; border-radius: 4px; padding: 0.05rem 0.35rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
`

const lightThemeCSS = `
body { background: #f6f7f9; color: #1b222c; }
.boardnav, .topbar { border-color: #d6dce4; }
.boardnav a, .board-slug, .topbar a, .filters summary { color: #1858a8; }
.board-card, .catalog-card, .post, .home-panel, .pack-card { background: #ffffff; border-color: #d6dce4; color: #1b222c; }
.meta, .stats, .board-host, .pack-card small, .settings-hint, .catalog-card .creplies { color: #5b6675; }
.urlbar input, .add-form input, .settings-form input[type=text], .settings-form input[type=number], .settings-form select, .blocklist-form input[type=text], .blocklist-form textarea { background: #ffffff; color: #1b222c; border-color: #bfc8d4; }
.urlbar button, .savebtn, .textbtn, .blocklist-form button, .pack-btn--muted { background: #eef1f5; color: #1b222c; border-color: #bfc8d4; }
.quote { color: #2b7038; }
.notice-ok { background: #e8f7ee; color: #175c32; border-color: #82cfa0; }
.notice-err { background: #fdecec; color: #8c231c; border-color: #e49b95; }
.topbtn { background: #e8f0fe; color: #1858a8; border-color: #a9c4f5; }
.topbtn:hover { background: #d6e4fc; }
.topbtn.active { background: #dff4e7; color: #175c32; border-color: #77c296; }
.reply-badge { background: #eaf2ff; color: #1858a8; border-color: #bfd6f8; }
.radar-board { color: #1858a8; }
.radar-hit { background: #e8f7ee; color: #175c32; border-color: #82cfa0; }
`

func renderBrowseHead(home string) string {
	s := loadUserSettings(home)
	extra := uiExtraCSS
	if s.Theme == "light" {
		extra += lightThemeCSS
	}
	return `<!doctype html>
<html><head><meta charset="utf-8"><title>threadkeep</title>
<style>` + browseCSS + extra + `</style></head><body>
`
}

func renderFocusTimerFooter(home string) string {
	mins := loadUserSettings(home).FocusMinutes
	if mins <= 0 {
		return ""
	}
	return fmt.Sprintf(`<div id="focus-toast" role="status"><div>You have been reading for %d minutes. Good moment for a quick break.</div><button type="button" id="focus-dismiss">Dismiss</button></div>
<script>(function(){
var key='threadkeep.focus.start', limit=%d*60*1000;
var start=parseInt(sessionStorage.getItem(key)||'0',10);
if(!start){start=Date.now();sessionStorage.setItem(key,String(start));}
function check(){
  if(Date.now()-start>=limit){
    var el=document.getElementById('focus-toast');
    if(el) el.style.display='block';
  }
}
var btn=document.getElementById('focus-dismiss');
if(btn) btn.addEventListener('click',function(){
  sessionStorage.setItem(key,String(Date.now()));
  start=Date.now();
  var el=document.getElementById('focus-toast');
  if(el) el.style.display='none';
});
check(); setInterval(check, 15000);
})();</script>`, mins, mins)
}

func handleBoardsAdd(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	entry, err := parseBoardInput(r.FormValue("board"))
	if err != nil {
		http.Redirect(w, r, "/home?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	boards := resolvedBoards(home)
	boards = append(boards, entry)
	if err := saveUserBoards(home, boards); err != nil {
		http.Redirect(w, r, "/home?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/home?msg="+url.QueryEscape("Added /"+entry.Slug+"/"), http.StatusSeeOther)
}

func handleBoardsRemove(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	host := strings.ToLower(strings.TrimSpace(r.FormValue("host")))
	slug := strings.TrimSpace(r.FormValue("slug"))
	current := resolvedBoards(home)
	next := make([]savedBoard, 0, len(current))
	for _, b := range current {
		if strings.ToLower(b.Host) == host && b.Slug == slug {
			continue
		}
		next = append(next, b)
	}
	if err := saveUserBoards(home, next); err != nil {
		http.Redirect(w, r, "/home?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/home?msg="+url.QueryEscape("Removed /"+slug+"/"), http.StatusSeeOther)
}

func handleBoardsPack(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	packID := strings.TrimSpace(r.FormValue("pack"))
	if packID == "dismiss" {
		s := loadUserSettings(home)
		s.PacksDismissed = true
		_ = saveUserSettings(home, s)
		http.Redirect(w, r, "/home", http.StatusSeeOther)
		return
	}
	if packID == "clear" {
		if err := saveUserBoards(home, []savedBoard{}); err != nil {
			http.Redirect(w, r, "/home?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/home?msg="+url.QueryEscape("Cleared boards — add any board you like below"), http.StatusSeeOther)
		return
	}
	for _, p := range starterPacks {
		if p.ID == packID {
			boards := append(resolvedBoards(home), p.Boards...)
			if err := saveUserBoards(home, boards); err != nil {
				http.Redirect(w, r, "/home?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, "/home?msg="+url.QueryEscape("Added pack: "+p.Title), http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, "/home?err="+url.QueryEscape("unknown starter pack"), http.StatusSeeOther)
}

func handleBrowseOpen(w http.ResponseWriter, r *http.Request, client *http.Client, home string) {
	raw := strings.TrimSpace(r.FormValue("target"))
	action := strings.TrimSpace(r.FormValue("action"))
	if raw == "" {
		http.Redirect(w, r, "/home?err="+url.QueryEscape("Paste a thread or board URL, or type a board name like mu"), http.StatusSeeOther)
		return
	}
	if isNSFWURL(raw) {
		http.Redirect(w, r, "/home?err="+url.QueryEscape(errNSFWURL.Error()), http.StatusSeeOther)
		return
	}
	// Bare board slug (e.g. "an", "/mu/") opens its 4chan catalog directly.
	if !strings.Contains(raw, "://") {
		slug := strings.Trim(raw, "/")
		if isNSFWSlug(slug) {
			http.Redirect(w, r, "/home?err="+url.QueryEscape(errNSFWBoard(slug).Error()), http.StatusSeeOther)
			return
		}
		if boardSlugRe.MatchString(slug) {
			q := "host=" + url.QueryEscape("boards.4chan.org") + "&board=" + url.QueryEscape(slug)
			http.Redirect(w, r, "/catalog?"+q, http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/home?err="+url.QueryEscape("Could not recognize that URL or board name"), http.StatusSeeOther)
		return
	}

	if ref, err := parseThreadURL(raw, ""); err == nil && ref.Board != "" && ref.ID != "" {
		u, _ := url.Parse(raw)
		if action == "archive" {
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if err := storageLockedErr(dataDir(home)); err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			body, err := fetchThread(client, ref)
			if err != nil {
				http.Redirect(w, r, "/home?err="+url.QueryEscape("Archive failed: "+err.Error()), http.StatusSeeOther)
				return
			}
			posts, err := extractPosts(body)
			if err != nil || len(posts) == 0 {
				http.Redirect(w, r, "/home?err="+url.QueryEscape("Archive failed: could not parse thread"), http.StatusSeeOther)
				return
			}
			tree := buildTree(posts)
			if _, err := saveOutput(client, ref, posts, tree, home, ""); err != nil {
				http.Redirect(w, r, "/home?err="+url.QueryEscape("Archive failed: "+err.Error()), http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, "/saved", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/thread?"+threadQuery(u.Host, ref), http.StatusSeeOther)
		return
	}
	if host, board, err := parseBoardURL(raw); err == nil {
		q := "host=" + url.QueryEscape(host) + "&board=" + url.QueryEscape(board)
		http.Redirect(w, r, "/catalog?"+q, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/home?err="+url.QueryEscape("Unsupported URL — paste a board or thread link"), http.StatusSeeOther)
}

func handleBrowseSettings(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method == http.MethodPost {
		s := loadUserSettings(home)
		if os.Getenv("CONTENT_SAVE_ROOT") == "" {
			s.SaveDir = strings.TrimSpace(r.FormValue("save_dir"))
		}
		theme := r.FormValue("theme")
		if theme != "light" {
			theme = "dark"
		}
		s.Theme = theme
		autoRef := r.FormValue("auto_refresh") == "1"
		s.AutoRefresh = &autoRef
		autoPlay := r.FormValue("autoplay_video") == "1"
		s.AutoplayVideo = &autoPlay
		updCheck := r.FormValue("update_check") == "1"
		s.UpdateCheck = &updCheck
		mins, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("focus_minutes")))
		s.FocusMinutes = mins

		if err := saveUserSettings(home, s); err != nil {
			http.Redirect(w, r, "/settings?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/settings?msg="+url.QueryEscape("Settings saved."), http.StatusSeeOther)
		return
	}

	s := loadUserSettings(home)
	envRoot := os.Getenv("CONTENT_SAVE_ROOT")
	effectiveRoot := dataDir(home)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, renderBrowseHead(home))
	fmt.Fprint(w, renderNavBar(home))
	fmt.Fprint(w, `<div class="topbar"><span class="title">Settings</span></div>`)
	fmt.Fprint(w, renderUpdateNotice(home))
	if msg := r.URL.Query().Get("msg"); msg != "" {
		fmt.Fprintf(w, `<div class="notice-ok">%s</div>`, html.EscapeString(msg))
	}
	if errMsg := r.URL.Query().Get("err"); errMsg != "" {
		fmt.Fprintf(w, `<div class="notice-err">%s</div>`, html.EscapeString(errMsg))
	}

	darkSel, lightSel := "", ""
	if s.Theme == "light" {
		lightSel = " selected"
	} else {
		darkSel = " selected"
	}
	refChk, playChk, updChk := "", "", ""
	if s.updateCheckEnabled() {
		updChk = " checked"
	}
	if s.autoRefreshEnabled() {
		refChk = " checked"
	}
	if s.autoplayEnabled() {
		playChk = " checked"
	}
	saveDisabled, saveHint := "", "Leave blank to use the default (~/.local/share/threadkeep)."
	saveVal := s.SaveDir
	if envRoot != "" {
		saveDisabled = " disabled"
		saveVal = envRoot
		saveHint = "Controlled by CONTENT_SAVE_ROOT environment variable."
	}

	fmt.Fprintf(w, `<div class="home-panel"><form class="settings-form" method="post" action="/settings">
<label>Save folder
  <input type="text" name="save_dir" value="%s" placeholder="%s"%s>
  <span class="settings-hint">%s (Active: <code>%s</code>)</span>
</label>
<label>Theme
  <select name="theme">
    <option value="dark"%s>Dark</option>
    <option value="light"%s>Light</option>
  </select>
</label>
<label class="check"><input type="checkbox" name="auto_refresh" value="1"%s> Auto-refresh live threads for new replies</label>
<label class="check"><input type="checkbox" name="autoplay_video" value="1"%s> Autoplay videos inside threads</label>
<label class="check"><input type="checkbox" name="update_check" value="1"%s> Check for new versions
  <span class="settings-hint">Once a day, asks GitHub for the latest version number and shows a notice if there is a newer one. Nothing is downloaded or installed.</span>
</label>
<label>Calm reading pace reminder (minutes, 0 = off)
  <input type="number" name="focus_minutes" min="0" max="480" value="%d">
  <span class="settings-hint">Shows a gentle reminder after this many minutes of reading.</span>
</label>
<div><button type="submit" class="save-settings-btn">Save settings</button></div>
</form></div>`,
		html.EscapeString(saveVal),
		html.EscapeString(effectiveRoot),
		saveDisabled,
		html.EscapeString(saveHint),
		html.EscapeString(effectiveRoot),
		darkSel, lightSel,
		refChk, playChk, updChk,
		s.FocusMinutes,
	)
	fmt.Fprintf(w, `<div class="home-panel"><span class="settings-hint">Threadkeep %s</span></div>`, html.EscapeString(currentVersion()))
	if os.Getenv("CONTENT_BROWSE_LISTEN") == "" {
		fmt.Fprint(w, `<div class="home-panel"><h2>App control</h2>
<form method="post" action="/quit">
  <button type="submit" class="pack-btn pack-btn--muted">Stop threadkeep</button>
  <span class="settings-hint" style="margin-left:0.5rem;">Cleanly closes the local background server so you can close this tab.</span>
</form></div>`)
	}
	fmt.Fprint(w, renderFocusTimerFooter(home))
	fmt.Fprint(w, browsePageFooterPlain)
}
