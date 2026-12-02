// Agglomerative clustering + cluster naming, ported from rewrite_youtube.py's
// _cluster_labels/_cluster_name/auto_cluster. No sklearn available in Go, so
// average-linkage hierarchical clustering is implemented directly (Lance-
// Williams update for average linkage, O(n^3) worst case -- fine at
// playlist scale, tens to low hundreds of videos).
package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	minClusters = 2  // collapses toward 1 -- no real reason to split further
	maxClusters = 12 // matches the old prompt's upper bound
)

// thresholdSweep are cosine-distance thresholds to try. 0 = identical,
// 2 = maximally dissimilar; this range spans "near-duplicate" through
// "barely related."
var thresholdSweep = []float64{0.6, 0.7, 0.8, 0.9, 1.0, 1.1, 1.2, 1.3, 1.4}

// Group mirrors rewrite_youtube.py's auto_cluster() return shape.
type Group struct {
	Slug   string
	Title  string
	Videos []string
}

// pyRound replicates Python 3's round(): round-half-to-even, unlike
// math.Round's round-half-away-from-zero. Matters for the cluster-count
// target (round(n**0.5)) and the sentence-keep target (round(len*0.55)),
// where the two conventions can silently disagree at exact .5 boundaries.
func pyRound(x float64) int {
	floor := math.Floor(x)
	diff := x - floor
	switch {
	case diff < 0.5:
		return int(floor)
	case diff > 0.5:
		return int(floor) + 1
	default:
		if int64(floor)%2 == 0 {
			return int(floor)
		}
		return int(floor) + 1
	}
}

// agglomerativeCluster performs average-linkage hierarchical clustering
// over cosine distance (1 - cosine similarity), merging the closest pair
// of clusters at each step until the minimum inter-cluster distance
// exceeds threshold. Ports sklearn's AgglomerativeClustering(n_clusters=nil,
// distance_threshold=threshold, metric="cosine", linkage="average").
func agglomerativeCluster(rows []SparseVector, threshold float64) []int {
	n := len(rows)
	labels := make([]int, n)
	if n <= 1 {
		return labels
	}

	sim := cosineSimilarityMatrix(rows)

	members := make(map[int][]int, n)
	dist := make(map[int]map[int]float64, n)
	for i := 0; i < n; i++ {
		members[i] = []int{i}
		dist[i] = make(map[int]float64, n)
	}
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			if i != j {
				dist[i][j] = 1.0 - sim[i][j]
			}
		}
	}

	active := make([]int, n)
	for i := range active {
		active[i] = i
	}
	nextID := n

	for len(active) > 1 {
		bestA, bestB := -1, -1
		bestDist := math.Inf(1)
		for a := 0; a < len(active); a++ {
			for b := a + 1; b < len(active); b++ {
				i, j := active[a], active[b]
				if dd := dist[i][j]; dd < bestDist {
					bestDist, bestA, bestB = dd, a, b
				}
			}
		}
		if bestDist > threshold {
			break
		}

		i, j := active[bestA], active[bestB]
		nA, nB := float64(len(members[i])), float64(len(members[j]))

		newID := nextID
		nextID++
		merged := make([]int, 0, len(members[i])+len(members[j]))
		merged = append(merged, members[i]...)
		merged = append(merged, members[j]...)
		members[newID] = merged

		newDist := make(map[int]float64, len(active))
		for _, k := range active {
			if k == i || k == j {
				continue
			}
			avg := (nA*dist[i][k] + nB*dist[j][k]) / (nA + nB)
			newDist[k] = avg
			dist[k][newID] = avg
		}
		dist[newID] = newDist

		delete(members, i)
		delete(members, j)
		delete(dist, i)
		delete(dist, j)
		for _, k := range active {
			delete(dist[k], i)
			delete(dist[k], j)
		}

		newActive := make([]int, 0, len(active)-1)
		for _, id := range active {
			if id != i && id != j {
				newActive = append(newActive, id)
			}
		}
		newActive = append(newActive, newID)
		active = newActive
	}

	for label, id := range active {
		for _, idx := range members[id] {
			labels[idx] = label
		}
	}
	return labels
}

