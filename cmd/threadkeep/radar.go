package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type radarConfig struct {
	Keywords []string `json:"keywords"`
}

type radarMatch struct {
	Board   savedBoard
	Thread  catalogThread
	Matched []string
}

const maxRadarBoards = 20

func radarConfigPath(home string) string {
	return filepath.Join(configDir(home), "radar.json")
}

func parseRadarKeywords(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, ",", "\n")
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, "\n") {
		kw := strings.TrimSpace(part)
		norm := blockNormalize(kw)
		if kw == "" || norm == " " || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, kw)
	}
	return out
}

func loadRadarKeywords(home string) []string {
	b, err := os.ReadFile(radarConfigPath(home))
	if err != nil {
		return nil
	}
	var cfg radarConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil
	}
	return parseRadarKeywords(strings.Join(cfg.Keywords, "\n"))
}

func saveRadarKeywords(home string, keywords []string) error {
	clean := parseRadarKeywords(strings.Join(keywords, "\n"))
	return writeConfigJSON(radarConfigPath(home), radarConfig{Keywords: clean})
}

func matchedRadarKeywords(sub, com string, keywords []string) []string {
	if len(keywords) == 0 {
		return nil
	}
	hay := blockNormalize(stripHTML(sub) + " " + stripHTML(com))
	var hits []string
	for _, kw := range keywords {
		needle := blockNormalize(kw)
		if needle == " " {
			continue
		}
		if strings.Contains(hay, needle) {
			hits = append(hits, kw)
		}
	}
	return hits
}

func scanRadar(client *http.Client, boards []savedBoard, keywords, blocked []string) ([]radarMatch, []string) {
	if len(keywords) == 0 || len(boards) == 0 {
		return nil, nil
	}
	if len(boards) > maxRadarBoards {
		boards = boards[:maxRadarBoards]
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		matches []radarMatch
		errs    []string
	)
	sem := make(chan struct{}, 3)

	for _, b := range boards {
		wg.Add(1)
		go func(board savedBoard) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			threads, err := fetchCatalog(client, board.Host, board.Slug)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Sprintf("/%s/ (%s): %v", board.Slug, board.Host, err))
				mu.Unlock()
				return
			}
			var local []radarMatch
			for _, t := range threads {
				if isBlocked(t.Sub, t.Com, blocked) {
					continue
				}
				hits := matchedRadarKeywords(t.Sub, t.Com, keywords)
				if len(hits) == 0 {
					continue
				}
				local = append(local, radarMatch{
					Board:   board,
					Thread:  t,
					Matched: hits,
				})
			}
			if len(local) > 0 {
				mu.Lock()
				matches = append(matches, local...)
				mu.Unlock()
			}
		}(b)
	}
	wg.Wait()

	sort.Slice(matches, func(i, j int) bool {
		if len(matches[i].Matched) != len(matches[j].Matched) {
			return len(matches[i].Matched) > len(matches[j].Matched)
		}
		if matches[i].Thread.Replies != matches[j].Thread.Replies {
			return matches[i].Thread.Replies > matches[j].Thread.Replies
		}
		if matches[i].Board.Slug != matches[j].Board.Slug {
			return matches[i].Board.Slug < matches[j].Board.Slug
		}
		return matches[i].Thread.No > matches[j].Thread.No
	})
	sort.Strings(errs)
	return matches, errs
}

