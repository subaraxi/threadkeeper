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

func saveHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, ".local", "share", "threadkeep-data")
	if err := os.MkdirAll(filepath.Join(root, "downloads", "nature"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONTENT_SAVE_ROOT", root)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no storage declared: nothing guarded
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	return home
}

// 4chan names files by upload timestamp, unique site-wide, so the base name
// alone answers "have I got this already?" regardless of which folder it went
// into. That is what makes the saved marker possible.
func TestSavedNamesFindsFilesInSubfolders(t *testing.T) {
	home := saveHome(t)
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")
	for _, p := range []string{
		filepath.Join(dl, "1786538860509716.jpg"),
		filepath.Join(dl, "nature", "1787078135128137.webm"),
	} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	saved := savedNames(home)
	for _, want := range []string{"1786538860509716.jpg", "1787078135128137.webm"} {
		if !saved[want] {
			t.Errorf("%s is in the storage but was not reported as saved", want)
		}
	}
	if saved["1780000000000000.jpg"] {
		t.Error("reported something as saved that is not there")
	}
}

// A saved item shows that it is saved, and offers to un-save it.
//
// This used to assert the save button was ABSENT when saved. That changed on
// 2026-08-31: the marker became a toggle, so both controls ship in the markup
// and CSS shows one, which is what lets it flip back to "save" after an
// un-save without rebuilding the controls in JavaScript. Saving the same thing
// twice is still prevented -- by the server, in
// TestSaveRefusesSomethingAlreadyHeld, which is the check that mattered
// anyway since the page was never the only caller.
func TestSavedMediaOffersToUnsave(t *testing.T) {
	saveHome(t)
	ref := ThreadRef{Board: "g", ID: "123"}
	post := Post{No: 1, Tim: 1786538860509716, Ext: ".jpg"}

	fresh := renderPostMedia(ref, post, map[string]bool{})
	if !strings.Contains(fresh, `data-state="unsaved"`) {
		t.Errorf("unsaved media not in the unsaved state: %s", fresh)
	}

	already := renderPostMedia(ref, post, map[string]bool{"1786538860509716.jpg": true})
	if !strings.Contains(already, `data-state="saved"`) {
		t.Errorf("saved media does not say so: %s", already)
	}
	if !strings.Contains(already, `class="unsavebtn saved"`) {
		t.Error("saved media offers no way to un-save it")
	}
}

// Enter saves the picture under the mouse by pressing its own save button. The
// script finds that button from the markup, so the two have to keep matching:
// the picture or video directly inside .media, the save row beside it.
func TestEnterSavesThePictureUnderTheMouse(t *testing.T) {
	saveHome(t)
	ref := ThreadRef{Board: "g", ID: "123"}
	for ext, tag := range map[string]string{".jpg": "<img ", ".webm": "<video "} {
		got := renderPostMedia(ref, Post{No: 1, Tim: 1786538860509716, Ext: ext}, map[string]bool{})
		if want := `<div class="media">` + tag; !strings.Contains(got, want) {
			t.Errorf("%s: no %q in the markup: %s", ext, want, got)
		}
	}

	for _, want := range []string{
		".media > img:hover",
		".media > video:hover",
		`.saverow[data-state="unsaved"] > .savebtn`, // never the un-save button
		"input, textarea, select, [contenteditable]",
		"ev.repeat",
	} {
		if !strings.Contains(browseSaveJS, want) {
			t.Errorf("browseSaveJS does not contain %q", want)
		}
	}
	// It goes through Fprintf, which would read one as a format directive.
	if strings.Contains(browseSaveJS, "%") {
		t.Error("browseSaveJS contains a percent sign")
	}
}

// Belt as well as braces: the page hides the button, and the endpoint refuses
// anyway. Without this, uniquePath quietly wrote "<name>-2.jpg" beside the
// original — there are several such pairs in the real storage.
func TestSaveRefusesSomethingAlreadyHeld(t *testing.T) {
	home := saveHome(t)
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")
	if err := os.WriteFile(filepath.Join(dl, "1786538860509716.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	form := url.Values{
		"url":  {"https://example.invalid/1786538860509716.jpg"},
		"name": {"1786538860509716.jpg"},
	}
	r := httptest.NewRequest(http.MethodPost, "/save", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handleBrowseSave(w, r, &http.Client{}, home)

	if w.Code != http.StatusConflict {
		t.Fatalf("second save returned %d, want 409", w.Code)
	}
	// And it must refuse before fetching: that URL does not resolve, so a
	// download attempt would surface as 502.
	if strings.Contains(w.Body.String(), "download failed") {
		t.Error("it went to the network before checking what it already had")
	}
	entries, _ := os.ReadDir(dl)
	if len(entries) != 2 { // the file and the nature/ dir
		t.Errorf("a duplicate was written: %d entries", len(entries))
	}
}

// Saving what anon said, rather than a screenshot of it.
func TestSaveTextWritesThePostAndThenRefusesTwice(t *testing.T) {
	home := saveHome(t)
	thread := `{"posts":[{"no":123,"time":1750000000,"com":"first line<br>second &gt; line"}]}`
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(thread))
	}))
	defer origin.Close()

	// The handler re-reads the thread through refFromRequest, so pointing
	// ?host= at the test server exercises the real path rather than a seam cut
	// into the code for the test's benefit.
	host := strings.TrimPrefix(origin.URL, "https://")
	post := func() *httptest.ResponseRecorder {
		form := url.Values{"board": {"g"}, "thread": {"456"}, "no": {"123"}}
		r := httptest.NewRequest(http.MethodPost,
			"/savetext?host="+url.QueryEscape(host)+"&board=g&id=456",
			strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handleBrowseSaveText(w, r, origin.Client(), home)
		return w
	}

	w := post()
	if w.Code != http.StatusOK {
		t.Fatalf("save text returned %d: %s", w.Code, w.Body.String())
	}
	dest := filepath.Join(home, ".local", "share", "threadkeep-data", "posts", "g-456-123.md")
	b, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("nothing written: %v", err)
	}
	body := string(b)
	// The text itself, with the HTML the board sends turned back into text.
	if !strings.Contains(body, "first line\nsecond > line") {
		t.Errorf("post text not saved as text: %q", body)
	}
	// And where it came from, which is exactly what a screenshot loses.
	for _, want := range []string{"/g/ #123", "**Thread:** 456", "**Saved:**"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q from the saved file", want)
		}
	}

	if w2 := post(); w2.Code != http.StatusConflict {
		t.Errorf("saving the same post again returned %d, want 409", w2.Code)
	}
}
