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

// Banning "ai" used to hide every thread mentioning rain, said, waifu or
// trailer, because the match was strings.Contains. Short words are exactly the
// ones worth banning, so the list was unusable for its main purpose.
func TestBlocklistMatchesWholeWordsOnly(t *testing.T) {
	words := []string{"ai"}

	for _, blocked := range []string{
		"AI slop general",
		"thoughts on ai?",
		"ai",
		"is AI. good",
		"the ai/ml thread",
	} {
		if !isBlocked(blocked, "", words) {
			t.Errorf("should have been blocked: %q", blocked)
		}
	}

	for _, allowed := range []string{
		"rain sounds thread",
		"what he said",
		"waifu thread",
		"new trailer",
		"chair general",
		"maid cafe",
	} {
		if isBlocked(allowed, "", words) {
			t.Errorf("blocked on a substring, not a word: %q", allowed)
		}
	}
}

// A banned entry of several words is a phrase, and matches only that phrase.
// This is what makes the catalog ban button work: a title bans itself without
// banning every thread that shares one of its words.
func TestBlocklistMatchesWholePhrases(t *testing.T) {
	words := []string{"desktop general"}

	if !isBlocked("/wg/ - Desktop General", "", words) {
		t.Error("the exact phrase was not blocked")
	}
	if !isBlocked("desktop   general  thread", "", words) {
		t.Error("run of spaces between the words defeated the match")
	}
	if isBlocked("desktop thread", "", words) {
		t.Error("half the phrase blocked a thread")
	}
	if isBlocked("general thread", "", words) {
		t.Error("the other half blocked a thread")
	}
}

// Case and punctuation are noise; the words are the signal.
func TestBlocklistIgnoresCaseAndPunctuation(t *testing.T) {
	if !isBlocked("**AI**, again", "", []string{"ai"}) {
		t.Error("punctuation around the word defeated the match")
	}
	if !isBlocked("nothing here", "an AI post body", []string{"ai"}) {
		t.Error("the body is checked as well as the title")
	}
	// An entry of pure punctuation matches nothing rather than everything --
	// the difference between a useless entry and a catastrophic one.
	if isBlocked("any thread at all", "", []string{"!!!"}) {
		t.Error("a punctuation-only entry blocked everything")
	}
	if isBlocked("any thread at all", "", []string{""}) {
		t.Error("an empty entry blocked everything")
	}
}

func banHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, ".local", "share", "threadkeep-data")
	if err := os.MkdirAll(filepath.Join(root, "downloads"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONTENT_SAVE_ROOT", root)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no storage declared: nothing guarded
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	return home
}

func postForm(t *testing.T, path string, form url.Values) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

// The ban button puts a title on the one list there is, and that list applies
// to every board.
//
// This test asserted per-board storage until 2026-09-01: list["wg"] held what
// was banned on /wg/, so the same title stayed visible everywhere else. A word
// worth banning is worth banning everywhere, so the file now has a single key
// and the catalog reads all of it.
func TestBanAddsTheTitleToTheOneList(t *testing.T) {
	home := banHome(t)

	w := httptest.NewRecorder()
	handleBrowseBan(w, postForm(t, "/ban", url.Values{
		"board": {"wg"}, "title": {"/wg/ - Desktop General"},
	}), home)
	if w.Code != http.StatusOK {
		t.Fatalf("ban returned %d: %s", w.Code, w.Body.String())
	}

	list, err := loadBlocklist(home)
	if err != nil {
		t.Fatal(err)
	}
	words := blockedWords(list)
	if len(words) != 1 || words[0] != "/wg/ - Desktop General" {
		t.Fatalf("title not stored: %v", words)
	}
	if !isBlocked("/wg/ - Desktop General", "", words) {
		t.Error("the banned title is not blocked by the list it was added to")
	}

	// Banning it twice must not fill the list with duplicates -- including
	// from a different board, which is the case the per-board version missed.
	w2 := httptest.NewRecorder()
	handleBrowseBan(w2, postForm(t, "/ban", url.Values{
		"board": {"g"}, "title": {"/WG/ - desktop general"},
	}), home)
	list, _ = loadBlocklist(home)
	if got := blockedWords(list); len(got) != 1 {
		t.Errorf("the same title was added twice from another board: %v", got)
	}

	// A title with no words in it would sit in the list matching nothing.
	w3 := httptest.NewRecorder()
	handleBrowseBan(w3, postForm(t, "/ban", url.Values{"board": {"wg"}, "title": {"???"}}), home)
	if w3.Code == http.StatusOK {
		t.Error("accepted a title with no words in it")
	}
}

// A word banned once hides matching threads on every board, and entries stored
// per board before 2026-09-01 are folded in rather than lost.
func TestBlocklistAppliesToEveryBoard(t *testing.T) {
	home := banHome(t)

	// A file in the old shape: two boards, two different words.
	if err := saveBlocklist(home, map[string][]string{
		"g":  {"ai"},
		"wg": {"desktop general"},
	}); err != nil {
		t.Fatal(err)
	}
	list, err := loadBlocklist(home)
	if err != nil {
		t.Fatal(err)
	}
	words := blockedWords(list)
	if len(words) != 2 {
		t.Fatalf("old per-board entries were not folded into one list: %v", words)
	}

	// Each word now applies regardless of which board it was added on.
	for _, tc := range []struct {
		sub  string
		want bool
	}{
		{"AI slop general", true},        // added on /g/, hides here too
		{"/wg/ - Desktop General", true}, // added on /wg/, hides here too
		{"rain is nice", false},          // still whole words only
		{"said nothing", false},
	} {
		if got := isBlocked(tc.sub, "", words); got != tc.want {
			t.Errorf("isBlocked(%q) = %v, want %v", tc.sub, got, tc.want)
		}
	}
}

// The saved marker is a toggle: press it and the thing leaves the storage, so
// the button offers to save it again.
func TestUnsaveRemovesItAndItsText(t *testing.T) {
	home := banHome(t)
	dl := filepath.Join(home, ".local", "share", "threadkeep-data", "downloads")
	if err := os.MkdirAll(filepath.Join(dl, "keepers"), 0o700); err != nil {
		t.Fatal(err)
	}
	pic := filepath.Join(dl, "keepers", "1786538860509716.jpg")
	note := filepath.Join(dl, "keepers", "1786538860509716.md")
	for _, p := range []string{pic, note} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	w := httptest.NewRecorder()
	handleBrowseUnsave(w, postForm(t, "/unsave",
		url.Values{"name": {"1786538860509716.jpg"}}), home)
	if w.Code != http.StatusOK {
		t.Fatalf("unsave returned %d: %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(pic); !os.IsNotExist(err) {
		t.Error("the picture is still in the storage")
	}
	// Found in a subfolder, not just at the top: 4chan names are unique
	// site-wide, so the name is enough wherever it was filed.
	if _, err := os.Stat(note); !os.IsNotExist(err) {
		t.Error("the text was left behind, describing a picture that is gone")
	}

	// Doing it again is not an error: the end state is what was asked for.
	w2 := httptest.NewRecorder()
	handleBrowseUnsave(w2, postForm(t, "/unsave",
		url.Values{"name": {"1786538860509716.jpg"}}), home)
	if w2.Code != http.StatusOK {
		t.Errorf("unsaving something already gone returned %d", w2.Code)
	}
}

// A name from the page must not be able to reach outside the storage.
func TestUnsaveCannotEscapeStorage(t *testing.T) {
	home := banHome(t)
	outside := filepath.Join(home, "important.jpg")
	if err := os.WriteFile(outside, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"../important.jpg",
		"../../important.jpg",
		filepath.Join(home, "important.jpg"),
	} {
		w := httptest.NewRecorder()
		handleBrowseUnsave(w, postForm(t, "/unsave", url.Values{"name": {name}}), home)
		if _, err := os.Stat(outside); err != nil {
			t.Fatalf("%q deleted a file outside the storage", name)
		}
	}
}

// Both states ship in the markup so the button can flip either way without
// rebuilding the controls from JavaScript.
func TestSavedAndUnsavedControlsBothRendered(t *testing.T) {
	ref := ThreadRef{Board: "g", ID: "1"}
	post := Post{No: 7, Tim: 1786538860509716, Ext: ".jpg", Com: "words"}

	fresh := renderPostMedia(ref, post, map[string]bool{})
	if !strings.Contains(fresh, `data-state="unsaved"`) {
		t.Errorf("unsaved media is not in the unsaved state: %s", fresh)
	}
	if !strings.Contains(fresh, "unsavebtn") {
		t.Error("no unsave button rendered, so it could never flip back")
	}

	held := renderPostMedia(ref, post, map[string]bool{"1786538860509716.jpg": true})
	if !strings.Contains(held, `data-state="saved"`) {
		t.Errorf("saved media is not in the saved state: %s", held)
	}
	if !strings.Contains(held, "savebtn") {
		t.Error("no save button kept, so it could not be saved again after unsaving")
	}

	text := renderSaveText(ref, post, map[string]bool{postTextName("g", "1", 7): true})
	if !strings.Contains(text, `data-state="saved"`) || !strings.Contains(text, "unsavebtn") {
		t.Errorf("saved post text cannot be un-saved: %s", text)
	}
}

// The catalog is where a ban has to actually bite: a blocked thread must not
// appear at all, whichever board it was banned on. This drives the real
// handler against a stand-in board rather than testing isBlocked twice.
func TestCatalogHidesBlockedThreadsOnEveryBoard(t *testing.T) {
	home := banHome(t)
	// Banned on /wg/ only, in the old per-board shape.
	if err := saveBlocklist(home, map[string][]string{"wg": {"desktop general"}}); err != nil {
		t.Fatal(err)
	}

	catalog := `[{"threads":[
		{"no":1,"sub":"/wg/ - Desktop General","replies":5},
		{"no":2,"sub":"rain sounds thread","replies":3},
		{"no":3,"sub":"desktop  GENERAL  again","replies":1}
	]}]`
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(catalog))
	}))
	defer origin.Close()
	host := strings.TrimPrefix(origin.URL, "https://")

	// Asking for /g/, not /wg/ -- the board the ban was filed under.
	r := httptest.NewRequest(http.MethodGet,
		"/catalog?host="+url.QueryEscape(host)+"&board=g", nil)
	w := httptest.NewRecorder()
	handleBrowseCatalog(w, r, origin.Client(), home)

	if w.Code != http.StatusOK {
		t.Fatalf("catalog returned %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "Desktop General") || strings.Contains(body, "GENERAL  again") {
		t.Error("a banned title showed up on a board it was not banned on")
	}
	if !strings.Contains(body, "rain sounds thread") {
		t.Error("an unrelated thread was hidden -- substring matching is back")
	}
	if !strings.Contains(body, "1 shown, 2 hidden") {
		t.Errorf("counts wrong; want 1 shown 2 hidden:\n%s", body)
	}
}

