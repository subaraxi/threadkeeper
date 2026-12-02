package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLastDaysIncludesEmptyDays(t *testing.T) {
	now := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	daily := map[string]usageDay{"2026-08-18": {Seconds: 100}, "2026-08-16": {Seconds: 50}}
	pts := lastDays(daily, 4, now)
	if len(pts) != 4 {
		t.Fatalf("got %d points, want 4", len(pts))
	}
	// A day with no activity must appear as a zero, not be skipped -- a gap in
	// the chart is information.
	if pts[0].Date != "2026-08-15" || pts[0].Day.Seconds != 0 {
		t.Fatalf("first point = %+v, want an empty 2026-08-15", pts[0])
	}
	if pts[3].Date != "2026-08-18" || pts[3].Day.Seconds != 100 {
		t.Fatalf("last point = %+v, want today with 100s", pts[3])
	}
}

func TestBoardStatMath(t *testing.T) {
	b := boardStat{Sessions: 4, Saves: 1, Durations: []int{10, 500, 30, 40}}
	if got := b.SavesPerSession(); got != 0.25 {
		t.Errorf("SavesPerSession = %v, want 0.25", got)
	}
	// Median, not mean: one 500-second outlier must not drag it up.
	if got := b.MedianSession(); got != 40 {
		t.Errorf("MedianSession = %d, want 40", got)
	}
	var empty boardStat
	if empty.SavesPerSession() != 0 || empty.MedianSession() != 0 {
		t.Error("empty boardStat should not divide by zero")
	}
}

func TestStatsPageSaysSoWhenStorageLocked(t *testing.T) {
	now := time.Date(2026, 8, 18, 3, 0, 0, 0, time.UTC)
	daily := map[string]usageDay{"2026-08-18": {Seconds: 631, Saves: 10, SaveBytes: 9230648, Sessions: 9, Catalogs: 2}}

	out := renderStatsBody(daily, usageDetail{Available: false}, now)
	if !strings.Contains(out, "mount storage") {
		t.Error("locked page should tell you how to see the detail")
	}
	if strings.Contains(out, "<table class=\"stats-t\"><tr><th>board") {
		t.Error("board table rendered despite the storage being locked")
	}
	// The always-available half must still be there.
	if !strings.Contains(out, "10m") {
		t.Errorf("today's time missing from the locked page:\n%s", out)
	}
}

func TestStatsPageShowsBoardsWhenUnlocked(t *testing.T) {
	now := time.Date(2026, 8, 18, 3, 0, 0, 0, time.UTC)
	daily := map[string]usageDay{"2026-08-18": {Seconds: 631, Sessions: 9}}
	det := usageDetail{
		Available: true,
		Boards: []boardStat{
			{Board: "juniper", Seconds: 400, Sessions: 6, Durations: []int{60, 70, 80}, Saves: 9, Images: 7, Videos: 2},
			{Board: "cedar", Seconds: 231, Sessions: 3, Durations: []int{77}, Saves: 1, Images: 1},
		},
	}
	det.Hours[2] = 631

	out := renderStatsBody(daily, det, now)
	for _, want := range []string{"juniper", "cedar", "1.50", "0.33", "Time of day"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats page missing %q", want)
		}
	}
	if strings.Contains(out, "mount storage") {
		t.Error("locked notice shown even though the detail was available")
	}
}

func TestLoadUsageDetailReadsJSONL(t *testing.T) {
	storage := t.TempDir()
	t.Setenv("CONTENT_SAVE_ROOT", storage)
	dir := filepath.Join(storage, "usage")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := strings.Join([]string{
		`{"t":"session","start":"2026-08-18T02:00:00Z","end":"2026-08-18T02:05:00Z","secs":300,"board":"juniper","thread":"1"}`,
		`{"t":"save","at":"2026-08-18T02:03:00Z","board":"juniper","thread":"1","ext":".webm","bytes":2048}`,
		`{"t":"save","at":"2026-08-18T02:04:00Z","board":"juniper","thread":"1","ext":".jpg","bytes":1024}`,
		`not json at all`,
		`{"t":"catalog","at":"2026-08-18T02:06:00Z","board":"cedar"}`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, "2026-08.jsonl"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	d := loadUsageDetail(t.TempDir())
	if !d.Available {
		t.Fatal("detail should be available")
	}
	if len(d.Boards) != 1 || d.Boards[0].Board != "juniper" {
		t.Fatalf("boards = %+v, want just juniper (catalog events carry no time)", d.Boards)
	}
	b := d.Boards[0]
	if b.Seconds != 300 || b.Sessions != 1 || b.Saves != 2 || b.Bytes != 3072 {
		t.Fatalf("aggregation wrong: %+v", b)
	}
	if b.Videos != 1 || b.Images != 1 {
		t.Fatalf("image/video split wrong: %d img, %d vid", b.Images, b.Videos)
	}
}

func TestLoadUsageDetailUnavailableWhenLocked(t *testing.T) {
	t.Setenv("CONTENT_SAVE_ROOT", filepath.Join(t.TempDir(), "does-not-exist"))
	if d := loadUsageDetail(t.TempDir()); d.Available {
		t.Error("an unreadable storage should report Available=false, not empty stats")
	}
}

func TestFmtBytes(t *testing.T) {
	for _, c := range []struct {
		in   int64
		want string
	}{{512, "512 B"}, {2048, "2 KB"}, {9230648, "8.8 MB"}, {3 << 30, "3.0 GB"}} {
		if got := fmtBytes(c.in); got != c.want {
			t.Errorf("fmtBytes(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}
