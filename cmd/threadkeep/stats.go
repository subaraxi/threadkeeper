// content stats: what the recording in usage.go adds up to.
//
// Two tiers, mirroring where the data lives. The daily totals sit outside the
// storage, so time, saves and session counts are always available. Everything
// that names a board sits inside it, so the per-board breakdown and the
// time-of-day pattern only appear once the storage is unlocked. The page says so
// plainly rather than rendering empty tables and letting you wonder.
//
// Reachable two ways: /stats on the always-on browse server (one click from
// the nav bar, which is where you already are), and `content stats` in a
// terminal for the same numbers without a browser.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// --- loading --------------------------------------------------------------

// loadDailyFromDisk reads the unencrypted totals. Used by the CLI, which has no
// running recorder; the server prefers usageRec's live copy.
func loadDailyFromDisk(home string) map[string]usageDay {
	out := map[string]usageDay{}
	b, err := os.ReadFile(usageDailyPath(home))
	if err != nil {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

type boardStat struct {
	Board     string
	Seconds   int
	Sessions  int
	Durations []int
	Saves     int
	Bytes     int64
	Images    int
	Videos    int
}

// SavesPerSession is the kept-vs-scrolled ratio: how much of what you look at
// you actually keep. A board with many sessions and almost no saves is the
// single most useful thing this page can point at.
func (b boardStat) SavesPerSession() float64 {
	if b.Sessions == 0 {
		return 0
	}
	return float64(b.Saves) / float64(b.Sessions)
}

func (b boardStat) MedianSession() int {
	if len(b.Durations) == 0 {
		return 0
	}
	d := append([]int(nil), b.Durations...)
	sort.Ints(d)
	return d[len(d)/2]
}

type usageDetail struct {
	Boards    []boardStat
	Hours     [24]int // reading seconds by local hour the session started
	Available bool    // false when the storage path is not mounted, so nothing here was readable
}

var videoExtSet = map[string]bool{".webm": true, ".mp4": true, ".mov": true, ".avi": true, ".m4v": true}

// loadUsageDetail reads the encrypted per-board log. A locked storage is an
// expected, non-error outcome -- Available comes back false and callers say so.
// legacyBoardName turns a safe word from a pre-2026-08-26 log line back into
// the board it stood for, so a table is not half "/g/" and half "timber". The
// mapping lives in the storage beside the log, so this works exactly when the
// log itself is readable.
func legacyBoardName(home string, word string) string {
	m, err := loadSafeWordMapping(home)
	if err != nil {
		return word
	}
	for board, w := range m {
		if w == word {
			return board
		}
	}
	return word
}

func loadUsageDetail(home string) usageDetail {
	dir := filepath.Join(dataDir(home), "usage")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return usageDetail{}
	}

	byBoard := map[string]*boardStat{}
	var d usageDetail
	d.Available = true

	resolved := map[string]string{}
	get := func(name string) *boardStat {
		if r, ok := resolved[name]; ok {
			name = r
		} else {
			r = legacyBoardName(home, name)
			resolved[name] = r
			name = r
		}
		if name == "" {
			name = "(unknown)"
		}
		if b, ok := byBoard[name]; ok {
			return b
		}
		b := &boardStat{Board: name}
		byBoard[name] = b
		return b
	}

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			var ev usageEvent
			if json.Unmarshal(sc.Bytes(), &ev) != nil {
				continue // one bad line shouldn't sink the file
			}
			switch ev.Type {
			case "session":
				b := get(ev.Board)
				b.Seconds += ev.Secs
				b.Sessions++
				b.Durations = append(b.Durations, ev.Secs)
				if t, terr := time.Parse(time.RFC3339, ev.Start); terr == nil {
					d.Hours[t.Local().Hour()] += ev.Secs
				}
			case "save":
				b := get(ev.Board)
				b.Saves++
				b.Bytes += ev.Bytes
				if videoExtSet[strings.ToLower(ev.Ext)] {
					b.Videos++
				} else {
					b.Images++
				}
			}
		}
		f.Close()
	}

	for _, b := range byBoard {
		d.Boards = append(d.Boards, *b)
	}
	sort.Slice(d.Boards, func(i, j int) bool { return d.Boards[i].Seconds > d.Boards[j].Seconds })
	return d
}

