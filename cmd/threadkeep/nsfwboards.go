package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// nsfwBoards are 4chan's NSFW boards (the "Misc. (NSFW)" and "Adult (NSFW)"
// groups on 4chan's front page). They are not part of this tool: they cannot
// be added, opened, browsed, archived, watched or have their media fetched,
// whether by typing a slug, pasting a URL, CONTENT_BOARDS, an old
// boards.json, a hand-built /img?url=, or a redirect. There is deliberately
// no setting to turn this off.
//
// The slugs are blocked on every site, not only 4chan: on other imageboards
// these names are overwhelmingly used for the same kind of board.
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

// isNSFWURL reports whether a URL points into one of nsfwBoards on any site:
// a board page, catalog, thread, JSON API URL or media file. Every URL this
// tool builds or accepts for a board (/<board>/, /<board>/catalog.json,
// /<board>/thread/<id>, /<board>/res/<id>.html, /<board>/src/<file>, and
// 4chan's a.4cdn.org / i.4cdn.org equivalents) starts its path with the
// board slug, so the first path segment is the board.
func isNSFWURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	seg := strings.TrimPrefix(u.EscapedPath(), "/")
	if i := strings.Index(seg, "/"); i >= 0 {
		seg = seg[:i]
	}
	if unesc, err := url.PathUnescape(seg); err == nil {
		seg = unesc
	}
	return isNSFWSlug(seg)
}

// refuseNSFWRedirect is every HTTP client's CheckRedirect: without it, a URL
// that passed isNSFWURL could still land on a blocked board by redirecting
// there. Otherwise behaves like net/http's default (stop after 10 hops).
func refuseNSFWRedirect(req *http.Request, via []*http.Request) error {
	if isNSFWURL(req.URL.String()) {
		return errNSFWURL
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

// errNSFWBoard is the one message every refusal uses.
func errNSFWBoard(slug string) error {
	return fmt.Errorf("/%s/ is an NSFW board and is not supported by threadkeep", strings.ToLower(strings.Trim(slug, "/")))
}

// errNSFWURL is errNSFWBoard for a refused network request.
var errNSFWURL = fmt.Errorf("NSFW boards are not supported by threadkeep")
