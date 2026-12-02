package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestComputeThreadHighlightsSelectsOPAndRepliedPosts(t *testing.T) {
	posts := []Post{
		{No: 100, Sub: "Linux Laptop Advice", Com: "Looking for a reliable quiet laptop for coding and Linux."},
		{No: 101, Com: "bump"},
		{No: 102, Com: "this"},
		{No: 103, Com: "Framework AMD with Linux runs super cool and quiet, battery lasts all day for coding."},
		{No: 104, Com: "&gt;&gt;103 agreed, the keyboard is great for coding on Linux too."},
		{No: 105, Com: "&gt;&gt;103 seconding this, make sure to get the low-power IPS screen for Linux."},
		{No: 106, Com: "&gt;&gt;103 thirded, works out of the box with mainline Linux kernels."},
		{No: 107, Com: "lol"},
		{No: 108, Com: "ok"},
		{No: 109, Com: "Framework 13 is also repairable and runs Linux cleanly with modular ports."},
		{No: 110, Com: "first"},
		{No: 111, Com: "nice"},
	}

	hl := computeThreadHighlights(posts)
	if hl.TotalCount != len(posts) {
		t.Fatalf("TotalCount = %d, want %d", hl.TotalCount, len(posts))
	}
	if !hl.ByNo[100].Highlight {
		t.Error("OP (#100) must always be highlighted")
	}
	if !hl.ByNo[103].Highlight {
		t.Error("most-replied post (#103) must be highlighted")
	}
	if hl.ByNo[103].Replies != 3 {
		t.Errorf("post #103 replies = %d, want 3", hl.ByNo[103].Replies)
	}
	if hl.ByNo[101].Highlight || hl.ByNo[102].Highlight || hl.ByNo[107].Highlight {
		t.Errorf("short noise posts should not be highlighted: 101=%v 102=%v 107=%v",
			hl.ByNo[101].Highlight, hl.ByNo[102].Highlight, hl.ByNo[107].Highlight)
	}
	if hl.HighlightCount >= hl.TotalCount {
		t.Errorf("expected highlights (%d) to be fewer than total (%d)", hl.HighlightCount, hl.TotalCount)
	}
}

func TestComputeThreadHighlightsSmallThreadKeepsAll(t *testing.T) {
	posts := []Post{
		{No: 1, Com: "OP"},
		{No: 2, Com: "bump"},
		{No: 3, Com: "hi"},
	}
	hl := computeThreadHighlights(posts)
	if hl.HighlightCount != 3 {
		t.Fatalf("small thread HighlightCount = %d, want 3", hl.HighlightCount)
	}
}

func TestHandleBrowseThreadRendersHighlightsAndAutoplay(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("CONTENT_SAVE_ROOT", filepath.Join(home, "saves"))
	usageRec = newUsageRecorder(home)

	posts := []Post{
		{No: 200, Time: 1750000000, Sub: "Music gear", Com: "Favorite headphones under 200?", Tim: 123456, Ext: ".webm"},
		{No: 201, Time: 1750000010, Com: "bump"},
		{No: 202, Time: 1750000020, Com: "Sennheiser HD560S are neutral, comfortable, and great for studio listening."},
		{No: 203, Time: 1750000030, Com: "&gt;&gt;202 agreed, HD560S is unbeatable at that price."},
		{No: 204, Time: 1750000040, Com: "&gt;&gt;202 also love the HD560S cable and earpads."},
		{No: 205, Time: 1750000050, Com: "lol"},
		{No: 206, Time: 1750000060, Com: "nice"},
		{No: 207, Time: 1750000070, Com: "hi"},
	}
	payload, _ := json.Marshal(map[string]any{"posts": posts})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	target := "/thread?host=" + url.QueryEscape(u.Host) + "&board=mu&id=200"

	// Default: autoplay OFF, highlights button present, reply badge on #202.
	w := httptest.NewRecorder()
	handleBrowseThread(w, httptest.NewRequest(http.MethodGet, target, nil), srv.Client(), home)
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("GET /thread status = %d: %s", w.Code, body)
	}
	if !strings.Contains(body, `id="highlights-toggle"`) {
		t.Error("expected highlights toggle button on thread page")
	}
	if !strings.Contains(body, `id="p202" data-highlight="1"`) {
		t.Error("expected post #202 to carry data-highlight=\"1\"")
	}
	if !strings.Contains(body, `2 replies`) {
		t.Error("expected reply badge for #202")
	}
	if strings.Contains(body, `autoplay muted loop`) {
		t.Error("video should not autoplay by default")
	}

	// Enable autoplay in settings and re-render.
	yes := true
	if err := saveUserSettings(home, userSettings{AutoplayVideo: &yes}); err != nil {
		t.Fatal(err)
	}
	w2 := httptest.NewRecorder()
	handleBrowseThread(w2, httptest.NewRequest(http.MethodGet, target, nil), srv.Client(), home)
	if !strings.Contains(w2.Body.String(), `autoplay muted loop playsinline`) {
		t.Error("video should autoplay when autoplay_video setting is enabled")
	}
}
