// Usage recording: how long you actually spend reading, and what you save.
//
// Two stores, split by how revealing each one is. This split is the whole
// design and is not incidental:
//
//	~/.local/state/content/daily.json   totals only -- seconds, saves, bytes.
//	                                    No board name ever appears. Lives
//	                                    OUTSIDE the storage so it keeps working
//	                                    while the storage path is not mounted, which is
//	                                    most casual browsing (reading needs no
//	                                    unlock; only saving does).
//
//	<storage>/usage/YYYY-MM.jsonl         the revealing detail -- which board,
//	                                    which thread, for how long. Lives
//	                                    INSIDE the storage, encrypted at rest.
//
// A plaintext log saying "3h on /gif/, 47 images" would hand over exactly what
// the storage exists to hide. Hence the split: totals outside, detail inside.
//
// Until 2026-08-26 the detail used categories.go's neutral safe words rather
// than real slugs, so even a decrypted log said "timber" instead of "gif".
// Dropped at the owner's request: it made his own statistics unreadable to
// him, and the log sits in the same encrypted directory as the pictures --
// anyone who can read it can already see what he saved, which tells them far
// more than a board name does. The threads/ folder names still use safe words;
// only this log changed.
//
// When the storage path is not mounted the detail writes fail (the mountpoint is chmod
// 500). Those events buffer in memory and are written once it is writable.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	// No poll for this long means you left the page.
	usageIdleTimeout = 60 * time.Second
	// How often open sessions are checkpointed into the daily totals. Also
	// what a crash costs you: at most this much unrecorded time, rather
	// than the whole session.
	usageSweepInterval = 30 * time.Second
	// Bounded so a long-locked storage can't turn the buffer into its own
	// memory problem. Oldest events are dropped first and the count of
	// drops is recorded, rather than failing silently.
	usageBufferMax = 5000
	// Daily rows kept before the oldest are pruned.
	usageDailyKeepDays = 400
)

// usageSession is one continuous stretch of reading one thread. "Continuous"
// means the page kept reporting itself as visible AND interacted-with; see
// the poll loop in content_browse.go, which only sets active=1 when both hold.
type usageSession struct {
	board, thread string
	first, last   time.Time
	counted       time.Duration // already folded into the daily total
}

type usageDay struct {
	Seconds   int   `json:"seconds"`
	Saves     int   `json:"saves"`
	SaveBytes int64 `json:"save_bytes"`
	Sessions  int   `json:"sessions"`
	Catalogs  int   `json:"catalogs"`
	Overrides int   `json:"overrides"`
}

