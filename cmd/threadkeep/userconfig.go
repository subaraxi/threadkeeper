package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// userSettings stores browser-configurable preferences in
// ~/.config/threadkeep/settings.json. Environment variables (such as
// CONTENT_SAVE_ROOT) always take precedence so managed/mounted setups cannot
// be accidentally bypassed from the browser.
type userSettings struct {
	SaveDir        string `json:"save_dir,omitempty"`
	Theme          string `json:"theme,omitempty"`           // "dark" (default) or "light"
	AutoRefresh    *bool  `json:"auto_refresh,omitempty"`    // default true
	AutoplayVideo  *bool  `json:"autoplay_video,omitempty"`  // default false (saves bandwidth)
	FocusMinutes   int    `json:"focus_minutes,omitempty"`   // 0 = off, >0 = gentle reminder
	PacksDismissed bool   `json:"packs_dismissed,omitempty"` // hides first-run pack banner
	UpdateCheck    *bool  `json:"update_check,omitempty"`    // default true; see updatecheck.go
}

type savedBoard struct {
	Host string `json:"host"`
	Slug string `json:"slug"`
}

type starterPack struct {
	ID     string
	Title  string
	Desc   string
	Boards []savedBoard
}

var starterPacks = []starterPack{
	{
		ID:    "animals",
		Title: "Animals & Nature",
		Desc:  "Wildlife, pets, hiking, and outdoors",
		Boards: []savedBoard{
			{Host: "boards.4chan.org", Slug: "an"},
			{Host: "boards.4chan.org", Slug: "out"},
		},
	},
	{
		ID:    "culture",
		Title: "Music, Books & Film",
		Desc:  "Music discovery, literature, and movies",
		Boards: []savedBoard{
			{Host: "boards.4chan.org", Slug: "mu"},
			{Host: "boards.4chan.org", Slug: "lit"},
			{Host: "boards.4chan.org", Slug: "tv"},
		},
	},
	{
		ID:    "tech",
		Title: "Tech & DIY",
		Desc:  "Computing, software, hardware, and projects",
		Boards: []savedBoard{
			{Host: "boards.4chan.org", Slug: "g"},
			{Host: "boards.4chan.org", Slug: "diy"},
		},
	},
	{
		ID:    "visual",
		Title: "Art, Photo & Wallpapers",
		Desc:  "Wallpapers, photography, and artwork critique",
		Boards: []savedBoard{
			{Host: "boards.4chan.org", Slug: "wg"},
			{Host: "boards.4chan.org", Slug: "p"},
			{Host: "boards.4chan.org", Slug: "ic"},
		},
	},
}

func configDir(home string) string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "threadkeep")
}

func boardsConfigPath(home string) string   { return filepath.Join(configDir(home), "boards.json") }
func settingsConfigPath(home string) string { return filepath.Join(configDir(home), "settings.json") }

func writeConfigJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cfg-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func loadUserSettings(home string) userSettings {
	var s userSettings
	b, err := os.ReadFile(settingsConfigPath(home))
	if err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Theme != "light" {
		s.Theme = "dark"
	}
	if s.FocusMinutes < 0 || s.FocusMinutes > 480 {
		s.FocusMinutes = 0
	}
	return s
}

func (s userSettings) autoRefreshEnabled() bool {
	if s.AutoRefresh == nil {
		return true
	}
	return *s.AutoRefresh
}

func (s userSettings) updateCheckEnabled() bool {
	if s.UpdateCheck == nil {
		return true
	}
	return *s.UpdateCheck
}

func (s userSettings) autoplayEnabled() bool {
	if s.AutoplayVideo == nil {
		return false
	}
	return *s.AutoplayVideo
}

func saveUserSettings(home string, s userSettings) error {
	if s.Theme != "light" {
		s.Theme = "dark"
	}
	if s.FocusMinutes < 0 {
		s.FocusMinutes = 0
	}
	if s.FocusMinutes > 480 {
		s.FocusMinutes = 480
	}
	s.SaveDir = strings.TrimSpace(s.SaveDir)
	if s.SaveDir != "" {
		if strings.HasPrefix(s.SaveDir, "~/") {
			s.SaveDir = filepath.Join(home, s.SaveDir[2:])
		}
		if !filepath.IsAbs(s.SaveDir) {
			return errors.New("save folder must be an absolute path (or start with ~/)")
		}
		s.SaveDir = filepath.Clean(s.SaveDir)
	}
	return writeConfigJSON(settingsConfigPath(home), s)
}

