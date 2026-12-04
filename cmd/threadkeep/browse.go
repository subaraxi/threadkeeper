// content browse's data layer: catalog fetching, blocklist storage, and
// video-inclusive media detection -- kept separate from archive.go's own
// image-only postImages/imageExts, which stay image-only on purpose
// (archival text+images has no reason to want video; a live browse view
// does, so this adds a parallel path instead of changing archive.go's
// existing behavior for `content archive`).
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// mediaExts is imageExts (archive.go) plus video -- a live browse page can
// show a real <video> element, unlike a plain-text markdown archive.
var mediaExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true,
	".webp": true, ".bmp": true, ".jfif": true, ".avif": true,
	".webm": true, ".mp4": true, ".mov": true, ".avi": true, ".m4v": true,
}

var videoFileExts = map[string]bool{
	".webm": true, ".mp4": true, ".mov": true, ".avi": true, ".m4v": true,
}

// postMedia is postImages' (archive.go) video-inclusive counterpart --
// same shape, same imageRef type, just a wider extension allowlist.
func postMedia(p Post) []imageRef {
	var out []imageRef
	if p.Tim != 0 && mediaExts[strings.ToLower(p.Ext)] {
		out = append(out, imageRef{p.Tim, p.Ext})
	}
	for _, f := range p.ExtraFiles {
		if f.Tim != 0 && mediaExts[strings.ToLower(f.Ext)] {
			out = append(out, imageRef{f.Tim, f.Ext})
		}
	}
	return out
}

// --- board/catalog URL parsing (parseThreadURL's counterpart, archive.go) --

var boardShapeRe = regexp.MustCompile(`^/([a-zA-Z0-9_]+)/?(?:catalog(?:\.html)?)?/?$`)

// parseBoardURL extracts a bare board index or catalog URL's host+board --
// content browse's second entry shape alongside parseThreadURL's thread
// shape. Only called once parseThreadURL has already failed to match, so
// this doesn't need to worry about thread/res paths at all.
func parseBoardURL(src string) (host, board string, err error) {
	u, uerr := url.Parse(src)
	if uerr != nil || u.Host == "" {
		return "", "", fmt.Errorf("couldn't parse %q as a URL", src)
	}
	m := boardShapeRe.FindStringSubmatch(u.Path)
	if m == nil {
		return "", "", fmt.Errorf("couldn't find a board name in %q", src)
	}
	if isNSFWBoard(u.Host, m[1]) {
		return "", "", errNSFWBoard(m[1])
	}
	return u.Host, m[1], nil
}

// --- catalog fetching --------------------------------------------------

type catalogThread struct {
	No      uint64 `json:"no"`
	Sub     string `json:"sub"`
	Com     string `json:"com"`
	Tim     int64  `json:"tim"`
	Ext     string `json:"ext"`
	Replies int    `json:"replies"`
}

type catalogPage struct {
	Threads []catalogThread `json:"threads"`
}

// catalogJSONURL mirrors buildThreadRef's (archive.go) own
// fourchanHosts-branching, for a board's catalog instead of one thread.
func catalogJSONURL(host, board string) string {
	if fourchanHosts[host] {
		return fmt.Sprintf("https://a.4cdn.org/%s/catalog.json", board)
	}
	return fmt.Sprintf("https://%s/%s/catalog.json", host, board)
}

// catalogThumbURL builds a catalog thread's OP thumbnail URL. 4chan's
// thumbnails are always .jpg regardless of the original attachment's real
// extension (confirmed live: fetched a real catalog thread's tim, requested
// "<tim>s.jpg", got a real 200 with real JPEG bytes back) -- a real,
// specific convention, not a guess. Non-4chan hosts have no single
// confirmed thumbnail convention across the ~125-site list this tool
// otherwise supports, so this falls back to the full image (imageURL,
// archive.go) rather than guessing a path shape that might be wrong.
func catalogThumbURL(host, board string, t catalogThread) string {
	if t.Tim == 0 {
		return ""
	}
	if fourchanHosts[host] {
		return fmt.Sprintf("https://i.4cdn.org/%s/%ds.jpg", board, t.Tim)
	}
	// Same vichan-style same-origin convention imageURL (archive.go) uses
	// for full images -- no separate confirmed thumbnail path shape across
	// the ~125-site list, so this is the full image, not an actual thumb.
	return fmt.Sprintf("https://%s/%s/src/%d%s", host, board, t.Tim, t.Ext)
}

// curatedBoard is one entry in the home page's quick-access board list.
type curatedBoard struct {
	Slug, Name string
}