// --- aggregation over the daily totals -------------------------------------

type dayPoint struct {
	Date string
	Day  usageDay
}

// lastDays returns the last n calendar days ending today, including days with
// no activity -- a gap in the bar chart is information, not something to skip.
func lastDays(daily map[string]usageDay, n int, now time.Time) []dayPoint {
	out := make([]dayPoint, 0, n)
	for i := n - 1; i >= 0; i-- {
		k := now.AddDate(0, 0, -i).Format("2006-01-02")
		out = append(out, dayPoint{Date: k, Day: daily[k]})
	}
	return out
}

func sumDays(pts []dayPoint) usageDay {
	var t usageDay
	for _, p := range pts {
		t.Seconds += p.Day.Seconds
		t.Saves += p.Day.Saves
		t.SaveBytes += p.Day.SaveBytes
		t.Sessions += p.Day.Sessions
		t.Catalogs += p.Day.Catalogs
		t.Overrides += p.Day.Overrides
	}
	return t
}

func meanSession(d usageDay) int {
	if d.Sessions == 0 {
		return 0
	}
	return d.Seconds / d.Sessions
}

// boardLabel writes a board the way it is written everywhere else -- in the
// nav, in the URL, by anyone talking about it.
func boardLabel(board string) string {
	if board == "" {
		return board
	}
	return "/" + board + "/"
}

func fmtBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// --- the web page ----------------------------------------------------------

const statsCSS = `<style>
.stats { max-width: 900px; }
.big { font-size: 3rem; font-weight: 600; line-height: 1.1; margin: 0.2rem 0; }
.sub { color: #999; font-size: 0.9rem; margin-bottom: 1.4rem; }
.stats h2 { font-size: 1rem; text-transform: uppercase; letter-spacing: 0.08em; color: #999;
            border-bottom: 1px solid #333; padding-bottom: 0.3rem; margin: 2rem 0 0.9rem; font-weight: 600; }
.bars { display: flex; align-items: flex-end; gap: 3px; height: 120px; }
.bar { flex: 1; background: #8ab4f8; border-radius: 2px 2px 0 0; min-height: 2px; position: relative; }
.bar.today { background: #f8b48a; }
.barlabels { display: flex; gap: 3px; margin-top: 4px; font-size: 0.65rem; color: #777; }
.barlabels span { flex: 1; text-align: center; overflow: hidden; }
table.stats-t { border-collapse: collapse; width: 100%; font-size: 0.9rem; }
table.stats-t th { text-align: left; color: #999; font-weight: 600; border-bottom: 1px solid #333; padding: 0.4rem 0.6rem 0.4rem 0; }
table.stats-t td { padding: 0.4rem 0.6rem 0.4rem 0; border-bottom: 1px solid #222; }
table.stats-t td.num, table.stats-t th.num { text-align: right; padding-right: 0; }
.locked { background: #1d1a14; border: 1px solid #4a3f28; border-radius: 6px; padding: 0.9rem 1rem; color: #d8c9a8; font-size: 0.9rem; }
.note { color: #777; font-size: 0.82rem; margin-top: 0.6rem; }
</style>`

func handleBrowseStats(w http.ResponseWriter, r *http.Request, home string) {
	daily := map[string]usageDay{}
	if usageRec != nil {
		daily = usageRec.Snapshot()
	} else {
		daily = loadDailyFromDisk(home)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, renderBrowseHead(home))
	fmt.Fprint(w, statsCSS)
	fmt.Fprint(w, renderNavBar(home))
	fmt.Fprint(w, `<div class="topbar"><span class="title">stats</span></div><div class="stats">`)
	fmt.Fprint(w, renderStatsBody(daily, loadUsageDetail(home), time.Now()))
	fmt.Fprint(w, `</div>`)
	fmt.Fprint(w, browsePageFooterPlain)
}

