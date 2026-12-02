package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newTestRecorder wires a recorder to temp directories and a controllable
// clock. CONTENT_SAVE_ROOT stands in for the storage mountpoint; XDG_STATE_HOME
// for the always-writable state dir outside it.
//
// XDG_CONFIG_HOME is redirected too, so mountguard.go reads an empty config
// here instead of whatever CONTENT_REQUIRE_MOUNT the person running the tests happens to
// have. A test that consults real user configuration passes or fails for
// reasons that have nothing to do with the code.
func newTestRecorder(t *testing.T) (*usageRecorder, *time.Time, string) {
	t.Helper()
	storage := t.TempDir()
	state := t.TempDir()
	t.Setenv("CONTENT_SAVE_ROOT", storage)
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	clock := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	u := newUsageRecorder(t.TempDir())
	u.now = func() time.Time { return clock }
	return u, &clock, storage
}

func readDetail(t *testing.T, storage string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(storage, "usage", "2026-08.jsonl"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad JSONL line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestSessionAccumulatesAndClosesWhenIdle(t *testing.T) {
	u, clock, storage := newTestRecorder(t)

	u.Touch("g", "123")
	*clock = clock.Add(40 * time.Second)
	u.Touch("g", "123")

	// Still live, so a sweep should checkpoint the elapsed time but not close it.
	u.sweep(*clock)
	if got := u.Today().Seconds; got != 40 {
		t.Fatalf("after 40s of polling, Seconds = %d, want 40", got)
	}
	if len(u.sessions) != 1 {
		t.Fatalf("session closed early: %d live", len(u.sessions))
	}

	// Silence past the idle timeout ends it, and the extra silent time is
	// deliberately NOT counted -- you left.
	*clock = clock.Add(usageIdleTimeout + time.Second)
	u.sweep(*clock)
	if len(u.sessions) != 0 {
		t.Fatalf("idle session not closed: %d live", len(u.sessions))
	}
	if got := u.Today().Seconds; got != 40 {
		t.Fatalf("idle time was counted as reading: Seconds = %d, want 40", got)
	}

	ev := readDetail(t, storage)
	if len(ev) != 1 || ev[0]["t"] != "session" {
		t.Fatalf("expected one session event, got %+v", ev)
	}
	if ev[0]["secs"].(float64) != 40 {
		t.Fatalf("session secs = %v, want 40", ev[0]["secs"])
	}
}

// The split between the two stores is the design, and this is the half that
// still holds: board identity may live in the encrypted log, and must never
// live in the plaintext totals.
//
// This test used to assert the opposite for the log as well -- the detail
// wrote categories.go's neutral safe words, so even a decrypted log said
// "timber" rather than "gif". That was dropped on 2026-08-26 at the owner's
// request: it made his own statistics unreadable to him, and the log sits in
// the same encrypted directory as the pictures it describes, so anyone able to
// read it can already see what he saved. The test is kept, pointed at what is
// actually promised now, rather than deleted along with the promise.
func TestBoardIdentityStaysOutOfThePlaintextTotals(t *testing.T) {
	u, _, storage := newTestRecorder(t)

	u.Touch("gif", "999")
	u.Save("gif", "999", ".webm", 4096, "clips")
	u.Catalog("gif")
	u.sweep(u.now().Add(2 * time.Minute))

	// Inside the storage: the real board, deliberately.
	for _, e := range readDetail(t, storage) {
		if e["board"] == "" || e["board"] == nil {
			t.Fatalf("event has no board at all: %+v", e)
		}
		if e["board"] != "gif" {
			t.Fatalf("board recorded as %v, want the real slug: %+v", e["board"], e)
		}
	}

	// Outside the storage: no board identity of any kind, since daily.json is
	// plaintext and readable whether the storage is open or not.
	b, err := os.ReadFile(usageDailyPath(u.home))
	if err != nil {
		t.Fatalf("daily.json not written: %v", err)
	}
	if strings.Contains(string(b), "gif") {
		t.Fatalf("board name leaked into the unencrypted daily file:\n%s", b)
	}
}

func TestSavesCountAndAttribute(t *testing.T) {
	u, _, storage := newTestRecorder(t)

	u.Save("a", "1", ".jpg", 1000, "")
	u.Save("a", "1", ".webm", 2500, "clips")

	d := u.Today()
	if d.Saves != 2 || d.SaveBytes != 3500 {
		t.Fatalf("Saves=%d SaveBytes=%d, want 2 and 3500", d.Saves, d.SaveBytes)
	}
	var webm int
	for _, e := range readDetail(t, storage) {
		if e["t"] == "save" && e["ext"] == ".webm" {
			webm++
			if e["folder"] != "clips" {
				t.Fatalf("folder not recorded: %+v", e)
			}
		}
	}
	if webm != 1 {
		t.Fatalf("video save not distinguishable from images: %d", webm)
	}
}

// While the storage path is not mounted the mountpoint is unwritable. Events must queue
// rather than vanish, and drain once it opens. A file where the directory
// needs to be reproduces that failure independently of file permissions,
// which root would otherwise ignore.
// Read the name of this test and then read what it does. It puts a FILE where
// the usage directory should be, so MkdirAll fails with ENOTDIR. That is a
// blocked write, and the buffering behaviour it asserts is correct and worth
// keeping -- but it is not a locked storage, and calling it one is how the leak
// survived three weeks of green tests.
//
// A locked mounted filesystem storage is an ordinary empty writable directory. MkdirAll
// succeeds. Every write succeeds. The bytes land on the real disk in the
// clear. No test here modelled that, because modelling it requires asking
// whether the path is MOUNTED, which nothing did.
//
// TestUsageDetailNotWrittenWhileLocked in mountguard_test.go is the one that
// reproduces the real condition. This one keeps its own, narrower job.
func TestDetailBuffersWhileWriteBlockedThenFlushes(t *testing.T) {
	u, clock, storage := newTestRecorder(t)
	if err := os.WriteFile(filepath.Join(storage, "usage"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}

	u.Touch("g", "5")
	*clock = clock.Add(30 * time.Second)
	u.Touch("g", "5") // a second poll is what gives the session any duration
	u.sweep(clock.Add(2 * time.Minute))

	if len(u.buffer) == 0 {
		t.Fatal("events were lost while the storage was locked")
	}
	// Totals must still work while locked -- that is the entire point of
	// keeping them outside.
	if u.Today().Seconds != 30 {
		t.Fatalf("daily totals stopped working while locked: %d", u.Today().Seconds)
	}

	// Unlock.
	if err := os.Remove(filepath.Join(storage, "usage")); err != nil {
		t.Fatal(err)
	}
	u.mu.Lock()
	u.flushLocked()
	u.mu.Unlock()

	if len(u.buffer) != 0 {
		t.Fatalf("buffer did not drain after unlock: %d left", len(u.buffer))
	}
	if ev := readDetail(t, storage); len(ev) != 1 || ev[0]["t"] != "session" {
		t.Fatalf("buffered event not written after unlock: %+v", ev)
	}
}

func TestDailyTotalsSurviveRestart(t *testing.T) {
	u, clock, _ := newTestRecorder(t)
	u.Touch("g", "1")
	*clock = clock.Add(90 * time.Second)
	u.Touch("g", "1")
	u.sweep(clock.Add(2 * time.Minute))

	// Same home and same env, as a restarted service would see.
	again := newUsageRecorder(u.home)
	again.now = u.now
	if got := again.Today().Seconds; got != 90 {
		t.Fatalf("after restart Seconds = %d, want 90", got)
	}
}

func TestNilRecorderIsSafe(t *testing.T) {
	var u *usageRecorder
	u.Touch("g", "1")
	u.Catalog("g")
	u.Save("g", "1", ".jpg", 1, "")
	u.Override()
	if u.Today().Seconds != 0 {
		t.Fatal("nil recorder should report nothing")
	}
}

func TestFmtDuration(t *testing.T) {
	for _, c := range []struct {
		in   int
		want string
	}{{30, "under a minute"}, {60, "1m"}, {2820, "47m"}, {8040, "2h 14m"}} {
		if got := usageFmtDuration(c.in); got != c.want {
			t.Errorf("usageFmtDuration(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}
