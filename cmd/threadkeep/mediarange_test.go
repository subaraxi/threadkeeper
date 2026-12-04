package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// countingOrigin serves a fixed body and records what was asked for.
func countingOrigin(body string, hits *[]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits = append(*hits, r.Header.Get("Range"))
		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			io.WriteString(w, body)
			return
		}
		// Enough of a range server for the test: only "bytes=N-" is used.
		var start int
		fmt.Sscanf(rng, "bytes=%d-", &start)
		if start > len(body) {
			start = len(body)
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
		w.Header().Set("Content-Length", fmt.Sprint(len(body)-start))
		w.WriteHeader(http.StatusPartialContent)
		io.WriteString(w, body[start:])
	}))
}

// A media element opens with "Range: bytes=0-" -- the whole file, phrased as a
// range. Answering that with a range fetch left the cache empty, so the next
// play downloaded the same video all over again. Over a ~146KB/s link that is
// the difference between slow once and slow every time.
func TestWholeFileRangeFillsTheCache(t *testing.T) {
	body := strings.Repeat("webm", 20000) // 80 KB
	var hits []string
	origin := countingOrigin(body, &hits)
	defer origin.Close()

	dir := t.TempDir()
	mediaURL := origin.URL + "/wsg/1786819793950353.webm"
	target := "/img?url=" + strings.ReplaceAll(mediaURL, ":", "%3A")

	play := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.Header.Set("Range", "bytes=0-")
		w := httptest.NewRecorder()
		handleBrowseImg(w, r, origin.Client(), dir)
		return w
	}

	first := play()
	if first.Code != http.StatusPartialContent {
		t.Fatalf("a range request got %d, want 206", first.Code)
	}
	if got := first.Header().Get("Content-Range"); got != fmt.Sprintf("bytes 0-%d/%d", len(body)-1, len(body)) {
		t.Errorf("Content-Range %q does not describe the whole file", got)
	}
	if first.Body.String() != body {
		t.Errorf("served %d bytes, want %d", first.Body.Len(), len(body))
	}
	if ct := first.Header().Get("Content-Type"); ct != "video/webm" {
		t.Errorf("Content-Type %q -- a browser will not play that", ct)
	}

	// And it must now be on disk, so the second play never touches the board.
	before := len(hits)
	second := play()
	if second.Body.String() != body {
		t.Errorf("second play served %d bytes, want %d", second.Body.Len(), len(body))
	}
	if len(hits) != before {
		t.Errorf("the second play went back to the board: %v", hits[before:])
	}
}

// Seeking into a file that is not cached still works, and does not poison the
// cache with the fragment it fetched.
func TestSeekRangeIsPassedThroughAndNotCached(t *testing.T) {
	body := strings.Repeat("z", 50000)
	var hits []string
	origin := countingOrigin(body, &hits)
	defer origin.Close()

	dir := t.TempDir()
	mediaURL := origin.URL + "/wsg/999.webm"
	r := httptest.NewRequest(http.MethodGet,
		"/img?url="+strings.ReplaceAll(mediaURL, ":", "%3A"), nil)
	r.Header.Set("Range", "bytes=20000-")
	w := httptest.NewRecorder()
	handleBrowseImg(w, r, origin.Client(), dir)

	if w.Code != http.StatusPartialContent {
		t.Fatalf("seek got %d, want 206", w.Code)
	}
	if w.Body.Len() != len(body)-20000 {
		t.Errorf("served %d bytes, want %d", w.Body.Len(), len(body)-20000)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "download-") {
			t.Errorf("a partial fetch was cached as %s -- it is not the whole file", e.Name())
		}
	}
}

// Videos must not preload. A thread of twenty of them would otherwise start
// twenty downloads on one slow link the instant the page opens.
func TestVideosDoNotPreload(t *testing.T) {
	ref := ThreadRef{Board: "wsg", ID: "1"}
	got := renderPostMedia(ref, Post{No: 1, Tim: 1786819793950353, Ext: ".webm"}, map[string]bool{})
	if !strings.Contains(got, `preload="none"`) {
		t.Errorf("video does not set preload=none: %s", got)
	}
	if strings.Contains(got, `preload="metadata"`) {
		t.Error("video still preloads metadata on page load")
	}
}

// Pictures are shown full size, always. Thumbnails were tried and removed at
// the owner's instruction on 2026-08-26: cheaper on a slow link, and not what
// he wants to look at. This test exists so nobody reintroduces them as an
// optimisation.
func TestThreadShowsFullSizePictures(t *testing.T) {
	ref := ThreadRef{Board: "g", ID: "1"}
	got := renderPostMedia(ref, Post{No: 1, Tim: 1786538860509716, Ext: ".jpg"}, map[string]bool{})

	if strings.Contains(got, `class="thumb"`) || strings.Contains(got, "data-full=") {
		t.Errorf("picture is a thumbnail, not the full file: %s", got)
	}
	if !strings.Contains(got, "1786538860509716.jpg") {
		t.Errorf("not requesting the full-size file: %s", got)
	}
	if strings.Contains(got, "1786538860509716s.jpg") {
		t.Error("requesting 4chan's thumbnail instead of the picture")
	}
}

// A video gets the thumbnail as its poster: something to look at, and a frame
// to click, without downloading the video to find out what is in it.
func TestVideoHasAPoster(t *testing.T) {
	ref := ThreadRef{Board: "wsg", ID: "1"}
	got := renderPostMedia(ref, Post{No: 1, Tim: 1786819793950353, Ext: ".webm"}, map[string]bool{})
	if !strings.Contains(got, "poster=") {
		t.Errorf("video has no poster frame: %s", got)
	}
	if !strings.Contains(got, `preload="none"`) {
		t.Error("video still preloads")
	}
}

// Hosts other than 4chan have no confirmed thumbnail path, so they must get
// the full file rather than a guessed URL that 404s on every picture.
func TestNonFourchanHostFallsBackToFullImage(t *testing.T) {
	ref := ThreadRef{Board: "g", ID: "1", JSONURL: "https://example.org/g/res/1.json"}
	got := renderPostMedia(ref, Post{No: 1, Tim: 123, Ext: ".jpg"}, map[string]bool{})
	if strings.Contains(got, "/src/123.jpg") == false {
		t.Errorf("non-4chan host did not get its own full-image URL: %s", got)
	}
}