// unmountedSaveBanHome declares a storage and does NOT mount it, which is the state
// the machine is in for most browsing: reading needs no unlock, so the storage is
// usually locked.
func unmountedSaveBanHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	mp := filepath.Join(home, ".local", "share", "threadkeep-data")
	if err := os.MkdirAll(mp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONTENT_REQUIRE_MOUNT", "1")
	t.Setenv("CONTENT_SAVE_ROOT", mp)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	return home
}

// Banning a thread while the storage path is not mounted must work, and must keep working.
//
// It did not. board-blocklist.json lived inside the storage, so with the storage
// locked the ban failed with a 503 and the existing list could not be read
// either -- nothing was filtered at all. Pressing ban and watching the thread
// come back was not a matching bug; the list was simply never there.
func TestBanAndFilterWorkWhileStorageUnmounted(t *testing.T) {
	home := unmountedSaveBanHome(t)

	w := httptest.NewRecorder()
	handleBrowseBan(w, postForm(t, "/ban", url.Values{
		"board": {"wg"}, "title": {"/wg/ - Desktop General"},
	}), home)
	if w.Code != http.StatusOK {
		t.Fatalf("ban while locked returned %d: %s", w.Code, w.Body.String())
	}

	// And it is readable again while still locked.
	list, err := loadBlocklist(home)
	if err != nil {
		t.Fatal(err)
	}
	words := blockedWords(list)
	if len(words) != 1 {
		t.Fatalf("the ban did not survive: %v", words)
	}
	if !isBlocked("/wg/ - Desktop General", "", words) {
		t.Error("the banned title is not filtered while the storage path is not mounted")
	}

	// Nothing was written into the locked storage, which would have been
	// plaintext on the real disk.
	mp := filepath.Join(home, ".local", "share", "threadkeep-data")
	var inStorage []string
	filepath.Walk(mp, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			inStorage = append(inStorage, p)
		}
		return nil
	})
	if len(inStorage) > 0 {
		t.Errorf("wrote into the locked storage: %v", inStorage)
	}
}

