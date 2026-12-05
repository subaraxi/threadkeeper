// Update notice: while the browse server runs, it asks GitHub once a day which
// release is the newest. If that is newer than this program, /home and
// /settings show a short notice linking to the release page.
//
// It only ever reads one small JSON reply. It never downloads or installs
// anything: updating stays a deliberate download the user can verify like
// any other (see "Verify your download" in the README). Self-updating
// programs are a favourite way to attack people, and a notice is all that is
// needed here.
//
// Off in Settings ("Check for new versions"), or with
// CONTENT_NO_UPDATE_CHECK=1 for unattended setups. Builds without a release
// version (plain `go build`, `make build`) never check.
package main

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// version is set by release builds: -ldflags "-X main.version=v1.2.3" (see
// .github/workflows/release.yml). Everything else says "dev", unless Go
// recorded a module version, as `go install ...@v1.2.3` does.
var version = "dev"

func currentVersion() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if _, _, _, ok := parseVersion(bi.Main.Version); ok {
			return bi.Main.Version
		}
	}
	return version
}

// Variables, not constants, only so tests can point them at a local server.
var (
	latestReleaseAPI  = "https://api.github.com/repos/subaraxi/threadkeeper/releases/latest"
	releasePagePrefix = "https://github.com/subaraxi/threadkeeper/releases/"
	updateCheckEvery  = 24 * time.Hour
)

// parseVersion accepts "v1.2.3" (and "1.2.3"). Pre-releases and anything
// else are rejected, so a dev build or an odd tag never triggers a notice.
func parseVersion(s string) (major, minor, patch int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(s), "v"), ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || p == "" || (len(p) > 1 && p[0] == '0') {
			return 0, 0, 0, false
		}
		n[i] = v
	}
	return n[0], n[1], n[2], true
}

// isNewerVersion reports whether latest is a later release than current.
func isNewerVersion(latest, current string) bool {
	la, lb, lc, ok1 := parseVersion(latest)
	ca, cb, cc, ok2 := parseVersion(current)
	if !ok1 || !ok2 {
		return false
	}
	if la != ca {
		return la > ca
	}
	if lb != cb {
		return lb > cb
	}
	return lc > cc
}

// updateChecksAllowed: a real release version, not switched off in
// Settings, not switched off by environment.
func updateChecksAllowed(home string) bool {
	if os.Getenv("CONTENT_NO_UPDATE_CHECK") == "1" {
		return false
	}
	if _, _, _, ok := parseVersion(currentVersion()); !ok {
		return false
	}
	return loadUserSettings(home).updateCheckEnabled()
}

type updateInfo struct {
	mu      sync.Mutex
	latest  string // newest release tag, e.g. "v1.2.3"
	pageURL string // its release page
	checked time.Time
}

var updates updateInfo

// checkForUpdate asks GitHub for the newest release, once. Errors are not
// shown anywhere: a failed check simply means no notice.
func checkForUpdate(client *http.Client, home string) error {
	if !updateChecksAllowed(home) {
		return nil
	}
	req, err := http.NewRequest(http.MethodGet, latestReleaseAPI, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "threadkeep/"+currentVersion())

	resp, err := client.Do(req)
	updates.mu.Lock()
	updates.checked = time.Now()
	updates.mu.Unlock()
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http %d", resp.StatusCode)
	}

	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Draft   bool   `json:"draft"`
		Pre     bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return err
	}
	if rel.Draft || rel.Pre {
		return nil
	}
	if _, _, _, ok := parseVersion(rel.TagName); !ok {
		return fmt.Errorf("unexpected release tag %q", rel.TagName)
	}
	// Only ever link to this project's own release pages, whatever the
	// reply says.
	page := rel.HTMLURL
	if !strings.HasPrefix(page, releasePagePrefix) {
		page = releasePagePrefix + "tag/" + rel.TagName
	}

	updates.mu.Lock()
	updates.latest, updates.pageURL = rel.TagName, page
	updates.mu.Unlock()
	return nil
}

// runUpdateChecks checks now, then once every updateCheckEvery. It looks
// every hour so switching the setting back on is picked up without a
// restart, but only asks GitHub when the last attempt is old enough.
func runUpdateChecks(client *http.Client, home string) {
	for {
		if updateDue(time.Now()) {
			_ = checkForUpdate(client, home)
		}
		time.Sleep(time.Hour)
	}
}

// updateDue: never checked yet, or the last attempt is updateCheckEvery old.
func updateDue(now time.Time) bool {
	updates.mu.Lock()
	defer updates.mu.Unlock()
	return updates.checked.IsZero() || now.Sub(updates.checked) >= updateCheckEvery
}

// resetUpdates forgets any check result (used by tests).
func resetUpdates() {
	updates.mu.Lock()
	defer updates.mu.Unlock()
	updates.latest, updates.pageURL, updates.checked = "", "", time.Time{}
}

// availableUpdate returns the newer release, if there is one and checks are
// allowed (switching them off also hides a notice already found).
func availableUpdate(home string) (tag, pageURL string, ok bool) {
	if !updateChecksAllowed(home) {
		return "", "", false
	}
	updates.mu.Lock()
	tag, pageURL = updates.latest, updates.pageURL
	updates.mu.Unlock()
	if !isNewerVersion(tag, currentVersion()) {
		return "", "", false
	}
	return tag, pageURL, true
}

// renderUpdateNotice is the notice shown on /home and /settings, or "".
func renderUpdateNotice(home string) string {
	tag, page, ok := availableUpdate(home)
	if !ok {
		return ""
	}
	return fmt.Sprintf(`<div class="notice-ok">Threadkeep %s is available (you have %s). <a href="%s" target="_blank" rel="noopener">See what's new and download it</a></div>`,
		html.EscapeString(tag), html.EscapeString(currentVersion()), html.EscapeString(page))
}
