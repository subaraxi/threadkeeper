// Two jobs for the saved page that need to know whether a picture has text:
// copying out every picture saved without any (and taking it off the page), and
// moving a picture together with its text.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

func mediaStem(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path))
}

// stemOwners counts the files other than .md that share path's folder and stem.
// A text file with no owner beside it was left behind by a move.
func stemOwners(path string) int {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return 0
	}
	stem, n := filepath.Base(mediaStem(path)), 0
	for _, e := range entries {
		if !e.IsDir() && !strings.EqualFold(filepath.Ext(e.Name()), ".md") && mediaStem(e.Name()) == stem {
			n++
		}
	}
	return n
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// uniquePath's own suffix: "123-2.jpg" may be the moved form of "123.jpg".
var moveSuffixRe = regexp.MustCompile(`-\d+$`)

// picturesWithoutText returns the paths of saved pictures that have no text,
// and how many more look like that only because an earlier version of "move"
// left their text in another folder. Those are not in the list: they did have
// text, and leaving one out is a smaller mistake than copying it.
func picturesWithoutText(home string, items []reviewItem) (paths []string, leftBehind int) {
	orphans := map[string]bool{}
	filepath.Walk(mediaRoot(home), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && filepath.Ext(path) == ".md" && stemOwners(path) == 0 {
			orphans[filepath.Base(mediaStem(path))] = true
		}
		return nil
	})
	for _, it := range items {
		if it.MediaType != "image" || exists(mediaStem(it.Path)+".md") {
			continue
		}
		stem := filepath.Base(mediaStem(it.Path))
		if orphans[stem] || orphans[moveSuffixRe.ReplaceAllString(stem, "")] {
			leftBehind++
			continue
		}
		paths = append(paths, it.Path)
	}
	return paths, leftBehind
}

// noTextDir is a folder of its own, so a few hundred pictures do not land
// among the user's others and can be found, or thrown away, in one go.
func noTextDir(home string) string {
	return filepath.Join(xdgUserDir(home, "PICTURES", "Pictures"), "Saved without text")
}

// removedDir keeps the originals of pictures that were copied out. It is inside
// the storage but outside downloads/, so the page no longer lists them, and
// nothing is erased.
func removedDir(home string) string { return filepath.Join(dataDir(home), "removed") }

func removedPictures(home string) []string {
	var out []string
	filepath.Walk(removedDir(home), func(path string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() && filepath.Ext(path) != ".md" { // a text follows its picture
			out = append(out, path)
		}
		return nil
	})
	return out
}

// takeOffPage moves an original into removedDir, keeping its folder and its
// text, and returns where it went.
func takeOffPage(home, src string) (string, error) {
	rel, err := filepath.Rel(mediaRoot(home), filepath.Dir(src))
	if err != nil {
		return "", err
	}
	dest := filepath.Join(removedDir(home), rel)
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return "", err
	}
	return moveMedia(src, dest)
}

// pickedItems returns the files a request names, or an error if any of them is
// not a picture or video under root. All or nothing: a page that sends one
// wrong item is not to be trusted about the others.
func pickedItems(r *http.Request, root string) ([]string, error) {
	r.ParseForm()
	var out []string
	for _, id := range r.Form["item"] {
		path, err := decodeItemID(id)
		path = filepath.Clean(path)
		ext := strings.ToLower(filepath.Ext(path))
		if err != nil || !strings.HasPrefix(path, filepath.Clean(root)+string(filepath.Separator)) ||
			!(imageExts[ext] || videoExts[ext]) {
			return nil, fmt.Errorf("bad item")
		}
		if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not there any more; reload the page", filepath.Base(path))
		}
		out = append(out, path)
	}
	return out, nil
}

