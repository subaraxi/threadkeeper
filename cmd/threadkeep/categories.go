// Category safe-words: real board slugs never get written to disk (or to
// this repo) as folder names. Each board is mapped to a neutral word from
// safeWordList on first use; the actual board->word mapping lives only in
// a local, gitignored-equivalent file under the collection data dir, never in
// source control, so the repo itself reveals nothing about which real
// board a given category corresponds to.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// safeWordList is intentionally generic -- no thematic connection to any
// board's actual content, so the word itself gives nothing away even if
// seen. Assigned in order as new boards are first archived.
var safeWordList = []string{
	"juniper", "cedar", "harbor", "quartz", "amber", "granite", "willow",
	"compass", "ember", "cobalt", "thistle", "lantern", "driftwood",
	"marble", "sable", "indigo", "birch", "tundra", "orchid", "canyon",
	"meadow", "basalt", "cinder", "hollow", "prairie", "ridge", "slate",
	"timber", "vellum", "wharf",
}

func safeWordMappingPath(home string) string {
	return filepath.Join(dataDir(home), "board-safe-words.json")
}

func loadSafeWordMapping(home string) (map[string]string, error) {
	path := safeWordMappingPath(home)
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return m, nil
}

func saveSafeWordMapping(home string, m map[string]string) error {
	path := safeWordMappingPath(home)
	// This file is the board -> safe word table: writing it while the storage is
	// locked puts the real board names on disk in the clear, which defeats the
	// point of having safe words at all. It was found doing exactly that.
	if err := storageLockedErr(filepath.Dir(path)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// safeWordFor returns board's assigned safe word, assigning and persisting
// the next unused one from safeWordList if this board hasn't been archived
// before.
func safeWordFor(home, board string) (string, error) {
	mapping, err := loadSafeWordMapping(home)
	if err != nil {
		return "", err
	}
	if word, ok := mapping[board]; ok {
		return word, nil
	}

	used := make(map[string]bool, len(mapping))
	for _, w := range mapping {
		used[w] = true
	}
	var word string
	for _, w := range safeWordList {
		if !used[w] {
			word = w
			break
		}
	}
	if word == "" {
		return "", fmt.Errorf("safeWordList exhausted (%d boards mapped) -- add more words", len(mapping))
	}

	mapping[board] = word
	if err := saveSafeWordMapping(home, mapping); err != nil {
		return "", err
	}
	return word, nil
}
