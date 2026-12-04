package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The bug this exists to prevent: a burst of outbound requests large enough
// that the board starts refusing everything, including the save the user
// actually asked for. Reported as "download failed: http 429" the same day the
// background cache fill was added.
func TestGateCapsConcurrentFetches(t *testing.T) {
	var live, peak int64
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt64(&live, 1)
		for {
			old := atomic.LoadInt64(&peak)
			if n <= old || atomic.CompareAndSwapInt64(&peak, old, n) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		atomic.AddInt64(&live, -1)
		w.Write([]byte("ok"))
	}))
	defer origin.Close()

	g := newMediaGate()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.acquire()
			defer g.done()
			resp, err := http.Get(origin.URL)
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()

	if peak > mediaMaxConcurrent {
		t.Errorf("%d requests in flight at once, cap is %d", peak, mediaMaxConcurrent)
	}
	if peak == 0 {
		t.Error("nothing ran")
	}
}

// Requests are spaced, so even a slow trickle does not arrive as a spike.
func TestGatePacesStarts(t *testing.T) {
	g := newMediaGate()
	start := time.Now()
	for i := 0; i < 4; i++ {
		g.acquire()
		g.done()
	}
	// Four starts means three gaps.
	if elapsed := time.Since(start); elapsed < 3*mediaMinInterval {
		t.Errorf("four fetches started in %v, expected at least %v apart",
			elapsed, 3*mediaMinInterval)
	}
}

// When the board says 429, everything stands down -- and for as long as it
// asked, not a fixed guess.
func TestRateLimitTriggersCooldown(t *testing.T) {
	g := newMediaGate()
	if d := g.coolingFor(); d != 0 {
		t.Fatalf("cooling before anything happened: %v", d)
	}
	g.noteResponse(&http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": {"7"}},
	})
	d := g.coolingFor()
	if d <= 6*time.Second || d > 7*time.Second {
		t.Errorf("cooldown is %v, expected about 7s from Retry-After", d)
	}
}

// A 429 with no Retry-After still stands down, on a default.
func TestRateLimitWithoutRetryAfter(t *testing.T) {
	g := newMediaGate()
	g.noteResponse(&http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}})
	if d := g.coolingFor(); d <= 0 {
		t.Error("a 429 with no Retry-After did not trigger any cooldown")
	}
}

func TestParseRetryAfter(t *testing.T) {
	if d, ok := parseRetryAfter("12"); !ok || d != 12*time.Second {
		t.Errorf("seconds form: got %v %v", d, ok)
	}
	future := time.Now().Add(20 * time.Second).UTC().Format(http.TimeFormat)
	if d, ok := parseRetryAfter(future); !ok || d < 15*time.Second {
		t.Errorf("http-date form: got %v %v", d, ok)
	}
	if _, ok := parseRetryAfter(""); ok {
		t.Error("empty header should not set a cooldown")
	}
	if _, ok := parseRetryAfter("nonsense"); ok {
		t.Error("unparseable header should not set a cooldown")
	}
}

// The save path must explain a 429 rather than repeating the number.
func TestSaveExplainsRateLimiting(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer origin.Close()

	_, err := downloadForSave(origin.Client(), origin.URL+"/wsg/1.webm")
	if err == nil {
		t.Fatal("a 429 was reported as success")
	}
	msg := fmt.Sprint(err)
	if msg == "http 429" {
		t.Error("still reporting the bare status code")
	}
	if !strings.Contains(msg, "rate-limiting") || !strings.Contains(msg, "try again") {
		t.Errorf("unhelpful message: %q", msg)
	}
}

// A board asking for a very long wait must not take the whole tool down with
// it. Seen live: i.4cdn.org answered a video request with 429 and Retry-After
// for twenty-nine minutes. Honoured literally that is half an hour of nothing
// loading, escapable only by restarting the service -- which is worse for the
// board than a paced retry, because that is what a person will actually do.
func TestVeryLongRetryAfterIsCapped(t *testing.T) {
	g := newMediaGate()
	g.noteResponse(&http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": {"1740"}}, // 29 minutes
	})
	d := g.coolingFor()
	if d > mediaMaxCooldown {
		t.Errorf("cooling for %v; capped at %v", d, mediaMaxCooldown)
	}
	if d <= 0 {
		t.Error("a 429 must still stand down for a while")
	}
}

// The refusal has to be visible. A video that never starts looks identical to
// a broken player, and that ambiguity is what sent this hunt into the wrong
// half of the system more than once.
func TestRateLimitIsShownOnThePage(t *testing.T) {
	// `gate` is process-wide, which is right for the program and awkward for
	// tests: another test in this package hits a 429 deliberately and leaves
	// the cooldown set. Start from a known state and put it back.
	gate.mu.Lock()
	gate.coolUntil = time.Time{}
	gate.mu.Unlock()
	defer func() { gate.mu.Lock(); gate.coolUntil = time.Time{}; gate.mu.Unlock() }()

	if renderRateLimitBanner() != "" {
		t.Fatal("banner shown when nothing is wrong")
	}
	gate.noteResponse(&http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": {"45"}},
	})
	got := renderRateLimitBanner()
	if !strings.Contains(got, "rate limit") {
		t.Errorf("no rate-limit banner: %q", got)
	}
	if !strings.Contains(got, "nothing is broken") {
		t.Error("the banner should say the tool is not at fault")
	}
}