// curatedBoards is the default set of one-click boards on the home page.
// Set CONTENT_BOARDS (comma-separated board slugs) to customize the list.
var curatedBoards = []curatedBoard{
	{"g", "Technology"},
	{"adv", "Advice"},
	{"wg", "Wallpapers/General"},
}

var boardSlugRe = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func activeBoards() []curatedBoard {
	raw := strings.TrimSpace(os.Getenv("CONTENT_BOARDS"))
	if raw == "" {
		return curatedBoards
	}
	var out []curatedBoard
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		slug := strings.TrimSpace(part)
		if slug == "" || seen[slug] || !boardSlugRe.MatchString(slug) || isNSFWSlug(slug) {
			continue
		}
		seen[slug] = true
		out = append(out, curatedBoard{Slug: slug, Name: slug})
	}
	if len(out) == 0 {
		return curatedBoards
	}
	return out
}

func fetchCatalog(client *http.Client, host, board string) ([]catalogThread, error) {
	if isNSFWBoard(host, board) || isNSFWURL(catalogJSONURL(host, board)) {
		return nil, errNSFWBoard(board)
	}
	req, err := http.NewRequest(http.MethodGet, catalogJSONURL(host, board), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "content-ext/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}

	var pages []catalogPage
	if err := json.Unmarshal(body, &pages); err != nil {
		return nil, err
	}
	var threads []catalogThread
	for _, pg := range pages {
		threads = append(threads, pg.Threads...)
	}
	return threads, nil
}

// --- per-board blocklist -------------------------------------------------
// Same concept as the userscript's GM_setValue('blockedWords_'+board, [...]),
// stored instead as one small JSON file under collection -- board -> words,
// same shape/location convention as categories.go's board-safe-words.json.

// blocklistPath is OUTSIDE the storage, beside daily.json, since 2026-09-01.
//
// It used to live in the storage with the saved pictures, on the reasoning that a
// list of banned thread titles says something about what you read. True, but it
// made the feature not work: reading needs no unlock, so the storage path is not mounted
// for most browsing -- and a locked mountpoint meant the list could not be READ
// (so nothing was filtered) and a ban could not be WRITTEN (so it failed with a
// 503). Banning a thread and watching it come back was not a bug in the
// matching; the list was simply never there.
//
// A blocklist that only works while unlocked is a blocklist that does not work.
// The cost is a plaintext file naming the titles you refuse to see, which is
// less than daily.json's neighbours give away and far less than the pictures.
func blocklistPath(home string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "content", "blocklist.json")
}

// legacyBlocklistPath is where it lived before that. Read when readable, never
// written, so bans made before the move are not lost.
func legacyBlocklistPath(home string) string {
	return filepath.Join(dataDir(home), "board-blocklist.json")
}

// blocklistGlobalKey is the single key the blocklist is stored under since
// 2026-09-01. Before that the file was keyed by board, so banning "ai" on /g/
// left it visible on every other board -- and a word worth banning is worth
// banning everywhere, which is the whole point of a blocklist.
//
// No board is called "*", so this cannot collide with a real one.
const blocklistGlobalKey = "*"

