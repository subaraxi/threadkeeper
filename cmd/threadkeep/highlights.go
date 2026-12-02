package main

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

type postHighlight struct {
	Highlight bool
	Replies   int
	Score     float64
}

type threadHighlights struct {
	ByNo           map[uint64]postHighlight
	HighlightCount int
	TotalCount     int
}

const (
	highlightsMaxTextRankPosts = 200
	highlightsMinPostsToFilter = 6
)

// computeThreadHighlights scores every post in a thread completely offline
// using reply-tree engagement (>>id references), opening-post priority,
// post substance, and TF-IDF + TextRank centrality across post bodies.
func computeThreadHighlights(posts []Post) threadHighlights {
	res := threadHighlights{
		ByNo:       make(map[uint64]postHighlight, len(posts)),
		TotalCount: len(posts),
	}
	if len(posts) == 0 {
		return res
	}

	tree := buildTree(posts)
	if len(posts) < highlightsMinPostsToFilter {
		for _, p := range posts {
			res.ByNo[p.No] = postHighlight{
				Highlight: true,
				Replies:   tree.Replies[p.No],
				Score:     1,
			}
		}
		res.HighlightCount = len(posts)
		return res
	}

	// Prepare cleaned text per post (excluding quote tokens like >>12345 so
	// centrality measures topic substance rather than reply-ID overlap).
	cleanTexts := make([]string, len(posts))
	textLens := make([]int, len(posts))
	type trCandidate struct {
		postIdx int
		text    string
	}
	var trCandidates []trCandidate
	for i, p := range posts {
		cleaned := stripQuoteRefs(stripHTML(p.Com))
		cleanTexts[i] = cleaned
		textLens[i] = utf8.RuneCountInString(cleaned)
		if textLens[i] >= 20 {
			trCandidates = append(trCandidates, trCandidate{postIdx: i, text: cleaned})
		}
	}

	// Cap TextRank input to keep worst-case rendering fast on very long threads.
	if len(trCandidates) > highlightsMaxTextRankPosts {
		sort.SliceStable(trCandidates, func(i, j int) bool {
			pi := posts[trCandidates[i].postIdx]
			pj := posts[trCandidates[j].postIdx]
			ri, rj := tree.Replies[pi.No], tree.Replies[pj.No]
			if ri != rj {
				return ri > rj
			}
			return textLens[trCandidates[i].postIdx] > textLens[trCandidates[j].postIdx]
		})
		trCandidates = trCandidates[:highlightsMaxTextRankPosts]
	}

	trScoreByIdx := make(map[int]float64, len(trCandidates))
	if len(trCandidates) >= 2 {
		docs := make([]string, len(trCandidates))
		for i, c := range trCandidates {
			docs[i] = c.text
		}
		tf := tfidfVectorize(docs)
		sim := cosineSimilarityMatrix(tf.Rows)
		ranks := pagerank(sim, 0.85, 100, 1e-6)
		var maxRank float64
		for _, r := range ranks {
			if r > maxRank {
				maxRank = r
			}
		}
		if maxRank > 0 {
			for i, c := range trCandidates {
				trScoreByIdx[c.postIdx] = (ranks[i] / maxRank) * 3.0
			}
		}
	}

	type scoredPost struct {
		idx     int
		no      uint64
		replies int
		score   float64
	}
	scored := make([]scoredPost, 0, len(posts)-1)

	// OP is always highlighted.
	op := posts[0]
	res.ByNo[op.No] = postHighlight{
		Highlight: true,
		Replies:   tree.Replies[op.No],
		Score:     math.MaxFloat64,
	}
	res.HighlightCount = 1

	for i := 1; i < len(posts); i++ {
		p := posts[i]
		rep := tree.Replies[p.No]
		hasMedia := len(postMedia(p)) > 0
		nChars := textLens[i]

		var score float64
		if rep > 0 || hasMedia || nChars >= 8 {
			score += float64(rep) * 2.5
			score += trScoreByIdx[i]
			if nChars >= 140 {
				score += 0.6
			} else if nChars >= 40 {
				score += 0.25
			}
			if hasMedia {
				score += 0.3
			}
		}
		res.ByNo[p.No] = postHighlight{
			Highlight: false,
			Replies:   rep,
			Score:     score,
		}
		if score > 0 {
			scored = append(scored, scoredPost{idx: i, no: p.No, replies: rep, score: score})
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if scored[i].replies != scored[j].replies {
			return scored[i].replies > scored[j].replies
		}
		return scored[i].idx < scored[j].idx
	})

	budget := int(math.Round(float64(len(posts)) * 0.25))
	if budget < 4 {
		budget = 4
	}
	if budget > 25 {
		budget = 25
	}
	const hardCap = 35

	picked := 0
	for _, sp := range scored {
		if picked >= hardCap {
			break
		}
		if picked < budget || sp.replies >= 2 {
			h := res.ByNo[sp.no]
			h.Highlight = true
			res.ByNo[sp.no] = h
			picked++
			res.HighlightCount++
		}
	}

	return res
}

func stripQuoteRefs(s string) string {
	var out []string
	for _, field := range strings.Fields(s) {
		if strings.HasPrefix(field, ">>") {
			rest := strings.TrimPrefix(field, ">>")
			allDigits := len(rest) > 0
			for _, r := range rest {
				if r < '0' || r > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				continue
			}
		}
		out = append(out, field)
	}
	return strings.Join(out, " ")
}
