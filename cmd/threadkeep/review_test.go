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

// reviewHome plants two saved files -- one at the top level and one in a
// subfolder, since /save can put them in either -- and returns the home.
func reviewHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")
	if err := os.MkdirAll(filepath.Join(dl, "nature"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(dl, "123.jpg"),
		filepath.Join(dl, "nature", "456.png"),
	} {
		if err := os.WriteFile(p, []byte("not really an image, but bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CONTENT_SAVE_ROOT", filepath.Join(home, ".local", "share", "threadkeep-data"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no storages declared: nothing guarded
	return home
}

func TestReviewFileServesOnlySavedContent(t *testing.T) {
	home := reviewHome(t)
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")

	req := httptest.NewRequest(http.MethodGet,
		"/file?item="+encodeItemID(filepath.Join(dl, "123.jpg")), nil)
	w := httptest.NewRecorder()
	handleReviewFile(w, req, home)
	if w.Code != http.StatusOK {
		t.Fatalf("a saved file returned %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), "not really an image") {
		t.Error("the file's own bytes were not served")
	}

	// Anything outside collection is refused. The server listens on localhost
	// only, but "nobody else can reach it" is not a reason to hand out
	// arbitrary paths -- the item id is base64 of a path and arrives from the
	// page, so it is input like any other.
	for _, bad := range []string{
		"/etc/passwd",
		filepath.Join(home, ".ssh", "id_ed25519"),
		filepath.Join(dl, "..", "..", "..", ".bashrc"),
	} {
		req := httptest.NewRequest(http.MethodGet, "/file?item="+encodeItemID(bad), nil)
		w := httptest.NewRecorder()
		handleReviewFile(w, req, home)
		if w.Code == http.StatusOK {
			t.Errorf("served a file outside collection: %s", bad)
		}
	}

	req = httptest.NewRequest(http.MethodGet, "/file?item="+encodeItemID(dl), nil)
	w = httptest.NewRecorder()
	handleReviewFile(w, req, home)
	if w.Code == http.StatusOK {
		t.Error("served a directory")
	}
}

// The page's whole purpose is showing you the thing you are filing. A row with
// no thumbnail is the inventory it used to be.
func TestReviewIndexShowsThumbnails(t *testing.T) {
	home := reviewHome(t)
	w := httptest.NewRecorder()
	handleReviewIndex(w, httptest.NewRequest(http.MethodGet, "/", nil), home)

	body := w.Body.String()
	if !strings.Contains(body, `<img src="/file?item=`) {
		t.Error("no image thumbnails on the review page")
	}
	if !strings.Contains(body, `loading="lazy"`) {
		t.Error("thumbnails must be lazy: there can be hundreds, several megabytes each")
	}
	if got := strings.Count(body, `class="row"`); got != 2 {
		t.Errorf("expected both saved files, got %d rows", got)
	}
	// The number lives in its own span so a delete can decrement it without
	// reloading the page; the id is what the footer script looks for.
	if !strings.Contains(body, `<span id="count">2</span> items`) {
		t.Error("no item count shown")
	}
}

// Filing an item keeps it inside the storage. It used to leave: the two buttons
// published into external reader's content folder and copied media into the reader's
// media/images, so a filed picture existed twice, once of them unencrypted
// outside the storage. Removed 2026-08-19 -- this pins that a move stays home.
func TestMoveKeepsItemInsideTheStorage(t *testing.T) {
	home := reviewHome(t)
	root := filepath.Join(home, ".local", "share", "threadkeep-data")
	src := filepath.Join(root, "downloads", "123.jpg")

	form := url.Values{"item": {encodeItemID(src)}, "folder": {"nature"}}
	req := httptest.NewRequest(http.MethodPost, "/move", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handleReviewMove(w, req, home)

	if w.Code != http.StatusSeeOther {
		t.Fatalf("move returned %d, want 303: %s", w.Code, w.Body.String())
	}
	moved := filepath.Join(root, "downloads", "nature", "123.jpg")
	if _, err := os.Stat(moved); err != nil {
		t.Fatalf("file is not in its new folder: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("the original is still there -- a move must not leave a copy")
	}
	// Nothing may appear outside the storage root. The old behaviour wrote into
	// ~/.local/share/other-app/... , which this catches.
	filepath.Walk(home, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return nil
		}
		if !strings.HasPrefix(p, root+string(filepath.Separator)) {
			t.Errorf("a file was written outside the storage: %s", p)
		}
		return nil
	})
}

func TestMoveRejectsUnsafeFolderNames(t *testing.T) {
	home := reviewHome(t)
	src := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "123.jpg")
	for _, bad := range []string{"../escape", "/etc", "a/b", ".."} {
		form := url.Values{"item": {encodeItemID(src)}, "folder": {bad}}
		req := httptest.NewRequest(http.MethodPost, "/move", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handleReviewMove(w, req, home)
		if w.Code == http.StatusSeeOther {
			t.Errorf("accepted unsafe folder name %q", bad)
		}
	}
}

// Getting a copy out of the collection. Without ?dl=1 the same URL must still
// render inline, because that is what the page's own <img> tags use.
func TestSavedFileCanBeDownloaded(t *testing.T) {
	home := reviewHome(t)
	item := encodeItemID(filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "123.jpg"))

	w := httptest.NewRecorder()
	handleReviewFile(w, httptest.NewRequest(http.MethodGet, "/file?item="+item+"&dl=1", nil), home)
	if w.Code != http.StatusOK {
		t.Fatalf("download returned %d, want 200", w.Code)
	}
	cd := w.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment") {
		t.Errorf("Content-Disposition is %q -- the browser will display it, not save it", cd)
	}
	if !strings.Contains(cd, `filename="123.jpg"`) {
		t.Errorf("download would not keep its name: %q", cd)
	}
	if !strings.Contains(w.Body.String(), "not really an image") {
		t.Error("the file's own bytes were not served")
	}

	w = httptest.NewRecorder()
	handleReviewFile(w, httptest.NewRequest(http.MethodGet, "/file?item="+item, nil), home)
	if w.Header().Get("Content-Disposition") != "" {
		t.Error("a plain view is being forced to download; the thumbnails use this URL")
	}
}

// A quote or a newline in a filename would otherwise end the header early.
// Board files are timestamps so this cannot happen today, but the name reaches
// a response header either way.
func TestAttachmentNameCannotBreakTheHeader(t *testing.T) {
	for in, want := range map[string]string{
		`123.jpg`:        `123.jpg`,
		`a"b.jpg`:        `a_b.jpg`,
		"a\nb.jpg":       `a_b.jpg`,
		`back\slash.jpg`: `back_slash.jpg`,
		``:               `download`,
	} {
		if got := attachmentName(in); got != want {
			t.Errorf("attachmentName(%q) = %q, want %q", in, got, want)
		}
	}
}

// The page used to render an <a href="...&dl=1" download> arrow per item, and
// this asserted it. Replaced on 2026-09-04 by a labelled button that files the
// copy itself -- see TestSavedPageHasARealDownloadButton. The ?dl=1 form of
// /file is untouched and still tested above; the page simply no longer uses
// it, because a browser download cannot choose a folder or dodge a name that
// is taken, which is the whole reason the button exists.

// Deleting from the saved page must leave you on the saved page.
//
// It did not: handleReviewDelete redirected to "/" whatever asked it, which is
// the collection under `content review` and the BOARD LIST inside browse. So
// deleting one picture from /saved dropped you out of the collection, and
// clearing out several meant navigating back in between each one.
func TestDeleteReturnsToThePageItWasAskedFrom(t *testing.T) {
	for _, c := range []struct{ back, want string }{
		{"/saved", "/saved"},             // inside browse
		{"/", "/"},                       // `content review`
		{"", "/"},                        // no field at all
		{"https://example.invalid", "/"}, // not a page here
		{"//example.invalid", "/"},       // protocol-relative, same trick
		{"/saved/../../etc", "/"},        // not the literal page either
	} {
		home := reviewHome(t)
		src := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "123.jpg")
		form := url.Values{"item": {encodeItemID(src)}}
		if c.back != "" {
			form.Set("back", c.back)
		}
		req := httptest.NewRequest(http.MethodPost, "/delete", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handleReviewDelete(w, req, home)

		if w.Code != http.StatusSeeOther {
			t.Fatalf("back=%q: delete returned %d, want 303: %s", c.back, w.Code, w.Body.String())
		}
		if got := w.Header().Get("Location"); got != c.want {
			t.Errorf("back=%q sent you to %q, want %q", c.back, got, c.want)
		}
		if _, err := os.Stat(src); !os.IsNotExist(err) {
			t.Errorf("back=%q: the file was not deleted", c.back)
		}
	}
}

// The page deletes with fetch() and removes the tile itself, so the answer
// carries no redirect for it to follow.
func TestDeleteFromThePageDoesNotReloadIt(t *testing.T) {
	home := reviewHome(t)
	src := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "123.jpg")

	form := url.Values{"item": {encodeItemID(src)}, "ajax": {"1"}}
	req := httptest.NewRequest(http.MethodPost, "/delete", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handleReviewDelete(w, req, home)

	if w.Code != http.StatusNoContent {
		t.Fatalf("delete returned %d, want 204: %s", w.Code, w.Body.String())
	}
	if loc := w.Header().Get("Location"); loc != "" {
		t.Errorf("still redirecting to %q, which reloads the whole collection", loc)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Error("the file is still there")
	}
	// And the script that sends it is actually on the page.
	page := httptest.NewRecorder()
	handleReviewIndex(page, httptest.NewRequest(http.MethodGet, "/saved", nil), home)
	if !strings.Contains(page.Body.String(), `class="delform"`) {
		t.Error("the delete form is not marked for the script that intercepts it")
	}
}

// download posts one item and returns where the server says it landed.
func download(t *testing.T, home, src string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	form := url.Values{"item": {encodeItemID(src)}, "ajax": {"1"}}
	req := httptest.NewRequest(http.MethodPost, "/download", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handleReviewDownload(w, req, home)
	return w, strings.TrimSpace(w.Body.String())
}

// Pictures go to Pictures, video goes to Videos -- and so do gifs, which is
// the owner's filing, not the MIME type's opinion.
func TestDownloadFilesByWhatTheFileIs(t *testing.T) {
	home := reviewHome(t)
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")

	for _, c := range []struct{ name, folder string }{
		{"a.jpg", "Pictures"},
		{"b.png", "Pictures"},
		{"c.webp", "Pictures"},
		{"d.gif", "Videos"},
		{"e.webm", "Videos"},
		{"f.mp4", "Videos"},
		{"g.md", "Downloads"}, // a thread archive: neither, so not nowhere
	} {
		src := filepath.Join(dl, c.name)
		if err := os.WriteFile(src, []byte("bytes of "+c.name), 0o600); err != nil {
			t.Fatal(err)
		}
		w, dest := download(t, home, src)
		if w.Code != http.StatusOK {
			t.Errorf("%s: download returned %d: %s", c.name, w.Code, dest)
			continue
		}
		want := filepath.Join(home, c.folder, c.name)
		if dest != want {
			t.Errorf("%s went to %s, want %s", c.name, dest, want)
		}
		got, err := os.ReadFile(want)
		if err != nil {
			t.Errorf("%s: nothing at the destination: %v", c.name, err)
			continue
		}
		if string(got) != "bytes of "+c.name {
			t.Errorf("%s: copied the wrong bytes: %q", c.name, got)
		}
		// And the original stays in the storage. This is a copy, not a move.
		if _, err := os.Stat(src); err != nil {
			t.Errorf("%s was removed from the storage by a download", c.name)
		}
	}
}

// The whole point of the request: a second copy must never replace the first.
func TestDownloadNeverReplacesAFileAlreadyThere(t *testing.T) {
	home := reviewHome(t)
	src := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "123.jpg")

	_, first := download(t, home, src)
	_, second := download(t, home, src)
	_, third := download(t, home, src)

	pics := filepath.Join(home, "Pictures")
	for i, c := range []struct{ got, want string }{
		{first, filepath.Join(pics, "123.jpg")},
		{second, filepath.Join(pics, "123(2).jpg")},
		{third, filepath.Join(pics, "123(3).jpg")},
	} {
		if c.got != c.want {
			t.Errorf("copy %d landed at %s, want %s", i+1, c.got, c.want)
		}
		if _, err := os.Stat(c.want); err != nil {
			t.Errorf("copy %d is not on disk: %v", i+1, err)
		}
	}
	entries, _ := os.ReadDir(pics)
	if len(entries) != 3 {
		t.Errorf("%d files in Pictures after three downloads, want 3 -- one replaced another", len(entries))
	}
	// The numbering goes before the extension, or the file stops being a jpg.
	if filepath.Ext(second) != ".jpg" {
		t.Errorf("%s is no longer a .jpg", second)
	}
}

// A half-finished copy must leave nothing, rather than a truncated picture
// that looks real. Reading a directory as if it were a file fails partway
// through in exactly that way.
func TestAFailedDownloadLeavesNothingBehind(t *testing.T) {
	home := reviewHome(t)
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")
	if err := os.MkdirAll(filepath.Join(dl, "notafile.jpg"), 0o700); err != nil {
		t.Fatal(err)
	}
	w, body := download(t, home, filepath.Join(dl, "notafile.jpg"))
	if w.Code == http.StatusOK {
		t.Fatalf("a directory was reported as downloaded: %s", body)
	}
	if entries, err := os.ReadDir(filepath.Join(home, "Pictures")); err == nil && len(entries) != 0 {
		t.Errorf("a failed download left %d files behind: %v", len(entries), entries)
	}
}

// Folder names are not English everywhere. The desktop declares them and this
// has to read that, or a French desktop gets a second Pictures nobody opens.
func TestDownloadFollowsTheDesktopsOwnFolderNames(t *testing.T) {
	home := reviewHome(t)
	cfg := os.Getenv("XDG_CONFIG_HOME")
	conf := "XDG_PICTURES_DIR=\"$HOME/Images\"\nXDG_VIDEOS_DIR=\"$HOME/Vidéos\"\n"
	if err := os.WriteFile(filepath.Join(cfg, "user-dirs.dirs"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "123.jpg")
	if _, dest := download(t, home, src); dest != filepath.Join(home, "Images", "123.jpg") {
		t.Errorf("picture landed at %s, want the declared Images folder", dest)
	}

	clip := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "9.gif")
	if err := os.WriteFile(clip, []byte("gif"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, dest := download(t, home, clip); dest != filepath.Join(home, "Vidéos", "9.gif") {
		t.Errorf("gif landed at %s, want the declared Vidéos folder", dest)
	}
}

// "$HOME/" is how a desktop says a folder is not separate. Following it
// literally would drop pictures loose in the home directory.
func TestDownloadIgnoresAFolderDeclaredAsHomeItself(t *testing.T) {
	home := reviewHome(t)
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if err := os.WriteFile(filepath.Join(cfg, "user-dirs.dirs"),
		[]byte("XDG_PICTURES_DIR=\"$HOME/\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "123.jpg")
	if _, dest := download(t, home, src); dest != filepath.Join(home, "Pictures", "123.jpg") {
		t.Errorf("landed at %s; a folder declared as home itself should fall back", dest)
	}
}

func TestDownloadRefusesAnythingOutsidecollection(t *testing.T) {
	home := reviewHome(t)
	for _, bad := range []string{"/etc/passwd", filepath.Join(home, ".ssh", "id_ed25519")} {
		if w, _ := download(t, home, bad); w.Code != http.StatusBadRequest {
			t.Errorf("download of %s returned %d, want 400", bad, w.Code)
		}
	}
}

// It is a button now, in a form, not a link with an arrow on it.
func TestSavedPageHasARealDownloadButton(t *testing.T) {
	home := reviewHome(t)
	w := httptest.NewRecorder()
	handleReviewIndex(w, httptest.NewRequest(http.MethodGet, "/saved", nil), home)

	body := w.Body.String()
	if got := strings.Count(body, `action="/download"`); got != 2 {
		t.Errorf("%d download forms for 2 saved items", got)
	}
	if !strings.Contains(body, `<button type="submit" title="copy into Pictures or Videos`) {
		t.Error("the download control is not a labelled button")
	}
	if !strings.Contains(body, ">download</button>") {
		t.Error("the download button has no visible label")
	}
	// And it says what it costs: the copy leaves the storage.
	if !strings.Contains(body, "outside the storage") {
		t.Error("nothing warns that the copy is not encrypted")
	}
}

// A tripwire, not a real test of behaviour -- Go cannot run the page's
// JavaScript, so this pins the one line that already went wrong.
//
// The first version of the delete script read the hidden field as
// form.elements['item']. form.elements is an HTMLFormControlsCollection,
// which inherits item() from HTMLCollection, and a named lookup is only
// visible when nothing on the prototype chain already owns the name. So it
// returned the METHOD, .value was undefined, and the browser posted the
// literal string "undefined" -- nine characters, an impossible length for
// base64 -- so every delete came back "bad item".
//
// Every Go test here passed throughout, because none of them run a browser.
func TestDeleteScriptDoesNotUseTheCollidingLookup(t *testing.T) {
	if strings.Contains(reviewPageFooter, "elements['item']") ||
		strings.Contains(reviewPageFooter, `elements["item"]`) {
		t.Error(`form.elements['item'] returns HTMLCollection.prototype.item, not the input; ` +
			`use form.querySelector('input[name="item"]')`)
	}
	if !strings.Contains(reviewPageFooter, `querySelector('input[name="item"]')`) {
		t.Error("the delete script no longer reads the item id by selector")
	}
}

// Deleting a picture takes the words saved beside it too. A note about
// something that is no longer there is worse than no note.
func TestDeleteTakesTheCompanionTextWithIt(t *testing.T) {
	home := reviewHome(t)
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")
	pic := filepath.Join(dl, "123.jpg")
	note := filepath.Join(dl, "123.md")
	if err := os.WriteFile(note, []byte("**Saved:** 2026-09-04\n\nwhat anon said"), 0o600); err != nil {
		t.Fatal(err)
	}

	form := url.Values{"item": {encodeItemID(pic)}, "ajax": {"1"}}
	req := httptest.NewRequest(http.MethodPost, "/delete", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	handleReviewDelete(w, req, home)

	if w.Code != http.StatusNoContent {
		t.Fatalf("delete returned %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(note); !os.IsNotExist(err) {
		t.Error("the saved text was left behind pointing at a deleted picture")
	}
}

// Nothing outside the storage can be deleted, however the item id is spelled.
func TestDeleteRefusesAnythingOutsidecollection(t *testing.T) {
	home := reviewHome(t)
	outside := filepath.Join(home, "keepme.txt")
	if err := os.WriteFile(outside, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{outside, "/etc/passwd",
		filepath.Join(home, ".local", "share", "threadkeep-data", "downloads", "..", "..", "keepme.txt")} {
		form := url.Values{"item": {encodeItemID(bad)}}
		req := httptest.NewRequest(http.MethodPost, "/delete", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handleReviewDelete(w, req, home)
		if w.Code != http.StatusBadRequest {
			t.Errorf("delete of %s returned %d, want 400", bad, w.Code)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("a file outside the storage was deleted")
	}
}

// An empty page has two very different causes that look identical, and telling
// them apart is the difference between "you saved nothing" and "everything you
// saved is sealed behind a passphrase".
func TestReviewIndexDistinguishesUnmountedFromEmpty(t *testing.T) {
	home := t.TempDir()
	mp := filepath.Join(home, ".local", "share", "threadkeep-data")
	if err := os.MkdirAll(mp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONTENT_SAVE_ROOT", mp)

	// Nothing declared as a storage: genuinely empty.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	w := httptest.NewRecorder()
	handleReviewIndex(w, httptest.NewRequest(http.MethodGet, "/", nil), home)
	if !strings.Contains(w.Body.String(), "No saved items yet") {
		t.Error("an empty collection should say so plainly")
	}

	// Declared as a storage and not mounted: locked, not empty.
	t.Setenv("CONTENT_REQUIRE_MOUNT", "1")
	w = httptest.NewRecorder()
	handleReviewIndex(w, httptest.NewRequest(http.MethodGet, "/", nil), home)
	if !strings.Contains(w.Body.String(), "storage path is not mounted") {
		t.Errorf("a locked storage was reported as an empty one: %q", w.Body.String())
	}
}
