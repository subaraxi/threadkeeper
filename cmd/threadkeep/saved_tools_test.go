package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const companionBody = "# /x/ #1\n\n**Thread:** 1  \n**File:** f  \n**Saved:** 2026-12-28\n\nwords that were saved\n"

// plant writes files under downloads/ and returns that folder.
func plant(t *testing.T, home string, files map[string]string) string {
	t.Helper()
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")
	for name, body := range files {
		p := filepath.Join(dl, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dl
}

func postReview(home string, h func(http.ResponseWriter, *http.Request, string), path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h(w, req, home)
	return w
}

type bulkAnswer struct {
	Copied, Already, Failed int
	Gone                    []string
}

func downloadNoText(t *testing.T, home string) bulkAnswer {
	t.Helper()
	w := postReview(home, handleReviewDownload, "/download", url.Values{"set": {"notext"}, "ajax": {"1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("download of pictures without text returned %d: %s", w.Code, w.Body.String())
	}
	var a bulkAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatalf("answer is not JSON: %v: %s", err, w.Body.String())
	}
	return a
}

func namesIn(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

// reviewHome plants 123.jpg and nature/456.png, neither with text.
func TestNoTextDownloadTakesOnlyPicturesWithoutText(t *testing.T) {
	home := reviewHome(t)
	dl := plant(t, home, map[string]string{
		"with.jpg": "has text", "with.md": companionBody,
		"clip.webm": "a video", "anim.gif": "a gif",
		// Text left at the top by an old move: the picture had text.
		"nature/moved.jpg": "moved", "moved.md": companionBody,
	})
	a := downloadNoText(t, home)
	if a.Copied != 3 || a.Failed != 0 {
		t.Errorf("answer %+v, want 3 copied and 0 failed", a)
	}
	if got := namesIn(t, filepath.Join(home, "Pictures", "Saved without text")); got != "123.jpg 456.png anim.gif" {
		t.Errorf("copied %q", got)
	}
	// Copied ones leave the page. Everything else stays where it was.
	if len(a.Gone) != 3 {
		t.Errorf("%d pictures reported as taken off the page, want 3", len(a.Gone))
	}
	if got := namesIn(t, dl); got != "clip.webm moved.md nature with.jpg with.md" {
		t.Errorf("downloads now holds %q", got)
	}
	if got := namesIn(t, filepath.Join(dl, "nature")); got != "moved.jpg" {
		t.Errorf("nature now holds %q", got)
	}
	// Off the page is not erased: the originals are still in the storage.
	removed := filepath.Join(filepath.Dir(dl), "removed")
	if got := namesIn(t, removed) + "|" + namesIn(t, filepath.Join(removed, "nature")); got != "123.jpg anim.gif nature|456.png" {
		t.Errorf("kept originals: %q", got)
	}
}

func putBack(t *testing.T, home string) {
	t.Helper()
	w := postReview(home, handleReviewDownload, "/download", url.Values{"set": {"putback"}, "back": {"/saved"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/saved" {
		t.Fatalf("put back returned %d to %q: %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
}

func TestPutBackThenCopyAgainSkipsWhatIsThere(t *testing.T) {
	home := reviewHome(t)
	// Same name as the top-level one, another picture: both must come out.
	dl := plant(t, home, map[string]string{"nature/123.jpg": "a different picture"})
	if a := downloadNoText(t, home); a.Copied != 3 {
		t.Fatalf("first time %+v, want 3 copied", a)
	}
	putBack(t, home)
	if got := namesIn(t, dl) + "|" + namesIn(t, filepath.Join(dl, "nature")); got != "123.jpg nature|123.jpg 456.png" {
		t.Errorf("after putting back, the saver holds %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dl, "nature", "123.jpg")); string(b) != "a different picture" {
		t.Errorf("the wrong picture came back: %q", b)
	}
	if a := downloadNoText(t, home); a.Copied != 0 || a.Already != 3 || len(a.Gone) != 3 {
		t.Errorf("second time %+v, want 0 copied, 3 already there, 3 off the page", a)
	}
	if got := namesIn(t, filepath.Join(home, "Pictures", "Saved without text")); got != "123(2).jpg 123.jpg 456.png" {
		t.Errorf("folder holds %q", got)
	}
}

// Saved again after being taken off, then taken off again: neither original
// may replace the other.
func TestTakingOffNeverReplacesAnEarlierOne(t *testing.T) {
	home := reviewHome(t)
	dl := plant(t, home, nil)
	downloadNoText(t, home)
	plant(t, home, map[string]string{"123.jpg": "a newer picture"})
	downloadNoText(t, home)
	if got := namesIn(t, filepath.Join(filepath.Dir(dl), "removed")); got != "123-2.jpg 123.jpg nature" {
		t.Errorf("kept originals: %q", got)
	}
}

// The copy is what makes taking it off safe, so no copy means it stays.
func TestAPictureThatCouldNotBeCopiedStays(t *testing.T) {
	home := reviewHome(t)
	dl := plant(t, home, nil)
	pics := filepath.Join(home, "Pictures", "Saved without text")
	if err := os.MkdirAll(pics, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pics, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(pics, 0o700)
	if a := downloadNoText(t, home); a.Failed != 2 || len(a.Gone) != 0 {
		t.Errorf("%+v, want 2 failed and none off the page", a)
	}
	if got := namesIn(t, dl); got != "123.jpg nature" {
		t.Errorf("the saver holds %q", got)
	}
}

func TestSavedPageOffersToPutBack(t *testing.T) {
	home := reviewHome(t)
	downloadNoText(t, home)
	w := httptest.NewRecorder()
	handleReviewIndex(w, httptest.NewRequest(http.MethodGet, "/saved", nil), home)
	if !strings.Contains(w.Body.String(), `<span id="removed-count">2</span>`) {
		t.Error("an emptied page does not offer to put the pictures back")
	}
}

func TestNoTextDownloadRefusesLockedStorage(t *testing.T) {
	home := reviewHome(t)
	t.Setenv("CONTENT_REQUIRE_MOUNT", "1") // the temp folder is not a mount
	w := postReview(home, handleReviewDownload, "/download", url.Values{"set": {"notext"}, "ajax": {"1"}})
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("locked storage returned %d, want 503", w.Code)
	}
}

func TestSavedPageOffersTheNoTextDownload(t *testing.T) {
	home := reviewHome(t)
	plant(t, home, map[string]string{"with.jpg": "x", "with.md": companionBody})
	w := httptest.NewRecorder()
	handleReviewIndex(w, httptest.NewRequest(http.MethodGet, "/saved", nil), home)
	body := w.Body.String()
	for _, want := range []string{
		`Download pictures without text (<span id="notext-count">2</span>)`,
		filepath.Join(home, "Pictures", "Saved without text"),
		`action="/download?set=notext"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if got := strings.Count(body, `data-notext="1"`); got != 2 {
		t.Errorf("%d tiles marked as having no text, want 2", got)
	}
}

func move(home, path, folder string) *httptest.ResponseRecorder {
	return postReview(home, handleReviewMove, "/move",
		url.Values{"item": {encodeItemID(path)}, "folder": {folder}, "back": {"/saved"}})
}

func TestMoveTakesTheTextAlong(t *testing.T) {
	home := reviewHome(t)
	dl := plant(t, home, map[string]string{"with.jpg": "x", "with.md": companionBody})
	w := move(home, filepath.Join(dl, "with.jpg"), "nature")
	if got := w.Header().Get("Location"); got != "/saved" {
		t.Errorf("after a move the page goes to %q, want /saved", got)
	}
	if companionNote(filepath.Join(dl, "nature", "with.jpg")) != "words that were saved" {
		t.Error("the picture lost its text")
	}
	if _, err := os.Stat(filepath.Join(dl, "with.md")); !os.IsNotExist(err) {
		t.Error("the text was left behind")
	}
}

// Two different pictures with one name, each with its own words.
func TestMoveNeverMixesTwoTexts(t *testing.T) {
	home := reviewHome(t)
	other := strings.Replace(companionBody, "words that were saved", "other words", 1)
	dl := plant(t, home, map[string]string{
		"with.jpg": "x", "with.md": companionBody,
		"nature/with.png": "y", "nature/with.md": other,
	})
	move(home, filepath.Join(dl, "with.jpg"), "nature")
	if got := companionNote(filepath.Join(dl, "nature", "with.png")); got != "other words" {
		t.Errorf("the picture already there now says %q", got)
	}
	if got := companionNote(filepath.Join(dl, "nature", "with-2.jpg")); got != "words that were saved" {
		t.Errorf("the moved picture says %q", got)
	}
}

func TestMoveToTheSameFolderChangesNothing(t *testing.T) {
	home := reviewHome(t)
	dl := plant(t, home, nil)
	move(home, filepath.Join(dl, "nature", "456.png"), "nature")
	if got := namesIn(t, filepath.Join(dl, "nature")); got != "456.png" {
		t.Errorf("folder now holds %q", got)
	}
}

func pick(home, set string, ids ...string) *httptest.ResponseRecorder {
	return postReview(home, handleReviewDownload, "/download", url.Values{"set": {set}, "ajax": {"1"}, "item": ids})
}

// The words were saved by accident: the picture goes out, and its text stays
// with the original instead of being copied or lost.
func TestSelectedPicturesGoOutAndUndoBringsBackOnlyThem(t *testing.T) {
	home := reviewHome(t)
	dl := plant(t, home, map[string]string{"with.jpg": "x", "with.md": companionBody, "clip.webm": "v"})
	downloadNoText(t, home) // taken off earlier: the undo below must not touch these

	w := pick(home, "selected", encodeItemID(filepath.Join(dl, "with.jpg")), encodeItemID(filepath.Join(dl, "clip.webm")))
	var a struct {
		Copied     int
		Gone, Kept []string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.Copied != 2 || len(a.Gone) != 2 || len(a.Kept) != 2 {
		t.Fatalf("code %d, answer %s", w.Code, w.Body.String())
	}
	if got := namesIn(t, filepath.Join(home, "Pictures", "Saved without text")); got != "123.jpg 456.png clip.webm with.jpg" {
		t.Errorf("copied %q", got)
	}
	if got := namesIn(t, dl); got != "nature" {
		t.Errorf("the saver still holds %q", got)
	}
	if got := companionNote(filepath.Join(filepath.Dir(dl), "removed", "with.jpg")); got != "words that were saved" {
		t.Errorf("the original's text is now %q", got)
	}
	if n := len(removedPictures(home)); n != 4 {
		t.Errorf("%d pictures counted as taken off, want 4: a text is not a picture", n)
	}

	if w := pick(home, "putback", a.Kept...); w.Code >= 400 {
		t.Fatalf("undo returned %d: %s", w.Code, w.Body.String())
	}
	if got := namesIn(t, dl); got != "clip.webm nature with.jpg with.md" {
		t.Errorf("after undo the saver holds %q", got)
	}
	if n := len(removedPictures(home)); n != 2 {
		t.Errorf("undo touched the others: %d still off the page, want 2", n)
	}
}

func TestSelectedRefusesAnythingButSavedMedia(t *testing.T) {
	home := reviewHome(t)
	dl := plant(t, home, map[string]string{"with.jpg": "x", "with.md": companionBody})
	outside := filepath.Join(home, "private.jpg")
	if err := os.WriteFile(outside, []byte("not yours"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := encodeItemID(filepath.Join(dl, "with.jpg"))
	for _, bad := range []string{outside, filepath.Join(dl, "with.md"), dl, filepath.Join(dl, "..", "..", "..", "..", "private.jpg")} {
		for _, set := range []string{"selected", "putback"} {
			if w := pick(home, set, good, encodeItemID(bad)); w.Code != http.StatusBadRequest {
				t.Errorf("%s accepted %s: %d", set, bad, w.Code)
			}
		}
	}
	if w := pick(home, "selected"); w.Code != http.StatusBadRequest {
		t.Errorf("an empty selection returned %d", w.Code)
	}
	// One bad item means none of them moved.
	if got := namesIn(t, dl); got != "123.jpg nature with.jpg with.md" {
		t.Errorf("the saver holds %q", got)
	}
}