func countDistinct(labels []int) int {
	seen := map[int]bool{}
	for _, l := range labels {
		seen[l] = true
	}
	return len(seen)
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// clusterLabels replicates _cluster_labels: TF-IDF vectorize docTexts (the
// transcripts, not titles -- titles alone share almost no vocabulary even
// for videos on the same topic), then agglomeratively cluster by cosine
// distance, sweeping thresholds to land closest to a target cluster count
// of roughly sqrt(n) (clamped to [minClusters, maxClusters, n]).
func clusterLabels(docTexts []string) ([]int, TfidfResult) {
	tf := tfidfVectorize(docTexts)
	n := len(docTexts)
	if n <= minClusters {
		return make([]int, n), tf
	}

	target := pyRound(math.Sqrt(float64(n)))
	if n < target {
		target = n
	}
	if maxClusters < target {
		target = maxClusters
	}
	if target < minClusters {
		target = minClusters
	}

	var bestLabels []int
	bestGap := -1
	for _, threshold := range thresholdSweep {
		labels := agglomerativeCluster(tf.Rows, threshold)
		count := countDistinct(labels)
		gap := absInt(count - target)
		if bestGap == -1 || gap < bestGap {
			bestGap, bestLabels = gap, labels
		}
		if gap == 0 {
			break
		}
	}
	return bestLabels, tf
}

var nonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// clusterName replicates _cluster_name: slug + human title derived from
// the cluster's top TF-IDF terms by mean weight -- honestly derived from
// what the videos actually say, not an LLM-invented title.
func clusterName(memberIdx []int, tf TfidfResult, topN int) (slug, title string) {
	nTerms := len(tf.Terms)
	centroid := make([]float64, nTerms)
	for _, idx := range memberIdx {
		row := tf.Rows[idx]
		for k, j := range row.Index {
			centroid[j] += row.Value[k]
		}
	}
	for j := range centroid {
		centroid[j] /= float64(len(memberIdx))
	}

	order := make([]int, nTerms)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return centroid[order[a]] > centroid[order[b]]
	})
	if topN > len(order) {
		topN = len(order)
	}
	top := make([]string, 0, topN)
	for _, idx := range order[:topN] {
		top = append(top, tf.Terms[idx])
	}

	var titleWords []string
	for _, w := range top {
		if w != "" {
			titleWords = append(titleWords, capitalize(w))
		}
	}
	title = strings.Join(titleWords, " ")

	slugSrc := strings.ToLower(strings.Join(top, " "))
	slug = strings.Trim(nonAlnumRe.ReplaceAllString(slugSrc, "-"), "-")

	if slug == "" {
		slug = "misc"
	}
	if title == "" {
		title = "Misc"
	}
	return slug, title
}

// autoCluster replicates auto_cluster(): groups videos into thematic
// clusters using their transcript text. transcripts must be the same
// length/order as titles.
func autoCluster(titles, transcripts []string) []Group {
	labels, tf := clusterLabels(transcripts)

	distinctLabels := make([]int, 0)
	seen := map[int]bool{}
	for _, l := range labels {
		if !seen[l] {
			seen[l] = true
			distinctLabels = append(distinctLabels, l)
		}
	}
	sort.Ints(distinctLabels)

	var groups []Group
	existing := map[string]bool{}
	for _, lab := range distinctLabels {
		var memberIdx []int
		for i, l := range labels {
			if l == lab {
				memberIdx = append(memberIdx, i)
			}
		}
		slug, title := clusterName(memberIdx, tf, 3)

		// Two clusters landing on the same top-terms slug (rare, but
		// possible with a small/overlapping vocabulary) would silently
		// collide and overwrite one page with another -- disambiguate.
		baseSlug := slug
		n := 2
		for existing[slug] {
			slug = fmt.Sprintf("%s-%d", baseSlug, n)
			n++
		}
		existing[slug] = true

		videos := make([]string, len(memberIdx))
		for i, idx := range memberIdx {
			videos[i] = titles[idx]
		}
		groups = append(groups, Group{Slug: slug, Title: title, Videos: videos})
	}
	return groups
}
