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

func TestTimeCapsuleBuildServeReviewAndDelete(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "saves")
	t.Setenv("CONTENT_SAVE_ROOT", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))

	// Fake imageboard serving one thread JSON + one image.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/g/res/777.json":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"posts": []Post{
					{No: 777, Time: 1750000000, Sub: "Offline Guide", Com: "Main post with photo", Tim: 9001, Ext: ".jpg"},
					{No: 778, Time: 1750000100, Com: "&gt;&gt;777<br>&gt;greentext line<br>Great tip!"},
				},
			})
		case "/g/src/9001.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("fake-jpeg-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	// 1. POST /capsule builds standalone HTML + relative media.
	form := url.Values{"host": {u.Host}, "board": {"g"}, "id": {"777"}}
	req := httptest.NewRequest(http.MethodPost, "/capsule", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handleBrowseCapsule(rec, req, srv.Client(), srv.Client(), home)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /capsule = %d: %s", rec.Code, rec.Body.String())
	}
	var res capsuleResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("bad JSON response: %v", err)
	}
	if res.Dir != "g-777" || res.PostCount != 2 || res.MediaCount != 1 {
		t.Fatalf("unexpected capsule result: %+v", res)
	}

	// Verify standalone HTML has relative media path and reply links.
	htmlBytes, err := os.ReadFile(filepath.Join(root, "capsules", "g-777", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	htmlStr := string(htmlBytes)
	for _, want := range []string{"<title>Offline Guide</title>", `src="media/9001.jpg"`, `href="#p777"`, `href="#p778"`, `class="quote"`} {
		if !strings.Contains(htmlStr, want) {
			t.Errorf("capsule index.html missing %q", want)
		}
	}
	mediaBytes, err := os.ReadFile(filepath.Join(root, "capsules", "g-777", "media", "9001.jpg"))
	if err != nil || string(mediaBytes) != "fake-jpeg-bytes" {
		t.Fatalf("capsule media not saved cleanly: err=%v got=%q", err, string(mediaBytes))
	}

	// 2. Serve capsule via /capsule/view/ (both explicit index.html and dir/) and reject traversal.
	for _, vp := range []string{"/capsule/view/g-777/index.html", "/capsule/view/g-777/"} {
		vRec := httptest.NewRecorder()
		handleCapsuleView(vRec, httptest.NewRequest(http.MethodGet, vp, nil), home)
		if vRec.Code != 200 || !strings.Contains(vRec.Body.String(), "Offline Guide") {
			t.Fatalf("GET %s = %d", vp, vRec.Code)
		}
	}
	mRec := httptest.NewRecorder()
	handleCapsuleView(mRec, httptest.NewRequest(http.MethodGet, "/capsule/view/g-777/media/9001.jpg", nil), home)
	if mRec.Code != 200 || mRec.Body.String() != "fake-jpeg-bytes" {
		t.Fatalf("GET capsule media = %d", mRec.Code)
	}
	badRec := httptest.NewRecorder()
	handleCapsuleView(badRec, httptest.NewRequest(http.MethodGet, "/capsule/view/../secret.txt", nil), home)
	if badRec.Code == 200 {
		t.Error("capsule view allowed directory traversal")
	}

	// 3. /saved shows the capsule with filter chips, lightbox overlay, and delete works on the whole folder.
	savedRec := httptest.NewRecorder()
	handleReviewIndex(savedRec, httptest.NewRequest(http.MethodGet, "/saved", nil), home)
	savedBody := savedRec.Body.String()
	for _, want := range []string{"Offline Guide", `data-type="capsule"`, `data-filter-type="capsule"`, `id="lightbox"`, `/capsule/view/g-777/index.html`} {
		if !strings.Contains(savedBody, want) {
			t.Errorf("/saved missing %q", want)
		}
	}

	delForm := url.Values{"item": {encodeItemID(res.IndexPath)}, "ajax": {"1"}}
	delReq := httptest.NewRequest(http.MethodPost, "/delete", strings.NewReader(delForm.Encode()))
	delReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	delRec := httptest.NewRecorder()
	handleReviewDelete(delRec, delReq, home)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("deleting capsule returned %d: %s", delRec.Code, delRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "capsules", "g-777")); !os.IsNotExist(err) {
		t.Error("deleting capsule should remove the entire capsule directory")
	}
}

func TestTimeCapsuleRefusesUnmountedStorage(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "unmounted")
	os.MkdirAll(root, 0o700)
	t.Setenv("CONTENT_SAVE_ROOT", root)
	t.Setenv("CONTENT_REQUIRE_MOUNT", "1")

	form := url.Values{"host": {"boards.4chan.org"}, "board": {"g"}, "id": {"123"}}
	req := httptest.NewRequest(http.MethodPost, "/capsule", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handleBrowseCapsule(rec, req, &http.Client{}, &http.Client{}, home)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when storage unmounted, got %d: %s", rec.Code, rec.Body.String())
	}
}
