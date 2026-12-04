package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var allNSFWSlugs = []string{
	"b", "r9k", "pol", "bant", "soc", "s4s",
	"s", "hc", "hm", "h", "e", "u", "d", "y", "t", "hr", "gif", "aco",
}

func TestNSFWListIsExactlyTheRequestedBoards(t *testing.T) {
	if len(nsfwBoards) != len(allNSFWSlugs) {
		t.Fatalf("nsfwBoards has %d entries, want %d", len(nsfwBoards), len(allNSFWSlugs))
	}
	for _, s := range allNSFWSlugs {
		if !isNSFWSlug(s) || !isNSFWSlug("/"+strings.ToUpper(s)+"/") {
			t.Errorf("%s not blocked", s)
		}
	}
	for _, s := range []string{"g", "an", "mu", "sp", "sci", "wg", "adv", "tv", "lit"} {
		if isNSFWSlug(s) {
			t.Errorf("SFW board %s wrongly blocked", s)
		}
	}
}

func TestNSFWURLs(t *testing.T) {
	blocked := []string{
		"https://boards.4chan.org/b/",
		"https://boards.4chan.org/pol/catalog",
		"https://boards.4chan.org/gif/thread/123",
		"https://BOARDS.4CHAN.ORG/HC/thread/1",
		"https://4chan.org/s4s/",
		"https://a.4cdn.org/h/catalog.json",
		"https://i.4cdn.org/gif/1234.webm",
		"https://is2.4chan.org/aco/1.jpg",
		"https://i.4cdn.org/%62/1.jpg",
		// Same slugs on other imageboards are blocked too.
		"https://lainchan.org/b/res/1.html",
		"https://example.org/pol/",
		"https://example.org/hc/catalog.json",
		"https://example.org/gif/src/1.webm",
		"http://127.0.0.1:8080/aco/thread/1",
	}
	for _, u := range blocked {
		if !isNSFWURL(u) {
			t.Errorf("%s not blocked", u)
		}
	}
	allowed := []string{
		"https://boards.4chan.org/g/thread/1",
		"https://i.4cdn.org/wg/1.jpg",
		"https://lainchan.org/tech/res/1.html",
		"https://example.org/wsg/src/1.webm",
		"https://example.org/",
		"https://example.org/bb/",   // not an exact slug match
		"https://example.org/gifs/", // not an exact slug match
		"not a url",
	}
	for _, u := range allowed {
		if isNSFWURL(u) {
			t.Errorf("%s wrongly blocked", u)
		}
	}
}

func TestNSFWParsersRefuse(t *testing.T) {
	for _, s := range allNSFWSlugs {
		if _, err := parseThreadURL("https://boards.4chan.org/"+s+"/thread/1", ""); err == nil {
			t.Errorf("parseThreadURL accepted /%s/", s)
		}
		if _, err := parseThreadURL("12345", s); err == nil {
			t.Errorf("parseThreadURL bare id accepted /%s/", s)
		}
		if _, _, err := parseBoardURL("https://boards.4chan.org/" + s + "/"); err == nil {
			t.Errorf("parseBoardURL accepted /%s/", s)
		}
		for _, in := range []string{s, "/" + s + "/", "https://boards.4chan.org/" + s + "/"} {
			if _, err := parseBoardInput(in); err == nil {
				t.Errorf("parseBoardInput accepted %q", in)
			}
		}
	}
	for _, s := range allNSFWSlugs {
		if _, err := parseThreadURL("https://lainchan.org/"+s+"/res/1.html", ""); err == nil {
			t.Errorf("parseThreadURL accepted /%s/ on another site", s)
		}
		if _, err := parseThreadURL("https://example.org/prefix/"+s+"/thread/1", ""); err == nil {
			t.Errorf("parseThreadURL accepted /%s/ under a path prefix", s)
		}
		if _, _, err := parseBoardURL("https://lainchan.org/" + s + "/catalog.html"); err == nil {
			t.Errorf("parseBoardURL accepted /%s/ on another site", s)
		}
		if _, err := parseBoardInput("https://lainchan.org/" + s + "/"); err == nil {
			t.Errorf("parseBoardInput accepted /%s/ on another site", s)
		}
	}
	if _, err := parseThreadURL("https://lainchan.org/tech/res/1.html", ""); err != nil {
		t.Errorf("SFW board on another site refused: %v", err)
	}
}

