package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hangUpAfter is a browser that goes away mid-download: it scrolled a lazy
// image out of view, navigated, or moved on from a video.
type hangUpAfter struct {
	written, limit int
}

func (h *hangUpAfter) Write(p []byte) (int, error) {
	if h.written >= h.limit {
		return 0, errors.New("connection reset by peer")
	}
	h.written += len(p)
	return len(p), nil
}

func cachePathFor(dir, mediaURL string) string {
	sum := sha256.Sum256([]byte(mediaURL))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+filepath.Ext(mediaURL))
}

// TestInterruptedLoadDoesNotPoisonTheCache is the video bug.
//
// The old code teed the download to the browser and to a temp file with
// io.MultiWriter, ignored io.Copy's error, and renamed the temp file into the
// cache regardless. io.MultiWriter stops at the FIRST writer that errors, so a
// browser hanging up stopped the copy — and the truncated, usually zero-byte,
// temp file was moved into the cache anyway and served from disk forever
// after. A truncated jpeg still draws something. A truncated webm does not
// play at all, which is what it looked like from the outside: "videos don't
// work".
func TestInterruptedLoadDoesNotPoisonTheCache(t *testing.T) {
	full := strings.Repeat("video bytes ", 30000) // ~360 KB
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(full)))
		io.WriteString(w, full)
	}))
	defer origin.Close()

	dir := t.TempDir()
	mediaURL := origin.URL + "/gif/123.webm"
	cachePath := cachePathFor(dir, mediaURL)

	resp, err := http.Get(mediaURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	browser := &hangUpAfter{limit: 40000}
	cacheFrom(resp.Body, browser, dir, cachePath, resp.ContentLength)

	fi, statErr := os.Stat(cachePath)
	if statErr == nil && fi.Size() < int64(len(full)) {
		t.Fatalf("a truncated file (%d of %d bytes) was written into the cache "+
			"and will be served from disk forever", fi.Size(), len(full))
	}
	// Either a complete file or none at all -- never a partial one.
	if statErr == nil && fi.Size() != int64(len(full)) {
		t.Fatalf("cached %d bytes, origin had %d", fi.Size(), len(full))
	}
	// And no temp files left lying around.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "download-") {
			t.Errorf("left a temp file behind: %s", e.Name())
		}
	}
}

// The browser hanging up must not stop the cache being filled. Before, it did
// -- so on a slow link the file had to be re-fetched from the origin every
// single time, which is the other half of why video was painful.
func TestCacheStillFillsWhenTheBrowserLeaves(t *testing.T) {
	full := strings.Repeat("x", 200000)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(full)))
		io.WriteString(w, full)
	}))
	defer origin.Close()

	dir := t.TempDir()
	mediaURL := origin.URL + "/gif/456.webm"
	cachePath := cachePathFor(dir, mediaURL)

	resp, err := http.Get(mediaURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	cacheFrom(resp.Body, &hangUpAfter{limit: 10}, dir, cachePath, resp.ContentLength)

	fi, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("nothing cached: %v", err)
	}
	if fi.Size() != int64(len(full)) {
		t.Errorf("cached %d bytes, want the whole %d", fi.Size(), len(full))
	}
}

// A short origin response — connection dropped upstream — must not be cached
// either, even though nothing on our side errored.
func TestShortOriginResponseIsNotCached(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		io.WriteString(w, strings.Repeat("y", 100)) // promises 100000, sends 100
	}))
	defer origin.Close()

	dir := t.TempDir()
	mediaURL := origin.URL + "/gif/789.webm"
	cachePath := cachePathFor(dir, mediaURL)

	resp, err := http.Get(mediaURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	cacheFrom(resp.Body, io.Discard, dir, cachePath, resp.ContentLength)
	if _, err := os.Stat(cachePath); err == nil {
		t.Error("cached a file shorter than the origin promised")
	}
}

// A clean full copy is cached, which is the point of the whole thing.
func TestCompleteCopyIsCached(t *testing.T) {
	full := strings.Repeat("z", 50000)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(full)))
		io.WriteString(w, full)
	}))
	defer origin.Close()

	dir := t.TempDir()
	mediaURL := origin.URL + "/gif/abc.webm"
	cachePath := cachePathFor(dir, mediaURL)

	resp, err := http.Get(mediaURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var got strings.Builder
	cacheFrom(resp.Body, &got, dir, cachePath, resp.ContentLength)

	if got.String() != full {
		t.Error("the browser did not receive the whole file")
	}
	b, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("nothing cached: %v", err)
	}
	if string(b) != full {
		t.Errorf("cached %d bytes, want %d", len(b), len(full))
	}
}

// A media download must not be killed for taking a long time. A video is
// exactly the thing that legitimately does: at ~146KB/s a 6MB webm needs about
// 40 seconds of healthy transfer, and a whole-request timeout turns "slow" into
// "impossible" -- the transfer dies mid-stream, the browser gets a truncated
// file it will not play, nothing is cached because the copy never finished, and
// the next attempt starts from zero and dies the same way.
//
// What may be bounded is a server that never starts answering.
func TestMediaClientDoesNotCapDownloadTime(t *testing.T) {
	body := strings.Repeat("slow", 5000)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		// Trickle it out over well past any fixed per-request ceiling would be
		// if one were measured in the same units.
		for i := 0; i < len(body); i += 1000 {
			end := i + 1000
			if end > len(body) {
				end = len(body)
			}
			io.WriteString(w, body[i:end])
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer origin.Close()

	dir := t.TempDir()
	mediaURL := origin.URL + "/gif/slow.webm"
	r := httptest.NewRequest(http.MethodGet,
		"/img?url="+strings.ReplaceAll(mediaURL, ":", "%3A"), nil)
	r.Header.Set("Range", "bytes=0-")
	w := httptest.NewRecorder()
	handleBrowseImg(w, r, mediaHTTPClient(), dir)

	if w.Body.Len() != len(body) {
		t.Fatalf("served %d bytes of %d -- the transfer was cut short", w.Body.Len(), len(body))
	}
	if _, err := os.Stat(cachePathFor(dir, mediaURL)); err != nil {
		t.Errorf("a slow but complete download was not cached: %v", err)
	}
}