func renderStatsBody(daily map[string]usageDay, det usageDetail, now time.Time) string {
	var b strings.Builder
	today := daily[now.Format("2006-01-02")]

	// --- today ---
	fmt.Fprintf(&b, `<div class="big">%s</div>`, html.EscapeString(usageFmtDuration(today.Seconds)))
	fmt.Fprintf(&b, `<div class="sub">today &middot; %d sessions, averaging %s &middot; %d saved (%s) &middot; %d catalogs`,
		today.Sessions, html.EscapeString(usageFmtDuration(meanSession(today))),
		today.Saves, html.EscapeString(fmtBytes(today.SaveBytes)), today.Catalogs)
	if today.Overrides > 0 {
		fmt.Fprintf(&b, ` &middot; <strong>%d overrides</strong>`, today.Overrides)
	}
	b.WriteString(`</div>`)

	// --- last 14 days ---
	pts := lastDays(daily, 14, now)
	max := 1
	for _, p := range pts {
		if p.Day.Seconds > max {
			max = p.Day.Seconds
		}
	}
	b.WriteString(`<h2>Last 14 days</h2><div class="bars">`)
	for i, p := range pts {
		cls := "bar"
		if i == len(pts)-1 {
			cls = "bar today"
		}
		fmt.Fprintf(&b, `<div class="%s" style="height:%d%%" title="%s: %s"></div>`,
			cls, p.Day.Seconds*100/max, p.Date, usageFmtDuration(p.Day.Seconds))
	}
	b.WriteString(`</div><div class="barlabels">`)
	for _, p := range pts {
		d, _ := time.Parse("2006-01-02", p.Date)
		fmt.Fprintf(&b, `<span>%s</span>`, d.Format("Mon")[:1])
	}
	b.WriteString(`</div>`)

	wk, mo := sumDays(lastDays(daily, 7, now)), sumDays(lastDays(daily, 30, now))
	b.WriteString(`<h2>Totals</h2><table class="stats-t">`)
	b.WriteString(`<tr><th></th><th class="num">time</th><th class="num">sessions</th><th class="num">avg session</th><th class="num">saved</th><th class="num">size</th></tr>`)
	for _, row := range []struct {
		label string
		d     usageDay
	}{{"last 7 days", wk}, {"last 30 days", mo}} {
		fmt.Fprintf(&b, `<tr><td>%s</td><td class="num">%s</td><td class="num">%d</td><td class="num">%s</td><td class="num">%d</td><td class="num">%s</td></tr>`,
			row.label, usageFmtDuration(row.d.Seconds), row.d.Sessions,
			usageFmtDuration(meanSession(row.d)), row.d.Saves, fmtBytes(row.d.SaveBytes))
	}
	b.WriteString(`</table>`)
	fmt.Fprintf(&b, `<div class="note">Storage growth this week: %s. Time counts only while a thread page is in front and has been touched in the last five minutes.</div>`,
		html.EscapeString(fmtBytes(wk.SaveBytes)))

	// --- per board, storage permitting ---
	b.WriteString(`<h2>By board</h2>`)
	if !det.Available {
		b.WriteString(`<div class="locked">The per-board breakdown lives inside the storage, encrypted, because a plaintext record of which boards you read would give away exactly what the storage exists to hide. Run <strong>mount storage</strong> and reload to see it. The totals above are kept separately, carry no board name at all, and work either way.</div>`)
		return b.String()
	}
	if len(det.Boards) == 0 {
		b.WriteString(`<div class="note">Nothing recorded yet.</div>`)
		return b.String()
	}
	b.WriteString(`<table class="stats-t"><tr><th>board</th><th class="num">time</th><th class="num">sessions</th><th class="num">median</th><th class="num">saved</th><th class="num">img/vid</th><th class="num">saves&nbsp;/&nbsp;session</th></tr>`)
	for _, s := range det.Boards {
		fmt.Fprintf(&b, `<tr><td>%s</td><td class="num">%s</td><td class="num">%d</td><td class="num">%s</td><td class="num">%d</td><td class="num">%d&nbsp;/&nbsp;%d</td><td class="num">%.2f</td></tr>`,
			html.EscapeString(boardLabel(s.Board)), usageFmtDuration(s.Seconds), s.Sessions,
			usageFmtDuration(s.MedianSession()), s.Saves, s.Images, s.Videos, s.SavesPerSession())
	}
	// The two halves come from different stores, so they can legitimately
	// disagree -- say so rather than leaving it as a puzzle. Detail events
	// queue while the storage path is not mounted and flush later, so a gap normally
	// closes itself; a permanent one means the queue overflowed.
	var detTotal int
	for _, s := range det.Boards {
		detTotal += s.Seconds
	}
	monthTotal := sumDays(lastDays(daily, 31, now)).Seconds
	b.WriteString(`</table><div class="note">A low saves-per-session with a lot of time is the number worth looking at.`)
	if monthTotal > 0 && detTotal < monthTotal*9/10 {
		fmt.Fprintf(&b, ` These rows add up to %s against %s in the totals above: the per-board log only accrues while the storage is unlocked, and anything recorded meanwhile is queued in memory until it is. A gap that never closes means the queue overflowed.`,
			html.EscapeString(usageFmtDuration(detTotal)), html.EscapeString(usageFmtDuration(monthTotal)))
	}
	b.WriteString(`</div>`)

	// --- time of day ---
	hmax := 1
	for _, v := range det.Hours {
		if v > hmax {
			hmax = v
		}
	}
	b.WriteString(`<h2>Time of day</h2><div class="bars">`)
	for _, v := range det.Hours {
		fmt.Fprintf(&b, `<div class="bar" style="height:%d%%" title="%s"></div>`, v*100/hmax, usageFmtDuration(v))
	}
	b.WriteString(`</div><div class="barlabels">`)
	for h := 0; h < 24; h++ {
		lbl := ""
		if h%3 == 0 {
			lbl = fmt.Sprintf("%d", h)
		}
		fmt.Fprintf(&b, `<span>%s</span>`, lbl)
	}
	b.WriteString(`</div>`)
	return b.String()
}

