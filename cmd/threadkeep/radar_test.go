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

func TestRadarKeywordsSaveScanAndBlocklist(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("CONTENT_BOARDS", "")

	// Fake imageboard host serving two catalogs (/g/ and /mu/).
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/g/catalog.json":
			json.NewEncoder(w).Encode([]catalogPage{{
				Threads: []catalogThread{
					{No: 10, Sub: "OpenBSD router guide", Com: "Setup tips for home firewall", Replies: 42},
					{No: 11, Sub: "Education discussion", Com: "Not about pets at all", Replies: 80},
					{No: 12, Sub: "OpenBSD banned topic", Com: "spamword here", Replies: 99},
				},
			}})
		case "/mu/catalog.json":
			json.NewEncoder(w).Encode([]catalogPage{{
				Threads: []catalogThread{
					{No: 20, Sub: "Ambient tape loops", Com: "Share your favorite cat themed album covers", Replies: 15},
					{No: 21, Sub: "Pop charts", Com: "Unrelated thread", Replies: 120},
				},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	if err := saveUserBoards(home, []savedBoard{
		{Host: u.Host, Slug: "g"},
		{Host: u.Host, Slug: "mu"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveBlocklist(home, map[string][]string{blocklistGlobalKey: {"spamword"}}); err != nil {
		t.Fatal(err)
	}

	// Save keywords via POST /radar/save.
	form := url.Values{"keywords": {"openbsd, cat, OpenBSD, , !!"}}
	postReq := httptest.NewRequest(http.MethodPost, "/radar/save", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRec := httptest.NewRecorder()
	handleBrowseRadarSave(postRec, postReq, home)
	if postRec.Code != http.StatusSeeOther {
		t.Fatalf("POST /radar/save = %d, want 303", postRec.Code)
	}

	kws := loadRadarKeywords(home)
	if len(kws) != 2 {
		t.Fatalf("expected 2 deduplicated keywords, got %v", kws)
	}

	// GET /radar scans both boards, matches whole words, skips blocked threads.
	rec := httptest.NewRecorder()
	handleBrowseRadar(rec, httptest.NewRequest(http.MethodGet, "/radar", nil), srv.Client(), home)
	body := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("GET /radar = %d: %s", rec.Code, body)
	}
	if !strings.Contains(body, "OpenBSD router guide") {
		t.Error("expected matching /g/ thread in radar")
	}
	if !strings.Contains(body, "Ambient tape loops") {
		t.Error("expected matching /mu/ thread (whole word 'cat') in radar")
	}
	if strings.Contains(body, "Education discussion") {
		t.Error("substring 'cat' inside 'Education' must NOT match")
	}
	if strings.Contains(body, "OpenBSD banned topic") {
		t.Error("blocked thread must NOT appear in radar")
	}
	if strings.Contains(body, "Pop charts") {
		t.Error("unrelated thread must NOT appear in radar")
	}
	if !strings.Contains(body, `data-board="g" data-thread-id="10"`) {
		t.Error("radar cards must keep semantic data-host/data-board/data-thread-id markers")
	}
}
