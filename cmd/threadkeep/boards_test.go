package main

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestActiveBoardsDefaultsAndEnvOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("CONTENT_BOARDS", "")
	r := httptest.NewRequest("GET", "/home", nil)
	w := httptest.NewRecorder()
	handleBrowseHome(w, r, home)
	body := w.Body.String()
	for _, want := range []string{"/g/", "/adv/", "/wg/"} {
		if !strings.Contains(body, want) {
			t.Errorf("default /home missing %s", want)
		}
	}

	t.Setenv("CONTENT_BOARDS", "a, g, ic, bad/slug, wg")
	w2 := httptest.NewRecorder()
	handleBrowseHome(w2, r, home)
	body2 := w2.Body.String()
	for _, want := range []string{"/a/", "/g/", "/ic/", "/wg/"} {
		if !strings.Contains(body2, want) {
			t.Errorf("custom /home missing %s", want)
		}
	}
	if strings.Contains(body2, "bad/slug") {
		t.Error("invalid board slug was rendered")
	}
}

func TestBoardManagerAddRemovePacksAndExternalURL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("CONTENT_BOARDS", "")

	// 1. Add bare board slug ("/mu/") and an external imageboard URL.
	for _, input := range []string{"/mu/", "an", "https://lainchan.org/tech/"} {
		form := url.Values{"board": {input}}
		req := httptest.NewRequest("POST", "/boards/add", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		handleBoardsAdd(rec, req, home)
		if rec.Code != 303 || !strings.Contains(rec.Header().Get("Location"), "msg=") {
			t.Fatalf("add %q failed: code=%d loc=%s", input, rec.Code, rec.Header().Get("Location"))
		}
	}

	// 2. Verify /home shows all added boards including external host.
	rec := httptest.NewRecorder()
	handleBrowseHome(rec, httptest.NewRequest("GET", "/home", nil), home)
	body := rec.Body.String()
	for _, want := range []string{"/mu/", "/an/", "/tech/", "lainchan.org"} {
		if !strings.Contains(body, want) {
			t.Errorf("/home missing added board %s", want)
		}
	}

	// 3. Remove /an/ and confirm it disappears.
	rmForm := url.Values{"host": {"boards.4chan.org"}, "slug": {"an"}}
	rmReq := httptest.NewRequest("POST", "/boards/remove", strings.NewReader(rmForm.Encode()))
	rmReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rmRec := httptest.NewRecorder()
	handleBoardsRemove(rmRec, rmReq, home)
	if rmRec.Code != 303 {
		t.Fatalf("remove returned %d", rmRec.Code)
	}
	for _, b := range resolvedBoards(home) {
		if b.Slug == "an" {
			t.Fatal("/an/ was not removed")
		}
	}

	// 4. Clear boards via starter pack "clear", then add "animals" pack.
	for _, pack := range []string{"clear", "animals"} {
		f := url.Values{"pack": {pack}}
		req := httptest.NewRequest("POST", "/boards/pack", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r := httptest.NewRecorder()
		handleBoardsPack(r, req, home)
		if r.Code != 303 {
			t.Fatalf("pack %s returned %d", pack, r.Code)
		}
	}
	got := resolvedBoards(home)
	if len(got) != 2 || got[0].Slug != "an" || got[1].Slug != "out" {
		t.Fatalf("after clear+animals got %+v", got)
	}
}

func TestOpenBarAndSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("CONTENT_SAVE_ROOT", "")

	// /open with bare slug redirects to /catalog
	f := url.Values{"target": {"/mu/"}}
	req := httptest.NewRequest("POST", "/open", strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handleBrowseOpen(rec, req, nil, home)
	if rec.Code != 303 || !strings.Contains(rec.Header().Get("Location"), "/catalog?host=boards.4chan.org&board=mu") {
		t.Fatalf("/open bare slug got %d %s", rec.Code, rec.Header().Get("Location"))
	}

	// /open with thread URL redirects to /thread
	f2 := url.Values{"target": {"https://boards.4chan.org/g/thread/12345"}}
	req2 := httptest.NewRequest("POST", "/open", strings.NewReader(f2.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec2 := httptest.NewRecorder()
	handleBrowseOpen(rec2, req2, nil, home)
	if rec2.Code != 303 || !strings.Contains(rec2.Header().Get("Location"), "/thread?") {
		t.Fatalf("/open thread URL got %d %s", rec2.Code, rec2.Header().Get("Location"))
	}

	// /settings saves folder, light theme, auto_refresh=off, focus_minutes=20
	customDir := filepath.Join(home, "my-saves")
	sf := url.Values{"save_dir": {customDir}, "theme": {"light"}, "focus_minutes": {"20"}}
	sReq := httptest.NewRequest("POST", "/settings", strings.NewReader(sf.Encode()))
	sReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	sRec := httptest.NewRecorder()
	handleBrowseSettings(sRec, sReq, home)
	if sRec.Code != 303 || !strings.Contains(sRec.Header().Get("Location"), "msg=") {
		t.Fatalf("/settings POST got %d %s", sRec.Code, sRec.Header().Get("Location"))
	}

	if got := dataDir(home); got != customDir {
		t.Fatalf("dataDir = %q, want %q", got, customDir)
	}
	if s := loadUserSettings(home); s.Theme != "light" || s.autoRefreshEnabled() || s.FocusMinutes != 20 {
		t.Fatalf("unexpected settings: %+v", s)
	}

	// CONTENT_SAVE_ROOT env var MUST still override settings.json
	envDir := filepath.Join(home, "env-locked")
	os.MkdirAll(envDir, 0o700)
	t.Setenv("CONTENT_SAVE_ROOT", envDir)
	if got := dataDir(home); got != envDir {
		t.Fatalf("CONTENT_SAVE_ROOT did not override settings.json: got %q", got)
	}

	// Rendered /settings shows light theme CSS and focus toast
	gRec := httptest.NewRecorder()
	handleBrowseSettings(gRec, httptest.NewRequest("GET", "/settings", nil), home)
	gBody := gRec.Body.String()
	if gRec.Code != 200 || !strings.Contains(gBody, "#f6f7f9") || !strings.Contains(gBody, "focus-toast") {
		t.Fatalf("settings page missing light theme or focus toast")
	}
}

func TestQuitEndpointAndFriendlyListenFallback(t *testing.T) {
	// 1. Managed mode (interactive=false) refuses POST /quit with 403.
	called := make(chan bool, 1)
	req := httptest.NewRequest("POST", "/quit", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	handleBrowseQuit(rec, req, false, func() { called <- true })
	if rec.Code != 403 {
		t.Fatalf("managed /quit status = %d, want 403", rec.Code)
	}

	// 2. Non-loopback client is refused even in interactive mode.
	lanReq := httptest.NewRequest("POST", "/quit", nil)
	lanReq.RemoteAddr = "198.51.100.10:54321"
	lanRec := httptest.NewRecorder()
	handleBrowseQuit(lanRec, lanReq, true, func() { called <- true })
	if lanRec.Code != 403 {
		t.Fatalf("non-loopback /quit status = %d, want 403", lanRec.Code)
	}

	// 3. Interactive loopback POST /quit returns 200 and triggers shutdown.
	okReq := httptest.NewRequest("POST", "/quit", nil)
	okReq.RemoteAddr = "127.0.0.1:54321"
	okRec := httptest.NewRecorder()
	handleBrowseQuit(okRec, okReq, true, func() { called <- true })
	if okRec.Code != 200 || !strings.Contains(okRec.Body.String(), "Threadkeep stopped") {
		t.Fatalf("interactive /quit failed: %d %s", okRec.Code, okRec.Body.String())
	}

	// 4. listenBrowse binds 127.0.0.1:8787 (or falls back cleanly when already busy).
	t.Setenv("CONTENT_BROWSE_LISTEN", "")
	ln1, err := listenBrowse()
	if err != nil {
		t.Fatalf("listenBrowse first call failed: %v", err)
	}
	defer ln1.Close()
	ln2, err := listenBrowse()
	if err != nil {
		t.Fatalf("listenBrowse fallback failed: %v", err)
	}
	defer ln2.Close()
	if ln1.Addr().String() == ln2.Addr().String() {
		t.Fatalf("expected second listener to fall back to a different port, both got %s", ln1.Addr())
	}
}
