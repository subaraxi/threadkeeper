// Extractive summarization, ported from rewrite_youtube.py's _split_sentences/
// _pagerank/rewrite_group. Real, cited algorithm (TextRank -- Mihalcea &
// Tarau, 2004) instead of prose generation: these are the transcripts' own
// sentences, picked and deduped, not paraphrased into new prose.
package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
)

const (
	dedupSimilarity  = 0.75 // cosine sim above which a sentence is a near-duplicate of an earlier one
	keepFraction     = 0.55 // fraction of deduped sentences to keep, by TextRank score
	minKeep          = 3
	maxKeepPerSource = 40
)

// sourcePair is one (source_title, transcript_text) entry, matching
// rewrite_group()'s `pairs` argument.
type sourcePair struct {
	Title string
	Text  string
}

// splitSentences replicates _split_sentences. Python's split pattern is
// (?<=[.!?])\s+ -- a lookbehind Go's RE2 engine can't express -- so this is
// a manual scan: cut right after a run of [.!?] is immediately followed by
// whitespace, consuming (and discarding) that whitespace run as the
// separator, exactly like re.split does.
func splitSentences(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}

	runes := []rune(text)
	var raw []string
	start := 0
	i := 0
	for i < len(runes) {
		c := runes[i]
		if c == '.' || c == '!' || c == '?' {
			j := i + 1
			if j < len(runes) && unicode.IsSpace(runes[j]) {
				raw = append(raw, string(runes[start:j]))
				for j < len(runes) && unicode.IsSpace(runes[j]) {
					j++
				}
				start = j
				i = j
				continue
			}
		}
		i++
	}
	if start < len(runes) {
		raw = append(raw, string(runes[start:]))
	}

	parts := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return []string{text}
	}
	return parts
}

// pagerank replicates _pagerank: textbook PageRank power iteration over a
// sentence-similarity graph. sim is a square non-negative similarity
// matrix; self-similarity (the diagonal) is ignored since a sentence
// linking to itself shouldn't inflate its own rank.
func pagerank(sim [][]float64, damping float64, maxIter int, tol float64) []float64 {
	n := len(sim)
	if n == 0 {
		return nil
	}

	graph := make([][]float64, n)
	rowSums := make([]float64, n)
	for i := 0; i < n; i++ {
		graph[i] = append([]float64(nil), sim[i]...)
		graph[i][i] = 0.0
		var s float64
		for _, v := range graph[i] {
			s += v
		}
		if s == 0 {
			s = 1.0 // isolated sentence: no outgoing weight to normalize
		}
		rowSums[i] = s
	}

	scores := make([]float64, n)
	for i := range scores {
		scores[i] = 1.0 / float64(n)
	}

	base := (1 - damping) / float64(n)
	for iter := 0; iter < maxIter; iter++ {
		newScores := make([]float64, n)
		for j := 0; j < n; j++ {
			var acc float64
			for i := 0; i < n; i++ {
				acc += graph[i][j] / rowSums[i] * scores[i]
			}
			newScores[j] = base + damping*acc
		}
		var diff float64
		for i := 0; i < n; i++ {
			diff += math.Abs(newScores[i] - scores[i])
		}
		scores = newScores
		if diff < tol {
			break
		}
	}
	return scores
}

// rewriteGroup replicates rewrite_group(): extractive summary of pairs into
// one page, organized under a "## <source>" heading per video. These are
// the transcripts' own sentences, deduped and ranked by TextRank centrality,
// not paraphrased.
func rewriteGroup(pairs []sourcePair) string {
	type labeledSentence struct {
		title    string
		sentence string
	}

	var labeled []labeledSentence
	for _, p := range pairs {
		for _, s := range splitSentences(p.Text) {
			labeled = append(labeled, labeledSentence{p.Title, s})
		}
	}
	if len(labeled) == 0 {
		return ""
	}

	texts := make([]string, len(labeled))
	for i, l := range labeled {
		texts[i] = l.sentence
	}
	tf := tfidfVectorize(texts)
	sim := cosineSimilarityMatrix(tf.Rows)

	// Dedup: multiple videos on the same topic from the same creator
	// repeat themselves often -- drop any sentence too similar to one
	// already kept, keeping the first (earliest source-order) occurrence.
	var kept []int
	for i := range texts {
		ok := true
		for _, j := range kept {
			if sim[i][j] >= dedupSimilarity {
				ok = false
				break
			}
		}
		if ok {
			kept = append(kept, i)
		}
	}

	keptSim := make([][]float64, len(kept))
	for a, i := range kept {
		row := make([]float64, len(kept))
		for b, j := range kept {
			row[b] = sim[i][j]
		}
		keptSim[a] = row
	}
	scores := pagerank(keptSim, 0.85, 100, 1e-6)

	target := pyRound(float64(len(kept)) * keepFraction)
	if target > len(kept) {
		target = len(kept)
	}
	if target < minKeep {
		target = minKeep
	}

	rankOrder := make([]int, len(kept))
	for i := range rankOrder {
		rankOrder[i] = i
	}
	sort.SliceStable(rankOrder, func(a, b int) bool {
		return scores[rankOrder[a]] > scores[rankOrder[b]]
	})
	sliceLen := target
	if sliceLen > len(rankOrder) {
		sliceLen = len(rankOrder)
	}

	chosen := make(map[int]bool, sliceLen)
	for _, i := range rankOrder[:sliceLen] {
		chosen[kept[i]] = true
	}

	// Output order: original per-source order (not rank order) within
	// each source, sources in their original playlist order -- rank
	// decided *which* sentences survive, not the order they read in.
	sections := map[string][]string{}
	for idx, l := range labeled {
		if !chosen[idx] {
			continue
		}
		if len(sections[l.title]) < maxKeepPerSource {
			sections[l.title] = append(sections[l.title], l.sentence)
		}
	}

	var blocks []string
	for _, p := range pairs { // preserve pairs' original order, not map order
		sentences := sections[p.Title]
		if len(sentences) == 0 {
			continue
		}
		blocks = append(blocks, fmt.Sprintf("## %s\n\n%s", p.Title, strings.Join(sentences, " ")))
	}
	return strings.Join(blocks, "\n\n")
}