// blockedWords is the effective list: everything in the file, from every key,
// as one set. Reading it as a union is what makes the change to a global list
// lossless -- entries added per board before 2026-09-01 keep working and simply
// apply everywhere now, which is what was asked for. Sorted so the form and
// the file read the same way twice running.
func blockedWords(m map[string][]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, words := range m {
		for _, w := range words {
			key := blockNormalize(w)
			if key == " " || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

func loadBlocklist(home string) (map[string][]string, error) {
	m := map[string][]string{}
	b, err := os.ReadFile(blocklistPath(home))
	switch {
	case err == nil:
		if jerr := json.Unmarshal(b, &m); jerr != nil {
			return nil, fmt.Errorf("parsing %s: %w", blocklistPath(home), jerr)
		}
	case !os.IsNotExist(err):
		return nil, err
	}
	// Anything banned before the move, read ONLY while the new file does not
	// exist yet. Once it does, it is the whole truth.
	//
	// Merging both every time was a bug, and a compounding one: every ban read
	// the new file (which already held the old entries, copied in by the
	// previous ban) plus the legacy file again, then wrote the lot back. Eight
	// bans left eight copies of the old list. Filtering was unaffected --
	// blockedWords dedupes before matching -- so the only visible symptom was a
	// file growing by seventy-odd lines per click.
	if err == nil {
		return m, nil
	}
	if old, oerr := os.ReadFile(legacyBlocklistPath(home)); oerr == nil {
		var legacy map[string][]string
		if json.Unmarshal(old, &legacy) == nil {
			for k, v := range legacy {
				m[k] = append(m[k], v...)
			}
		}
	}
	return m, nil
}

func saveBlocklist(home string, m map[string][]string) error {
	path := blocklistPath(home)
	// No storage guard: this file is deliberately outside the storage so a ban
	// works while it is locked, which is when most browsing happens. See
	// blocklistPath.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Always written deduplicated, under the one key, whatever shape the
	// caller passed in. Belt as well as braces for the compounding bug above:
	// no caller can put the same title in the file twice, and a file that grew
	// duplicates before is compacted by the next write.
	if words := blockedWords(m); len(words) > 0 {
		m = map[string][]string{blocklistGlobalKey: words}
	} else {
		m = map[string][]string{}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// blockNormalize reduces text to " word word word " -- lowercased, every run
// of non-letter/digit collapsed to a single space, and padded at both ends.
//
// That padding is the whole trick. Searching the result for " ai " can only
// match the WORD ai: "rain" normalises to " rain " which does not contain
// " ai ", while "AI slop general" normalises to " ai slop general " which
// does. No regular expression, no \b (which in Go is ASCII-only and would
// misjudge an accented word), and phrases work for free -- " desktop general "
// is looked for exactly like a single word is.
func blockNormalize(s string) string {
	var b strings.Builder
	b.WriteByte(' ')
	prevSpace := true
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevSpace = false
		case !prevSpace:
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	if !prevSpace {
		b.WriteByte(' ')
	}
	return b.String()
}

// isBlocked checks a catalog thread's subject+body against the blocked list.
//
// Whole words, not substrings, since 2026-08-31. It used to be
// strings.Contains, so banning "ai" hid every thread mentioning rain, said,
// trailer or waifu -- the list was unusable for short words, which are exactly
// the words worth banning. An entry of several words matches that phrase, and
// only that phrase, which is what makes banning a whole recurring thread title
// possible.
func isBlocked(sub, com string, words []string) bool {
	return matchesAny(sub, com, words)
}

// matchesAny is the shared matcher: does this thread's subject or body contain
// any of these words or phrases, as whole words? The blocklist uses it to hide
// and the allowlist uses it to keep, so the two agree exactly about what
// "matches" means.
func matchesAny(sub, com string, words []string) bool {
	if len(words) == 0 {
		return false
	}
	hay := blockNormalize(stripHTML(sub) + " " + stripHTML(com))
	for _, w := range words {
		needle := blockNormalize(w)
		if needle == " " {
			continue // an entry of only punctuation matches nothing, not everything
		}
		if strings.Contains(hay, needle) {
			return true
		}
	}
	return false
}

// --- per-board allowlist ---------------------------------------------------
//
// The blocklist's opposite, and deliberately NOT global. "Show only these
// titles" makes sense on a board whose threads repeat -- /wg/ runs the same
// two dozen generals forever -- and would blank every other board if it
// applied to them, which is why this one is keyed by board where the blocklist
// is not.
//
// A board with no allowlist is unfiltered, exactly as before. Only a board that
// has one is reduced to it.
func allowlistPath(home string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "content", "allowlist.json")
}

func loadAllowlist(home string) (map[string][]string, error) {
	m := map[string][]string{}
	b, err := os.ReadFile(allowlistPath(home))
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if jerr := json.Unmarshal(b, &m); jerr != nil {
		return nil, fmt.Errorf("parsing %s: %w", allowlistPath(home), jerr)
	}
	return m, nil
}

func saveAllowlist(home string, m map[string][]string) error {
	path := allowlistPath(home)
	// Outside the storage for the same reason the blocklist is: filtering has to
	// work while locked, which is most of the time.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Deduplicated per board, and a board with nothing left drops out rather
	// than sitting there as an empty list that reads like "allow nothing".
	out := map[string][]string{}
	for board, words := range m {
		if kept := blockedWords(map[string][]string{board: words}); len(kept) > 0 {
			out[board] = kept
		}
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// postThumbURL is catalogThumbURL's counterpart for a post's own attachment:
// 4chan generates "<tim>s.jpg" for every attachment, video included, which is
// what makes a poster frame possible for a webm without downloading the webm.
//
// Returns "" for non-4chan hosts. There is no confirmed thumbnail path shape
// across the ~125-site list this tool otherwise supports, and guessing one
// would produce broken images on every one of them -- the caller falls back to
// the full file, which is what those hosts got before this existed.
func postThumbURL(ref ThreadRef, im imageRef) string {
	if im.Tim == 0 || ref.JSONURL != "" {
		return ""
	}
	return fmt.Sprintf("https://i.4cdn.org/%s/%ds.jpg", ref.Board, im.Tim)
}