// usageEvent is one line of the encrypted detail log.
//
// Board holds the real slug ("g", "gif"). It used to hold a neutral safe word
// instead -- rawBoard stayed unexported so encoding/json could never emit the
// real one -- so that a stolen log said nothing about what was read. Changed
// 2026-08-26 at the owner's request: the log lives inside the mounted filesystem storage
// alongside the pictures themselves, and anyone who can read it can already
// see what he saved, which is a good deal more revealing than a list of board
// names. rawBoard remains because Touch/Save fill it before the flush knows
// which file it is writing to.
type usageEvent struct {
	Type   string `json:"t"`
	At     string `json:"at,omitempty"`
	Start  string `json:"start,omitempty"`
	End    string `json:"end,omitempty"`
	Secs   int    `json:"secs,omitempty"`
	Board  string `json:"board,omitempty"`
	Thread string `json:"thread,omitempty"`
	Ext    string `json:"ext,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
	Folder string `json:"folder,omitempty"`

	rawBoard string
}

type usageRecorder struct {
	mu       sync.Mutex
	home     string
	sessions map[string]*usageSession
	daily    map[string]*usageDay
	buffer   []usageEvent
	dropped  int

	// Injectable so the sweep/idle/checkpoint logic can be tested without
	// sleeping through real minutes. Production always uses time.Now.
	now func() time.Time
}

// usageRec is nil when recording is off (any command other than browse).
// Every entry point tolerates a nil receiver so callers never need to check.
var usageRec *usageRecorder

func usageDailyPath(home string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "content", "daily.json")
}

// usageDetailPath is inside the storage on purpose -- see the file header.
func usageDetailPath(home string, t time.Time) string {
	return filepath.Join(dataDir(home), "usage", t.Format("2006-01")+".jsonl")
}

func newUsageRecorder(home string) *usageRecorder {
	u := &usageRecorder{
		home:     home,
		sessions: map[string]*usageSession{},
		daily:    map[string]*usageDay{},
		now:      time.Now,
	}
	if b, err := os.ReadFile(usageDailyPath(home)); err == nil {
		_ = json.Unmarshal(b, &u.daily) // a corrupt file starts fresh rather than aborting startup
	}
	return u
}

// Run sweeps open sessions forever. Started once by runBrowse.
func (u *usageRecorder) Run() {
	for range time.Tick(usageSweepInterval) {
		u.sweep(u.now())
	}
}

func sessionKey(board, thread string) string { return board + "/" + thread }

// Touch starts or extends a reading session. Called from the thread page load
// and from every poll that reported itself active.
//
// Duration is measured strictly between touches, so a thread opened and closed
// again before the first 10-second poll records a session of zero seconds.
// That is deliberate: the alternative is inventing a duration nobody observed,
// and a small undercount is a better failure than a made-up number.
func (u *usageRecorder) Touch(board, thread string) {
	if u == nil || board == "" || thread == "" {
		return
	}
	now := u.now()
	u.mu.Lock()
	defer u.mu.Unlock()
	k := sessionKey(board, thread)
	s, ok := u.sessions[k]
	if !ok {
		u.sessions[k] = &usageSession{board: board, thread: thread, first: now, last: now}
		u.today(now).Sessions++
		return
	}
	s.last = now
}

// Catalog records that a board's catalog was opened. Catalog pages don't poll,
// so there is no honest way to measure time spent on them -- this is a count,
// deliberately not a duration.
func (u *usageRecorder) Catalog(board string) {
	if u == nil || board == "" {
		return
	}
	now := u.now()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.today(now).Catalogs++
	u.push(usageEvent{Type: "catalog", At: now.UTC().Format(time.RFC3339), rawBoard: board})
	u.persistLocked()
}

// Save records one saved file.
func (u *usageRecorder) Save(board, thread, ext string, n int64, folder string) {
	if u == nil {
		return
	}
	now := u.now()
	u.mu.Lock()
	defer u.mu.Unlock()
	d := u.today(now)
	d.Saves++
	d.SaveBytes += n
	u.push(usageEvent{
		Type: "save", At: now.UTC().Format(time.RFC3339),
		rawBoard: board, Thread: thread, Ext: ext, Bytes: n, Folder: folder,
	})
	u.persistLocked()
}

// Override is currently unused. Limits were considered and deliberately not
// built: the point of the counter is that any change comes from seeing the
// number, not from the program refusing to serve a page. The field and method
// stay so the daily file's shape is stable if that decision is ever revisited.
func (u *usageRecorder) Override() {
	if u == nil {
		return
	}
	now := u.now()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.today(now).Overrides++
	u.persistLocked()
}

// Snapshot returns a copy of every day's totals. The running service holds the
// authoritative copy in memory, so the stats page reads this rather than the
// file, which lags by up to one sweep.
func (u *usageRecorder) Snapshot() map[string]usageDay {
	if u == nil {
		return map[string]usageDay{}
	}
	now := u.now()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checkpointLocked(now)
	out := make(map[string]usageDay, len(u.daily))
	for k, v := range u.daily {
		out[k] = *v
	}
	return out
}

// SessionSeconds is how long the current unbroken stretch on one thread has
// run. More useful than the daily total while you are actually in a thread:
// "you have been here 40 minutes" lands harder than "2h today".
func (u *usageRecorder) SessionSeconds(board, thread string) int {
	if u == nil {
		return 0
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	s, ok := u.sessions[sessionKey(board, thread)]
	if !ok {
		return 0
	}
	return int(s.last.Sub(s.first).Seconds())
}

// AverageSeconds is the mean daily reading time over the preceding days, today
// excluded. Today's number on its own says nothing -- two hours is only a lot
// or a little next to what you usually do. Days with no activity count as
// zero, deliberately: skipping them would flatter the average.
func (u *usageRecorder) AverageSeconds(days int) int {
	if u == nil || days <= 0 {
		return 0
	}
	now := u.now()
	u.mu.Lock()
	defer u.mu.Unlock()
	total, counted := 0, 0
	for i := 1; i <= days; i++ {
		k := now.AddDate(0, 0, -i).Format("2006-01-02")
		if d, ok := u.daily[k]; ok {
			total += d.Seconds
		}
		counted++
	}
	if counted == 0 {
		return 0
	}
	return total / counted
}

// Today returns a copy of today's totals, for display.
func (u *usageRecorder) Today() usageDay {
	if u == nil {
		return usageDay{}
	}
	now := u.now()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checkpointLocked(now) // so the number shown is current, not up to 30s stale
	return *u.today(now)
}

// --- internals: all of these require u.mu held ---------------------------

func (u *usageRecorder) today(now time.Time) *usageDay {
	k := now.Format("2006-01-02")
	d, ok := u.daily[k]
	if !ok {
		d = &usageDay{}
		u.daily[k] = d
		u.pruneLocked()
	}
	return d
}

func (u *usageRecorder) pruneLocked() {
	if len(u.daily) <= usageDailyKeepDays {
		return
	}
	keys := make([]string, 0, len(u.daily))
	for k := range u.daily {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys[:len(u.daily)-usageDailyKeepDays] {
		delete(u.daily, k)
	}
}

// checkpointLocked folds each open session's elapsed-but-uncounted time into
// the daily total. Incremental rather than counted-at-close on purpose: a
// crash or a service restart then costs at most one sweep interval instead of
// the whole session.
func (u *usageRecorder) checkpointLocked(now time.Time) {
	for _, s := range u.sessions {
		elapsed := s.last.Sub(s.first)
		if delta := elapsed - s.counted; delta > 0 {
			u.today(now).Seconds += int(delta.Seconds())
			s.counted = elapsed
		}
	}
}

func (u *usageRecorder) sweep(now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checkpointLocked(now)
	for k, s := range u.sessions {
		if now.Sub(s.last) < usageIdleTimeout {
			continue
		}
		if secs := int(s.last.Sub(s.first).Seconds()); secs > 0 {
			u.push(usageEvent{
				Type:  "session",
				Start: s.first.UTC().Format(time.RFC3339),
				End:   s.last.UTC().Format(time.RFC3339),
				Secs:  secs, rawBoard: s.board, Thread: s.thread,
			})
		}
		delete(u.sessions, k)
	}
	u.persistLocked()
}

func (u *usageRecorder) push(e usageEvent) {
	if len(u.buffer) >= usageBufferMax {
		u.buffer = u.buffer[1:]
		u.dropped++
	}
	u.buffer = append(u.buffer, e)
}

// persistLocked writes the daily totals, then tries to flush the detail
// buffer. A failed detail flush is normal (locked storage) and is not an error.
func (u *usageRecorder) persistLocked() {
	u.writeDailyLocked()
	u.flushLocked()
}

func (u *usageRecorder) writeDailyLocked() {
	path := usageDailyPath(u.home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	b, err := json.MarshalIndent(u.daily, "", "  ")
	if err != nil {
		return
	}
	// Temp + rename, so an interrupted write can't leave a truncated file
	// that reads as "you did nothing today".
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// flushLocked appends buffered events to this month's detail log, resolving
// real board names to safe words only now -- at the one moment we know the
// storage is writable, which is also the only moment safeWordFor can read its
// own mapping file (that file lives in the storage too).
func (u *usageRecorder) flushLocked() {
	if len(u.buffer) == 0 {
		return
	}
	now := u.now()
	path := usageDetailPath(u.home, now)
	// This used to rely on MkdirAll failing when the storage was locked. It does
	// not: a locked mounted filesystem mountpoint is an ordinary writable directory, so
	// MkdirAll succeeded and the detail log -- which boards, which threads,
	// the part deliberately kept inside the storage -- was appended in plaintext
	// for three weeks. Ask whether the storage is mounted instead of inferring
	// it from a syscall that answers a different question.
	if storageLocked(filepath.Dir(path)) {
		return // keep buffering; it flushes on the next sweep after unlock
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()

	if u.dropped > 0 {
		line, _ := json.Marshal(map[string]any{
			"t": "dropped", "at": now.UTC().Format(time.RFC3339), "count": u.dropped,
		})
		if _, err := fmt.Fprintf(f, "%s\n", line); err == nil {
			u.dropped = 0
		}
	}

	written := 0
	for _, e := range u.buffer {
		if e.rawBoard != "" {
			e.Board = e.rawBoard
		}
		line, merr := json.Marshal(e)
		if merr != nil {
			written++ // unencodable event: drop it rather than wedge the queue
			continue
		}
		if _, werr := fmt.Fprintf(f, "%s\n", line); werr != nil {
			break
		}
		written++
	}
	u.buffer = u.buffer[written:]
}

// usageFmtDuration renders seconds the way a person reads a clock: "2h 14m",
// "47m", "under a minute".
func usageFmtDuration(secs int) string {
	switch {
	case secs < 60:
		return "under a minute"
	case secs < 3600:
		return fmt.Sprintf("%dm", secs/60)
	default:
		return fmt.Sprintf("%dh %02dm", secs/3600, (secs%3600)/60)
	}
}