// --- the terminal version --------------------------------------------------

func runStats(args []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	now := time.Now()
	daily := loadDailyFromDisk(home)
	today := daily[now.Format("2006-01-02")]
	wk := sumDays(lastDays(daily, 7, now))

	fmt.Printf("today        %s over %d sessions (avg %s)\n",
		usageFmtDuration(today.Seconds), today.Sessions, usageFmtDuration(meanSession(today)))
	fmt.Printf("             %d saved, %s\n", today.Saves, fmtBytes(today.SaveBytes))
	if today.Overrides > 0 {
		fmt.Printf("             %d limit overrides\n", today.Overrides)
	}
	fmt.Printf("last 7 days  %s over %d sessions (avg %s), %d saved, %s\n",
		usageFmtDuration(wk.Seconds), wk.Sessions, usageFmtDuration(meanSession(wk)),
		wk.Saves, fmtBytes(wk.SaveBytes))

	det := loadUsageDetail(home)
	if !det.Available {
		fmt.Println("\nper-board detail is inside the storage -- run 'mount storage' to include it")
		return
	}
	if len(det.Boards) == 0 {
		return
	}
	fmt.Printf("\n%-12s %10s %9s %9s %7s %8s\n", "board", "time", "sessions", "median", "saves", "per sess")
	for _, s := range det.Boards {
		fmt.Printf("%-12s %10s %9d %9s %7d %8.2f\n",
			boardLabel(s.Board), usageFmtDuration(s.Seconds), s.Sessions,
			usageFmtDuration(s.MedianSession()), s.Saves, s.SavesPerSession())
	}
}
