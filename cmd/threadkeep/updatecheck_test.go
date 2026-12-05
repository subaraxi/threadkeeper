package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseAndCompareVersions(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		newer           bool
	}{
		{"v1.1.4", "v1.1.3", true},
		{"v1.2.0", "v1.1.9", true},
		{"v2.0.0", "v1.9.9", true},
		{"v1.1.10", "v1.1.9", true}, // numeric, not alphabetical
		{"v1.1.3", "v1.1.3", false},
		{"v1.1.2", "v1.1.3", false},
		{"v1.1.4", "dev", false},        // dev builds never get a notice
		{"v1.1.4-rc1", "v1.1.3", false}, // pre-releases ignored
		{"garbage", "v1.1.3", false},
		{"", "v1.1.3", false},
		{"v01.1.4", "v1.1.3", false},
	} {
		if got := isNewerVersion(c.latest, c.current); got != c.newer {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v", c.latest, c.current, got, c.newer)
		}
	}
}

// fakeReleases serves a GitHub "latest release" reply and counts requests.
func fakeReleases(t *testing.T, body string) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "threadkeep/") {
			t.Errorf("unexpected User-Agent %q", r.Header.Get("User-Agent"))
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// withUpdateEnv points the check at srv, sets this build's version, and
// resets the shared state afterwards.
func withUpdateEnv(t *testing.T, srv *httptest.Server, ver string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("CONTENT_NO_UPDATE_CHECK", "")
	oldAPI, oldVer := latestReleaseAPI, version
	latestReleaseAPI, version = srv.URL, ver
	resetUpdates()
	t.Cleanup(func() {
		latestReleaseAPI, version = oldAPI, oldVer
		resetUpdates()
	})
	return home
}

func TestUpdateNoticeShownForNewerRelease(t *testing.T) {
	srv, hits := fakeReleases(t, `{"tag_name":"v1.1.4","html_url":"https://github.com/subaraxi/threadkeeper/releases/tag/v1.1.4"}`)
	home := withUpdateEnv(t, srv, "v1.1.3")

	if err := checkForUpdate(srv.Client(), home); err != nil {
		t.Fatal(err)
	}
	if *hits != 1 {
		t.Fatalf("expected 1 request, got %d", *hits)
	}
	notice := renderUpdateNotice(home)
	for _, want := range []string{"v1.1.4 is available", "you have v1.1.3", `href="https://github.com/subaraxi/threadkeeper/releases/tag/v1.1.4"`} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice missing %q: %s", want, notice)
		}
	}

	// It appears on /home and /settings.
	for _, h := range []func(http.ResponseWriter, *http.Request, string){handleBrowseHome, handleBrowseSettings} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest("GET", "/", nil), home)
		if !strings.Contains(rec.Body.String(), "v1.1.4 is available") {
			t.Error("page does not show the update notice")
		}
	}
}

func TestNoUpdateNoticeWhenCurrentOrOlder(t *testing.T) {
	for _, tag := range []string{"v1.1.3", "v1.1.2"} {
		srv, _ := fakeReleases(t, `{"tag_name":"`+tag+`","html_url":"https://github.com/subaraxi/threadkeeper/releases/tag/`+tag+`"}`)
		home := withUpdateEnv(t, srv, "v1.1.3")
		if err := checkForUpdate(srv.Client(), home); err != nil {
			t.Fatal(err)
		}
		if n := renderUpdateNotice(home); n != "" {
			t.Errorf("latest %s: unexpected notice %s", tag, n)
		}
	}
}

func TestUpdateCheckMakesNoRequestWhenOff(t *testing.T) {
	srv, hits := fakeReleases(t, `{"tag_name":"v9.9.9"}`)

	// Dev build.
	home := withUpdateEnv(t, srv, "dev")
	checkForUpdate(srv.Client(), home)

	// Switched off in Settings.
	home = withUpdateEnv(t, srv, "v1.1.3")
	off := false
	s := loadUserSettings(home)
	s.UpdateCheck = &off
	if err := saveUserSettings(home, s); err != nil {
		t.Fatal(err)
	}
	checkForUpdate(srv.Client(), home)

	// Switched off by environment.
	home = withUpdateEnv(t, srv, "v1.1.3")
	t.Setenv("CONTENT_NO_UPDATE_CHECK", "1")
	checkForUpdate(srv.Client(), home)

	if *hits != 0 {
		t.Fatalf("update check made %d requests while off", *hits)
	}
}

func TestTurningCheckOffHidesFoundNotice(t *testing.T) {
	srv, _ := fakeReleases(t, `{"tag_name":"v1.1.4","html_url":"https://github.com/subaraxi/threadkeeper/releases/tag/v1.1.4"}`)
	home := withUpdateEnv(t, srv, "v1.1.3")
	checkForUpdate(srv.Client(), home)
	if renderUpdateNotice(home) == "" {
		t.Fatal("expected a notice before switching off")
	}
	form := url.Values{"theme": {"dark"}} // update_check unticked
	req := httptest.NewRequest("POST", "/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	handleBrowseSettings(httptest.NewRecorder(), req, home)
	if n := renderUpdateNotice(home); n != "" {
		t.Errorf("notice still shown after switching off: %s", n)
	}
}

// Whatever the reply says, the notice only links to this project's release
// pages and escapes what it shows.
func TestUpdateNoticeLinkCannotBeRedirected(t *testing.T) {
	srv, _ := fakeReleases(t, `{"tag_name":"v1.1.4","html_url":"https://evil.example/download"}`)
	home := withUpdateEnv(t, srv, "v1.1.3")
	checkForUpdate(srv.Client(), home)
	n := renderUpdateNotice(home)
	if strings.Contains(n, "evil.example") {
		t.Fatalf("notice links to a foreign site: %s", n)
	}
	if !strings.Contains(n, `href="https://github.com/subaraxi/threadkeeper/releases/tag/v1.1.4"`) {
		t.Errorf("notice does not fall back to the release page: %s", n)
	}

	srv2, _ := fakeReleases(t, `{"tag_name":"<script>","html_url":""}`)
	home = withUpdateEnv(t, srv2, "v1.1.3")
	if err := checkForUpdate(srv2.Client(), home); err == nil {
		t.Error("accepted a non-version tag")
	}
	if n := renderUpdateNotice(home); n != "" {
		t.Errorf("unexpected notice: %s", n)
	}
}

func TestSettingsCheckboxDefaultsOnAndSaves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	rec := httptest.NewRecorder()
	handleBrowseSettings(rec, httptest.NewRequest("GET", "/settings", nil), home)
	if !strings.Contains(rec.Body.String(), `name="update_check" value="1" checked`) {
		t.Error("update check is not on by default")
	}
	if !strings.Contains(rec.Body.String(), "Threadkeep "+currentVersion()) {
		t.Error("settings page does not show the version")
	}
}

func TestUpdateCheckedAtMostOncePerInterval(t *testing.T) {
	srv, _ := fakeReleases(t, `{"tag_name":"v1.1.4"}`)
	home := withUpdateEnv(t, srv, "v1.1.3")
	now := time.Now()
	if !updateDue(now) {
		t.Fatal("first check should be due")
	}
	checkForUpdate(srv.Client(), home)
	if updateDue(time.Now().Add(updateCheckEvery - time.Minute)) {
		t.Error("due again before a day has passed")
	}
	if !updateDue(time.Now().Add(updateCheckEvery + time.Minute)) {
		t.Error("not due after a day")
	}
}
