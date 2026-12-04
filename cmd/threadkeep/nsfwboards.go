package main

import (
	"fmt"
	"net/url"
	"strings"
)

// nsfwBoards are 4chan's NSFW boards (the "Misc. (NSFW)" and "Adult (NSFW)"
// groups on 4chan's front page). They are not part of this tool: they cannot
// be added, opened, browsed, archived, watched or have their media fetched,
// whether by typing a slug, pasting a URL, CONTENT_BOARDS, an old
// boards.json, or a hand-built /img?url=. There is deliberately no setting to
// turn this off.
//
// Only applies to 4chan's own hosts and CDNs: the same slug on another
// imageboard is a different board.
var nsfwBoards = map[string]string{
	// Misc. (NSFW)
	"b":    "Random",
	"r9k":  "ROBOT9001",
	"pol":  "Politically Incorrect",
	"bant": "International/Random",
	"soc":  "Cams & Meetups",
	"s4s":  "Shit 4chan Says",
	// Adult (NSFW)
	"s":   "Sexy Beautiful Women",
	"hc":  "Hardcore",
	"hm":  "Handsome Men",
	"h":   "Hentai",
	"e":   "Ecchi",
	"u":   "Yuri",
	"d":   "Hentai/Alternative",
	"y":   "Yaoi",
	"t":   "Torrents",
	"hr":  "High Resolution",
	"gif": "Adult GIF",
	"aco": "Adult Cartoons",
}

// isNSFWSlug reports whether slug names one of nsfwBoards. Case-insensitive,
// and tolerant of surrounding slashes, so "/B/" is caught too.
func isNSFWSlug(slug string) bool {
	_, ok := nsfwBoards[strings.ToLower(strings.Trim(strings.TrimSpace(slug), "/"))]
	return ok
}

// isFourchanHost covers the board hosts (fourchanHosts) and every 4chan CDN
// (a.4cdn.org for JSON, i.4cdn.org / is2.4chan.org etc. for media).
func isFourchanHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	if fourchanHosts[h] {
		return true
	}
	for _, d := range []string{"4chan.org", "4channel.org", "4cdn.org"} {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

// isNSFWBoard reports whether host+slug is one of 4chan's NSFW boards.
func isNSFWBoard(host, slug string) bool {
	return isFourchanHost(host) && isNSFWSlug(slug)
}

// isNSFWURL reports whether a URL points into a 4chan NSFW board: a page,
// catalog, JSON API URL or media file. Every 4chan URL shape this tool uses
// starts its path with the board slug.
func isNSFWURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	if !isFourchanHost(u.Host) {
		return false
	}
	seg := strings.TrimPrefix(u.EscapedPath(), "/")
	if unesc, err := url.PathUnescape(seg); err == nil {
		seg = unesc
	}
	if i := strings.Index(seg, "/"); i >= 0 {
		seg = seg[:i]
	}
	return isNSFWSlug(seg)
}

// errNSFWBoard is the one message every refusal uses.
func errNSFWBoard(slug string) error {
	return fmt.Errorf("/%s/ is an NSFW board and is not supported by threadkeep", strings.ToLower(strings.Trim(slug, "/")))
}

// errNSFWURL is errNSFWBoard for a refused network request.
var errNSFWURL = fmt.Errorf("NSFW boards are not supported by threadkeep")