func handleBrowseRadarSave(w http.ResponseWriter, r *http.Request, home string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	kws := parseRadarKeywords(r.FormValue("keywords"))
	if err := saveRadarKeywords(home, kws); err != nil {
		http.Redirect(w, r, "/radar?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	msg := fmt.Sprintf("Radar updated (%d keywords)", len(kws))
	if len(kws) == 0 {
		msg = "Radar keywords cleared"
	}
	http.Redirect(w, r, "/radar?msg="+url.QueryEscape(msg), http.StatusSeeOther)
}

func handleBrowseRadar(w http.ResponseWriter, r *http.Request, client *http.Client, home string) {
	savedKws := loadRadarKeywords(home)
	activeKws := savedKws
	adHoc := strings.TrimSpace(r.URL.Query().Get("q"))
	if adHoc != "" {
		activeKws = parseRadarKeywords(adHoc)
	}

	boards := resolvedBoards(home)
	bl, err := loadBlocklist(home)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	blocked := blockedWords(bl)

	var matches []radarMatch
	var fetchErrs []string
	if len(activeKws) > 0 && gate.coolingFor() <= 0 {
		matches, fetchErrs = scanRadar(client, boards, activeKws, blocked)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, renderBrowseHead(home))
	fmt.Fprint(w, renderNavBar(home))
	fmt.Fprint(w, `<div class="topbar"><span class="title">Topic Radar</span></div>`)
	if msg := r.URL.Query().Get("msg"); msg != "" {
		fmt.Fprintf(w, `<div class="notice-ok">%s</div>`, html.EscapeString(msg))
	}
	if errMsg := r.URL.Query().Get("err"); errMsg != "" {
		fmt.Fprintf(w, `<div class="notice-err">%s</div>`, html.EscapeString(errMsg))
	}

	fmt.Fprintf(w, `<div class="home-panel"><h2>Watch topics across all your boards</h2>
<form class="add-form" method="post" action="/radar/save">
<input type="text" name="keywords" value="%s" placeholder="Comma-separated topics, e.g. openbsd, watercolor, jazz, woodworking">
<button type="submit">Save radar</button>
</form>
<div class="settings-hint" style="margin-top:0.45rem;">Scans %d active boards using whole-word and phrase matching, while still honoring your blocklist.</div>
</div>`, html.EscapeString(strings.Join(savedKws, ", ")), len(boards))

	if len(fetchErrs) > 0 {
		fmt.Fprintf(w, `<div class="notice-err">Some boards could not be reached: %s</div>`,
			html.EscapeString(strings.Join(fetchErrs, "; ")))
	}

	switch {
	case len(activeKws) == 0:
		fmt.Fprint(w, `<div class="stats">Add one or more keywords above to scan your boards for matching live threads.</div>`)
	case gate.coolingFor() > 0:
		fmt.Fprint(w, `<div class="stats">Paused briefly while upstream rate limit cools down.</div>`)
	case len(matches) == 0:
		fmt.Fprintf(w, `<div class="stats">No live threads matched across %d boards right now.</div>`, len(boards))
	default:
		fmt.Fprintf(w, `<div class="stats">%d matching threads across %d boards</div>`, len(matches), len(boards))
		fmt.Fprint(w, `<div class="catalog-grid">`)
		for _, m := range matches {
			t := m.Thread
			title := oneLine(stripHTML(t.Sub))
			if title == "" {
				title = utf8SafeTruncate(oneLine(stripHTML(t.Com)), 80)
			}
			if title == "" {
				title = fmt.Sprintf("#%d", t.No)
			}
			q := threadQuery(m.Board.Host, ThreadRef{Board: m.Board.Slug, ID: fmt.Sprintf("%d", t.No)})
			thumb := `<div class="cnoimg">no image</div>`
			if tu := catalogThumbURL(m.Board.Host, m.Board.Slug, t); tu != "" {
				thumb = fmt.Sprintf(`<img src="/img?url=%s" loading="lazy">`, html.EscapeString(url.QueryEscape(tu)))
			}
			fmt.Fprintf(w, radarCardTmpl,
				html.EscapeString(m.Board.Host), html.EscapeString(m.Board.Slug), fmt.Sprintf("%d", t.No),
				html.EscapeString(title),
				q, thumb,
				html.EscapeString(m.Board.Slug),
				html.EscapeString(strings.Join(m.Matched, ", ")),
				html.EscapeString(title), t.Replies)
		}
		fmt.Fprint(w, `</div>`)
	}

	fmt.Fprint(w, renderFocusTimerFooter(home))
	fmt.Fprint(w, browseSaveJS)
	fmt.Fprint(w, browsePageFooterPlain)
}

const radarCardTmpl = `<div class="catalog-cell" data-host="%s" data-board="%s" data-thread-id="%s">
<button class="banbtn" data-title="%s" title="never show threads with this title again">ban</button>
<a class="catalog-card" href="/thread?%s">%s<div class="radar-meta"><span class="radar-board">/%s/</span><span class="radar-hit">%s</span></div><div class="ctitle">%s</div><div class="creplies">%d replies</div></a>
</div>
`