// loadUserBoards reads ~/.config/threadkeep/boards.json.
// Returns (boards, true) if a user file exists (even if intentionally empty),
// or (nil, false) if the user has never customized their boards yet.
func loadUserBoards(home string) ([]savedBoard, bool) {
	b, err := os.ReadFile(boardsConfigPath(home))
	if err != nil {
		return nil, false
	}
	var raw []savedBoard
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, false
	}
	out := make([]savedBoard, 0, len(raw))
	seen := map[string]bool{}
	for _, entry := range raw {
		h := strings.ToLower(strings.TrimSpace(entry.Host))
		sl := strings.TrimSpace(entry.Slug)
		if h == "" || !boardSlugRe.MatchString(sl) || isNSFWSlug(sl) {
			continue
		}
		key := h + "/" + sl
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, savedBoard{Host: h, Slug: sl})
	}
	return out, true
}

func saveUserBoards(home string, boards []savedBoard) error {
	clean := make([]savedBoard, 0, len(boards))
	seen := map[string]bool{}
	for _, entry := range boards {
		h := strings.ToLower(strings.TrimSpace(entry.Host))
		sl := strings.TrimSpace(entry.Slug)
		if h == "" || !boardSlugRe.MatchString(sl) || isNSFWSlug(sl) {
			continue
		}
		key := h + "/" + sl
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, savedBoard{Host: h, Slug: sl})
	}
	return writeConfigJSON(boardsConfigPath(home), clean)
}

// parseBoardInput accepts a bare slug ("mu", "/an/", "music") OR a full board
// URL ("https://boards.4chan.org/mu/", "https://lainchan.org/tech/").
func parseBoardInput(raw string) (savedBoard, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return savedBoard{}, errors.New("enter a board name (like mu or an) or paste a board URL")
	}
	if strings.Contains(s, "://") {
		if isNSFWURL(s) {
			return savedBoard{}, errNSFWURL
		}
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return savedBoard{}, errors.New("invalid board URL")
		}
		host, slug, err := parseBoardURL(s)
		if err != nil {
			// Also accept a thread URL and extract its board cleanly.
			if ref, terr := parseThreadURL(s, ""); terr == nil && ref.Board != "" {
				return savedBoard{Host: strings.ToLower(u.Host), Slug: ref.Board}, nil
			}
			return savedBoard{}, errors.New("could not find a board name in that URL")
		}
		return savedBoard{Host: strings.ToLower(host), Slug: slug}, nil
	}
	slug := strings.Trim(s, "/")
	if !boardSlugRe.MatchString(slug) {
		return savedBoard{}, errors.New("board name must use letters, numbers, or underscores (for example: mu, an, g)")
	}
	if isNSFWSlug(slug) {
		return savedBoard{}, errNSFWBoard(slug)
	}
	return savedBoard{Host: "boards.4chan.org", Slug: slug}, nil
}

// resolvedBoards returns the active boards for /home and the nav bar.
// Priority:
//  1. CONTENT_BOARDS env var (if set — used by services and external wrappers)
//  2. ~/.config/threadkeep/boards.json (if the user has customized boards)
//  3. Safe built-in defaults (g, adv, wg)
func resolvedBoards(home string) []savedBoard {
	if raw := strings.TrimSpace(os.Getenv("CONTENT_BOARDS")); raw != "" {
		var out []savedBoard
		seen := map[string]bool{}
		for _, part := range strings.Split(raw, ",") {
			slug := strings.TrimSpace(part)
			if slug == "" || seen[slug] || !boardSlugRe.MatchString(slug) || isNSFWSlug(slug) {
				continue
			}
			seen[slug] = true
			out = append(out, savedBoard{Host: "boards.4chan.org", Slug: slug})
		}
		if len(out) > 0 {
			return out
		}
	}
	if boards, ok := loadUserBoards(home); ok {
		return boards
	}
	out := make([]savedBoard, 0, len(curatedBoards))
	for _, cb := range curatedBoards {
		out = append(out, savedBoard{Host: "boards.4chan.org", Slug: cb.Slug})
	}
	return out
}