func handlePutBack(w http.ResponseWriter, r *http.Request, home string) {
	noTextMu.Lock()
	defer noTextMu.Unlock()

	if err := storageLockedErr(mediaRoot(home)); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	paths := removedPictures(home)
	if r.ParseForm(); len(r.Form["item"]) > 0 {
		var err error
		if paths, err = pickedItems(r, removedDir(home)); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	for _, path := range paths {
		rel, err := filepath.Rel(removedDir(home), filepath.Dir(path))
		if err == nil {
			dest := filepath.Join(mediaRoot(home), rel)
			if err = os.MkdirAll(dest, 0o755); err == nil {
				_, err = moveMedia(path, dest)
			}
		}
		if err != nil {
			http.Error(w, "not all pictures were put back: "+err.Error(), 500)
			return
		}
	}
	http.Redirect(w, r, reviewBackTo(r), http.StatusSeeOther)
}

// One at a time: two running together would each miss what the other is copying.
var noTextMu sync.Mutex

// handleCopyOut copies pictures out and takes them off the page: the ones
// selected there, or every one without text.
func handleCopyOut(w http.ResponseWriter, r *http.Request, home string, selected bool) {
	noTextMu.Lock()
	defer noTextMu.Unlock()

	if err := storageLockedErr(mediaRoot(home)); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	var paths []string
	if selected {
		var err error
		if paths, err = pickedItems(r, mediaRoot(home)); err == nil && len(paths) == 0 {
			err = fmt.Errorf("nothing selected")
		}
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	} else {
		items, err := mediaItems(home)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		paths, _ = picturesWithoutText(home, items)
	}
	dir := noTextDir(home)
	if err := storageLockedErr(dir); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	var res struct {
		Copied  int      `json:"copied"`
		Already int      `json:"already"`
		Failed  int      `json:"failed"`
		Error   string   `json:"error,omitempty"` // the first failure, as an example
		Gone    []string `json:"gone"`            // item ids no longer on the page
		Kept    []string `json:"kept"`            // the same ones where they are now, for undo
		Folder  string   `json:"folder"`
	}
	res.Folder = dir
	for _, src := range paths {
		copied, err := copyOnce(dir, src)
		kept := ""
		if err == nil {
			kept, err = takeOffPage(home, src)
		}
		switch {
		case err != nil:
			// One bad file must not cost the rest of them.
			if res.Failed++; res.Error == "" {
				res.Error = err.Error()
			}
			continue
		case copied:
			res.Copied++
		default:
			res.Already++
		}
		res.Gone = append(res.Gone, encodeItemID(src))
		res.Kept = append(res.Kept, encodeItemID(kept))
	}
	if r.FormValue("ajax") == "" {
		http.Redirect(w, r, reviewBackTo(r), http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(res)
}

// copyOnce copies src into dir unless the same picture is already there under
// its name or one of the numbered forms of it. No error means an identical copy
// is in dir: a new one is read back and compared, because the original leaves
// the page on the strength of it.
func copyOnce(dir, src string) (copied bool, err error) {
	first := filepath.Join(dir, filepath.Base(src))
	free := uniqueDownloadPath(first)
	if free == "" {
		return false, fmt.Errorf("there are already thousands of copies of %s there", filepath.Base(src))
	}
	ext := filepath.Ext(first)
	for n, p := 2, first; p != free; n++ {
		same, err := sameContents(src, p)
		if err != nil {
			return false, err
		}
		if same {
			return false, nil
		}
		p = fmt.Sprintf("%s(%d)%s", mediaStem(first), n, ext)
	}
	if err := copyFileTo(src, free); err != nil {
		return false, err
	}
	same, err := sameContents(src, free)
	if err == nil && !same {
		err = fmt.Errorf("the copy of %s is not the same as the original", filepath.Base(src))
	}
	return true, err
}

func sameContents(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	sa, err := fa.Stat()
	if err != nil {
		return false, err
	}
	sb, err := fb.Stat()
	if err != nil {
		return false, err
	}
	if !sb.Mode().IsRegular() || sa.Size() != sb.Size() {
		return false, nil
	}
	ba, bb := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, errA := io.ReadFull(fa, ba)
		nb, errB := io.ReadFull(fb, bb)
		if !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if errA == io.EOF || errA == io.ErrUnexpectedEOF {
			return true, nil
		}
		if errA != nil {
			return false, errA
		}
		if errB != nil {
			return false, errB
		}
	}
}

// noTextPanel is a <details>, so pressing it shows what would happen and where
// before the second button does it.
func noTextPanel(home, back string, count, leftBehind int) string {
	removed := len(removedPictures(home))
	if count == 0 && leftBehind == 0 && removed == 0 {
		return ""
	}
	left := ""
	if leftBehind > 0 {
		left = fmt.Sprintf(`<p>Left out: %d more. They had text, but an older "move" left it in another folder.</p>`, leftBehind)
	}
	hidden := ""
	if removed == 0 {
		hidden = " hidden"
	}
	return fmt.Sprintf(`<details class="bulk" id="bulk"><summary>Download pictures without text (<span id="notext-count">%d</span>)</summary>
<p>1. Copies them, from every folder, to <code>%s</code></p>
<p>2. Takes them off this page. The originals are not erased. They are kept in <code>%s</code></p>
<p>The copies are normal files, not encrypted. Videos are not included. A picture that could not be copied stays here.</p>%s
<form method="post" action="/download?set=notext" id="bulkform">
<input type="hidden" name="back" value="%s">
<button type="submit">Copy now</button> <span id="bulk-result" role="status"></span></form>
<form method="post" action="/download?set=putback" id="putback"%s>
<input type="hidden" name="back" value="%s">
<p>Taken off this page: <span id="removed-count">%d</span> <button type="submit">Put them back</button></p></form></details>`,
		count, html.EscapeString(noTextDir(home)), html.EscapeString(removedDir(home)), left, back, hidden, back, removed)
}

// moveMedia moves one saved picture or video into dest, and its text with it.
// It returns where the file went.
func moveMedia(path, dest string) (string, error) {
	src := mediaStem(path) + ".md"
	hasText := exists(src)
	ext := filepath.Ext(path)
	stem := filepath.Join(dest, filepath.Base(mediaStem(path)))
	target := stem + ext
	// A name is free when nothing there would be replaced, and when the picture
	// would not end up beside words that belong to another one. Text with no
	// owner is the exception: it was left there by an earlier move, and a
	// picture without text coming back to it is the two meeting again.
	for n := 2; exists(target) ||
		(exists(mediaStem(target)+".md") && (hasText || stemOwners(target) > 0)); n++ {
		target = fmt.Sprintf("%s-%d%s", stem, n, ext)
	}
	if !hasText {
		return target, os.Rename(path, target)
	}
	text := mediaStem(target) + ".md"
	if stemOwners(path) > 1 { // another file here uses the same text
		if err := copyFileTo(src, text); err != nil {
			return "", err
		}
		if err := os.Rename(path, target); err != nil {
			os.Remove(text)
			return "", err
		}
		return target, nil
	}
	if err := os.Rename(src, text); err != nil {
		return "", err
	}
	if err := os.Rename(path, target); err != nil {
		os.Rename(text, src) // keep them together where they were
		return "", err
	}
	return target, nil
}