func TestNSFWNetworkRefusedWithoutRequest(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("network request made to %s", r.URL)
		return nil, nil
	})}
	if _, err := fetchThread(client, ThreadRef{Board: "b", ID: "1"}); err == nil {
		t.Error("fetchThread allowed /b/")
	}
	if _, err := fetchCatalog(client, "boards.4chan.org", "pol"); err == nil {
		t.Error("fetchCatalog allowed /pol/")
	}
	if _, err := downloadImage(client, "https://i.4cdn.org/gif/1.webm"); err == nil {
		t.Error("downloadImage allowed /gif/")
	}
	req, _ := http.NewRequest("GET", "https://i.4cdn.org/hc/1.jpg", nil)
	if _, err := fetchMedia(client, req); err == nil {
		t.Error("fetchMedia allowed /hc/")
	}
	// Other sites.
	if _, err := fetchThread(client, ThreadRef{Board: "b", ID: "1", JSONURL: "https://lainchan.org/b/res/1.json"}); err == nil {
		t.Error("fetchThread allowed another site's /b/")
	}
	if _, err := fetchCatalog(client, "lainchan.org", "pol"); err == nil {
		t.Error("fetchCatalog allowed another site's /pol/")
	}
	if _, err := downloadImage(client, "https://example.org/gif/src/1.webm"); err == nil {
		t.Error("downloadImage allowed another site's /gif/")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNSFWWebUIRefuses(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("CONTENT_BOARDS", "")

	post := func(h func(http.ResponseWriter, *http.Request), path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec
	}

	// /boards/add refuses.
	for _, in := range []string{"b", "/pol/", "https://boards.4chan.org/gif/"} {
		rec := post(func(w http.ResponseWriter, r *http.Request) { handleBoardsAdd(w, r, home) }, "/boards/add", url.Values{"board": {in}})
		if !strings.Contains(rec.Header().Get("Location"), "err=") {
			t.Errorf("/boards/add %q not refused: %s", in, rec.Header().Get("Location"))
		}
	}
	for _, b := range resolvedBoards(home) {
		if isNSFWSlug(b.Slug) {
			t.Fatalf("NSFW board %s in resolvedBoards", b.Slug)
		}
	}

	// /open refuses slugs, board URLs and thread URLs.
	for _, in := range []string{"b", "/hc/", "https://boards.4chan.org/s/", "https://boards.4chan.org/pol/thread/1"} {
		rec := post(func(w http.ResponseWriter, r *http.Request) { handleBrowseOpen(w, r, nil, home) }, "/open", url.Values{"target": {in}})
		if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=") {
			t.Errorf("/open %q not refused: %s", in, loc)
		}
	}

	// /catalog, /thread and /img refuse.
	for _, path := range []string{
		"/catalog?host=boards.4chan.org&board=b",
		"/thread?host=boards.4chan.org&board=gif&id=1",
		"/img?url=" + url.QueryEscape("https://i.4cdn.org/h/1.jpg"),
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		switch {
		case strings.HasPrefix(path, "/catalog"):
			handleBrowseCatalog(rec, req, nil, home)
		case strings.HasPrefix(path, "/thread"):
			handleBrowseThread(rec, req, nil, home)
		default:
			handleBrowseImg(rec, req, nil, t.TempDir())
		}
		if rec.Code < 400 {
			t.Errorf("%s returned %d", path, rec.Code)
		}
	}
}

func TestNSFWDroppedFromSavedConfigAndEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))

	// An old boards.json that already lists NSFW boards.
	path := boardsConfigPath(home)
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(`[{"host":"boards.4chan.org","slug":"b"},{"host":"boards.4chan.org","slug":"g"},{"host":"boards.4chan.org","slug":"gif"}]`), 0o600)
	t.Setenv("CONTENT_BOARDS", "")
	got := resolvedBoards(home)
	if len(got) != 1 || got[0].Slug != "g" {
		t.Fatalf("saved config: got %+v, want only /g/", got)
	}

	t.Setenv("CONTENT_BOARDS", "b,pol,g,hc")
	got = resolvedBoards(home)
	if len(got) != 1 || got[0].Slug != "g" {
		t.Fatalf("CONTENT_BOARDS: got %+v, want only /g/", got)
	}
	for _, b := range activeBoards() {
		if isNSFWSlug(b.Slug) {
			t.Fatalf("activeBoards kept %s", b.Slug)
		}
	}
}

// A URL that looks fine but redirects into a blocked board must not be
// followed, by any of the program's HTTP clients.
func TestNSFWRedirectRefused(t *testing.T) {
	nsfwHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/g/"):
			http.Redirect(w, r, "/b/thread/1.json", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/wsg/"):
			http.Redirect(w, r, "/gif/src/1.webm", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/tech/thread/"):
			http.Redirect(w, r, "/tech/ok.json", http.StatusFound)
		case r.URL.Path == "/tech/ok.json":
			w.Write([]byte(`{"posts":[]}`))
		default:
			nsfwHits++
			w.Write([]byte(`{"posts":[]}`))
		}
	}))
	defer srv.Close()

	apiClient := &http.Client{CheckRedirect: refuseNSFWRedirect}
	if _, err := fetchThread(apiClient, ThreadRef{Board: "g", ID: "1", JSONURL: srv.URL + "/g/thread/1.json"}); err == nil {
		t.Error("fetchThread followed a redirect into /b/")
	}
	mc := mediaHTTPClient()
	req, _ := http.NewRequest("GET", srv.URL+"/wsg/src/1.webm", nil)
	if resp, err := fetchMedia(mc, req); err == nil {
		resp.Body.Close()
		t.Error("fetchMedia followed a redirect into /gif/")
	}
	if nsfwHits != 0 {
		t.Fatalf("a blocked board was requested %d times via redirect", nsfwHits)
	}
	// Redirects that stay on SFW boards still work.
	if _, err := fetchThread(apiClient, ThreadRef{Board: "tech", ID: "1", JSONURL: srv.URL + "/tech/thread/1.json"}); err != nil {
		t.Errorf("SFW redirect refused: %v", err)
	}
}