// Bans made before the move are still honoured, so nobody loses a list they
// built up.
func TestBansFromTheOldLocationAreStillHonoured(t *testing.T) {
	home := banHome(t) // no storage declared: the old path is readable
	legacy := legacyBlocklistPath(home)
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(`{"wg":["desktop general"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	list, err := loadBlocklist(home)
	if err != nil {
		t.Fatal(err)
	}
	if !isBlocked("/wg/ - Desktop General", "", blockedWords(list)) {
		t.Error("a ban from the old in-storage file was dropped")
	}
}

// Banning repeatedly must not grow the file. It did: loadBlocklist merged the
// legacy in-storage file on EVERY read, and handleBrowseBan wrote that merged
// result back, so each ban re-appended the whole old list. Eight bans left
// eight copies of it. Filtering was unaffected -- blockedWords dedupes before
// matching -- so the only symptom was a file growing by seventy-odd lines a
// click, which is exactly the kind of thing nobody notices until they look.
func TestRepeatedBansDoNotGrowTheFile(t *testing.T) {
	home := banHome(t)

	// A legacy file, as a long-time user has.
	legacy := legacyBlocklistPath(home)
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy,
		[]byte(`{"wg":["desktop general","tg thread","dmv thread"]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for i, title := range []string{"first new ban", "second new ban", "third new ban"} {
		w := httptest.NewRecorder()
		handleBrowseBan(w, postForm(t, "/ban", url.Values{
			"board": {"wg"}, "title": {title},
		}), home)
		if w.Code != http.StatusOK {
			t.Fatalf("ban %d returned %d: %s", i+1, w.Code, w.Body.String())
		}
	}

	list, err := loadBlocklist(home)
	if err != nil {
		t.Fatal(err)
	}
	words := blockedWords(list)
	// Three legacy entries plus three new ones. Anything more is a copy.
	if len(words) != 6 {
		t.Fatalf("expected 6 entries, got %d -- the list is duplicating:\n%v", len(words), words)
	}

	// And the file on disk holds exactly that, once, under the one key.
	raw, err := os.ReadFile(blocklistPath(home))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk map[string][]string
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if len(onDisk) != 1 || len(onDisk[blocklistGlobalKey]) != 6 {
		t.Errorf("file is not one deduplicated list: %v", onDisk)
	}
	if strings.Count(string(raw), "desktop general") != 1 {
		t.Errorf("a legacy entry appears more than once:\n%s", raw)
	}
}

// A file that already grew duplicates is compacted by the next write, so this
// fixes itself without anyone editing JSON by hand.
func TestAnAlreadyDuplicatedFileIsCompacted(t *testing.T) {
	home := banHome(t)
	dup := []string{"tg thread", "tg thread", "TG Thread", "dmv thread", "dmv thread"}
	if err := saveBlocklist(home, map[string][]string{"a": dup, "b": dup}); err != nil {
		t.Fatal(err)
	}
	list, err := loadBlocklist(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := blockedWords(list); len(got) != 2 {
		t.Errorf("expected 2 distinct entries after compaction, got %v", got)
	}
}

// "Ban everything on /wg/ except these twenty titles." The blocklist cannot
// express that -- you would have to ban every title that ever appears -- so the
// allowlist is its inverse: where a board has one, only matching threads show.
//
// Per board, and that is not a detail. A global allowlist would blank every
// other board the moment /wg/ got one.
func TestAllowlistShowsOnlyWhatIsOnItAndOnlyOnThatBoard(t *testing.T) {
	home := banHome(t)
	if err := saveAllowlist(home, map[string][]string{
		"wg": {"email thread", "Vocaloid Thread", "Brit / UK thread"},
	}); err != nil {
		t.Fatal(err)
	}

	catalog := `[{"threads":[
		{"no":1,"sub":"email thread","replies":4},
		{"no":2,"sub":"Vocaloid Thread","replies":9},
		{"no":3,"sub":"Dirty Kik Thread","replies":2},
		{"no":4,"sub":"/wg/ - Desktop General","replies":7},
		{"no":5,"sub":"brit / uk thread","replies":3}
	]}]`
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(catalog))
	}))
	defer origin.Close()
	host := strings.TrimPrefix(origin.URL, "https://")

	get := func(board string) string {
		r := httptest.NewRequest(http.MethodGet,
			"/catalog?host="+url.QueryEscape(host)+"&board="+board, nil)
		w := httptest.NewRecorder()
		handleBrowseCatalog(w, r, origin.Client(), home)
		if w.Code != http.StatusOK {
			t.Fatalf("catalog %s returned %d: %s", board, w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	soc := get("wg")
	for _, keep := range []string{"email thread", "Vocaloid Thread", "brit / uk thread"} {
		if !strings.Contains(soc, keep) {
			t.Errorf("an allowed title was hidden: %q", keep)
		}
	}
	for _, drop := range []string{"Dirty Kik Thread", "Desktop General"} {
		if strings.Contains(soc, drop) {
			t.Errorf("a title not on the allowlist was shown: %q", drop)
		}
	}
	if !strings.Contains(soc, "3 shown, 2 hidden") {
		t.Errorf("counts wrong on /wg/:\n%s", soc)
	}

	// Another board has no allowlist, so nothing is filtered there. This is the
	// case a global allowlist would destroy.
	g := get("g")
	if !strings.Contains(g, "Dirty Kik Thread") || !strings.Contains(g, "5 shown, 0 hidden") {
		t.Error("/g/ was filtered by /wg/'s allowlist")
	}
}

// The blocklist still bites inside the allowlist, so one instance of a general
// you generally want can still be dropped.
func TestBlocklistStillAppliesWithinAnAllowlist(t *testing.T) {
	home := banHome(t)
	if err := saveAllowlist(home, map[string][]string{"wg": {"email thread"}}); err != nil {
		t.Fatal(err)
	}
	if err := saveBlocklist(home, map[string][]string{"*": {"scam"}}); err != nil {
		t.Fatal(err)
	}

	allow, _ := loadAllowlist(home)
	block, _ := loadBlocklist(home)
	words := blockedWords(block)

	// Allowed and clean.
	if !matchesAny("email thread", "", allow["wg"]) || isBlocked("email thread", "", words) {
		t.Error("a clean allowed thread was not kept")
	}
	// Allowed but banned: banned wins.
	if !matchesAny("email thread scam", "", allow["wg"]) {
		t.Fatal("test setup: this should match the allowlist")
	}
	if !isBlocked("email thread scam", "", words) {
		t.Error("the blocklist stopped applying inside an allowlist")
	}
}

// An empty allowlist means "show everything", never "show nothing" -- the
// difference between clearing a filter and blanking the board.
func TestEmptyAllowlistMeansNoFiltering(t *testing.T) {
	home := banHome(t)
	if err := saveAllowlist(home, map[string][]string{"wg": {}}); err != nil {
		t.Fatal(err)
	}
	all, err := loadAllowlist(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(all["wg"]) != 0 {
		t.Errorf("an empty list was stored as a filter: %v", all["wg"])
	}
}
