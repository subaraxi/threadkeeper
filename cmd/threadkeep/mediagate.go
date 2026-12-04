// Pace outbound requests to the board, so this tool cannot rate-limit itself.
//
// Added 2026-08-19 after a "download failed: http 429" on a save. The cause
// was a change made the same day: a <video> range-requests from its first
// byte, which cannot fill the cache, so a range miss started a background full
// download of that file. Sound in itself -- but with the cache just cleared,
// opening one thread fired the browser's own request for every image AND a
// background download for every video, all at once, with nothing limiting
// concurrency anywhere in the program. The board saw a burst of a hundred
// requests from one address and started refusing everything, including the
// save the user had actually asked for.
//
// So: one gate in front of every outbound media fetch. A few at a time, spaced
// out, and when the board says 429 everything stands down for as long as it
// asks.
//
// The background fill itself is gone (same day). It existed because a range
// request could not populate the cache -- but "bytes=0-", which is what a
// media element actually sends, IS the whole file, so handleBrowseImg now
// answers that one with a full fetch it caches on the way past. One download
// per video, no second request racing the first.
package main

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	// Concurrent outbound media fetches. Three is enough to keep a page
	// filling briskly on a ~146KB/s link and far below anything a board would
	// consider abuse.
	mediaMaxConcurrent = 3
	// Minimum gap between starting two fetches. Paces a burst without being
	// noticeable on a single image.
	mediaMinInterval = 150 * time.Millisecond
	// How long to stand down after a 429 that carries no Retry-After.
	mediaDefaultCooldown = 30 * time.Second
	// And the most we will stand down for, whatever Retry-After says.
	//
	// Seen live on 2026-08-19: i.4cdn.org answered a video request with 429
	// and Retry-After for TWENTY-NINE MINUTES. Honouring that literally makes
	// the whole tool dead for half an hour -- including pictures it could
	// otherwise fetch -- and the only way out is restarting the service, since
	// the cooldown lives in memory. A user who has to restart a service to
	// make a program work will restart it, which is worse for the board than a
	// paced retry.
	//
	// So the header is treated as what it is: a strong hint. Wait two minutes,
	// then try again slowly. If the board is still refusing, the next 429 sets
	// another two minutes, which is the same restraint expressed in a way that
	// leaves the program usable.
	mediaMaxCooldown = 2 * time.Minute
)

type mediaGate struct {
	slots chan struct{}

	mu        sync.Mutex
	nextStart time.Time
	coolUntil time.Time
}

func newMediaGate() *mediaGate {
	return &mediaGate{slots: make(chan struct{}, mediaMaxConcurrent)}
}

// gate is process-wide on purpose: the point is a single ceiling on what this
// program does to the board, not a per-handler one.
var gate = newMediaGate()

// coolingFor reports how long the board has asked to be left alone, or 0.
func (g *mediaGate) coolingFor() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d := time.Until(g.coolUntil); d > 0 {
		return d
	}
	return 0
}

// acquire blocks until it is this request's turn. Release with done().
//
// The cooldown is waited out BEFORE taking a slot, which is not a detail. The
// first version took the slot and then slept: during a cooldown three requests
// sat holding all three slots doing nothing while every other request queued
// behind them on the channel. A 429 with a long Retry-After therefore froze
// the whole page instead of slowing it, and from the outside that looks
// exactly like media that will not load.
func (g *mediaGate) acquire() {
	for {
		wait := g.coolingFor()
		if wait <= 0 {
			break
		}
		time.Sleep(wait)
	}
	g.slots <- struct{}{}
	for {
		g.mu.Lock()
		wait := time.Until(g.nextStart)
		if wait <= 0 {
			g.nextStart = time.Now().Add(mediaMinInterval)
			g.mu.Unlock()
			return
		}
		g.mu.Unlock()
		time.Sleep(wait)
	}
}

func (g *mediaGate) done() { <-g.slots }

// noteResponse watches for the board asking us to stop. 429 is the explicit
// one; 503 usually means the same thing from a CDN in front of it.
func (g *mediaGate) noteResponse(resp *http.Response) {
	if resp == nil {
		return
	}
	if resp.StatusCode != http.StatusTooManyRequests &&
		resp.StatusCode != http.StatusServiceUnavailable {
		return
	}
	cool := mediaDefaultCooldown
	if d, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
		cool = d
	}
	if cool > mediaMaxCooldown {
		cool = mediaMaxCooldown
	}
	g.mu.Lock()
	if until := time.Now().Add(cool); until.After(g.coolUntil) {
		g.coolUntil = until
	}
	g.mu.Unlock()
}

// parseRetryAfter handles both forms the header takes: a number of seconds, or
// an HTTP date.
func parseRetryAfter(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
		return 0, true
	}
	return 0, false
}

// fetchMedia is the only way this program talks to a board's media host.
func fetchMedia(client *http.Client, req *http.Request) (*http.Response, error) {
	if req.URL != nil && isNSFWURL(req.URL.String()) {
		return nil, errNSFWURL
	}
	gate.acquire()
	defer gate.done()
	resp, err := client.Do(req)
	gate.noteResponse(resp)
	return resp, err
}
