// TF-IDF vectorization and cosine similarity, ported from rewrite_youtube.py's
// use of sklearn's TfidfVectorizer/cosine_similarity. No external math
// library -- sparse (index, value) rows, matching content-ext's stdlib-only
// dependency footprint. Sparse (rather than dense []float64 per doc) matters
// in practice: rewriteGroup runs this over every sentence in a cluster
// (thousands, for a big cluster), and a dense row per sentence against a
// vocabulary of thousands of terms turns the O(n^2) similarity matrix into a
// multi-billion-op crawl. Real documents only ever touch a tiny fraction of
// the vocabulary, so sparse dot products (merge over sorted indices) keep
// this at the cost sklearn's sparse matrices pay, not dense NumPy's.
package main

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

var tokenRe = regexp.MustCompile(`[a-z0-9]+`)

// englishStopWordsList is sklearn.feature_extraction.text.ENGLISH_STOP_WORDS
// (318 words), pulled directly from the rewrite_youtube .venv's installed
// sklearn so the Go and Python TF-IDF vocabularies stay comparable on the
// same input.
const englishStopWordsList = `a about above across after afterwards again against all almost alone along already also although always am among amongst amoungst amount an and another any anyhow anyone anything anyway anywhere are around as at back be became because become becomes becoming been before beforehand behind being below beside besides between beyond bill both bottom but by call can cannot cant co con could couldnt cry de describe detail do done down due during each eg eight either eleven else elsewhere empty enough etc even ever every everyone everything everywhere except few fifteen fifty fill find fire first five for former formerly forty found four from front full further get give go had has hasnt have he hence her here hereafter hereby herein hereupon hers herself him himself his how however hundred i ie if in inc indeed interest into is it its itself keep last latter latterly least less ltd made many may me meanwhile might mill mine more moreover most mostly move much must my myself name namely neither never nevertheless next nine no nobody none noone nor not nothing now nowhere of off often on once one only onto or other others otherwise our ours ourselves out over own part per perhaps please put rather re same see seem seemed seeming seems serious several she should show side since sincere six sixty so some somehow someone something sometime sometimes somewhere still such system take ten than that the their them themselves then thence there thereafter thereby therefore therein thereupon these they thick thin third this those though three through throughout thru thus to together too top toward towards twelve twenty two un under until up upon us very via was we well were what whatever when whence whenever where whereafter whereas whereby wherein whereupon wherever whether which while whither who whoever whole whom whose why will with within without would yet you your yours yourself yourselves`

// englishStopWords matches scikit-learn's built-in "english" stop-word list
// (sklearn.feature_extraction.text.ENGLISH_STOP_WORDS), so the Go and
// Python TF-IDF vocabularies stay comparable on the same input.
var englishStopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(englishStopWordsList) {
		englishStopWords[w] = true
	}
}

func tokenize(text string) []string {
	toks := tokenRe.FindAllString(strings.ToLower(text), -1)
	out := toks[:0]
	for _, t := range toks {
		if !englishStopWords[t] && len(t) > 1 {
			out = append(out, t)
		}
	}
	return out
}

// SparseVector is one document's TF-IDF row: Index/Value are parallel
// slices holding only the nonzero entries, sorted by Index ascending.
type SparseVector struct {
	Index []int
	Value []float64
}

// TfidfResult mirrors what auto_cluster()/rewrite_group() need from
// sklearn's fit_transform(): the document-term matrix (L2-normalized
// TF-IDF rows, sparse) and the vocabulary in column order.
type TfidfResult struct {
	Rows  []SparseVector // one per doc, each L2-normalized, Index ascending
	Terms []string       // column order
}

// tfidfVectorize replicates TfidfVectorizer(stop_words="english", min_df=1)'s
// default settings: smooth IDF (ln((1+n)/(1+df))+1), sublinear_tf=False,
// L2-normalized rows.
func tfidfVectorize(docs []string) TfidfResult {
	docTokens := make([][]string, len(docs))
	df := map[string]int{}
	for i, d := range docs {
		toks := tokenize(d)
		docTokens[i] = toks
		seen := map[string]bool{}
		for _, t := range toks {
			if !seen[t] {
				seen[t] = true
				df[t]++
			}
		}
	}

	terms := make([]string, 0, len(df))
	for t := range df {
		terms = append(terms, t)
	}
	sort.Strings(terms) // deterministic column order, matching get_feature_names_out()'s alphabetical order

	col := make(map[string]int, len(terms))
	for i, t := range terms {
		col[t] = i
	}

	n := float64(len(docs))
	idf := make([]float64, len(terms))
	for t, i := range col {
		idf[i] = math.Log((1.0+n)/(1.0+float64(df[t]))) + 1.0
	}

	rows := make([]SparseVector, len(docs))
	for i, toks := range docTokens {
		tfByCol := map[int]int{}
		for _, t := range toks {
			tfByCol[col[t]]++
		}

		idxs := make([]int, 0, len(tfByCol))
		for j := range tfByCol {
			idxs = append(idxs, j)
		}
		sort.Ints(idxs)

		vals := make([]float64, len(idxs))
		var norm float64
		for k, j := range idxs {
			v := float64(tfByCol[j]) * idf[j]
			vals[k] = v
			norm += v * v
		}
		norm = math.Sqrt(norm)
		if norm > 0 {
			for k := range vals {
				vals[k] /= norm
			}
		}
		rows[i] = SparseVector{Index: idxs, Value: vals}
	}

	return TfidfResult{Rows: rows, Terms: terms}
}

// cosineSimilarity assumes L2-normalized inputs (tfidfVectorize's output
// already is), so similarity is just the dot product -- computed as a
// merge over the two rows' sorted, sparse indices.
func cosineSimilarity(a, b SparseVector) float64 {
	var s float64
	i, j := 0, 0
	for i < len(a.Index) && j < len(b.Index) {
		switch {
		case a.Index[i] < b.Index[j]:
			i++
		case a.Index[i] > b.Index[j]:
			j++
		default:
			s += a.Value[i] * b.Value[j]
			i++
			j++
		}
	}
	return s
}

func cosineSimilarityMatrix(rows []SparseVector) [][]float64 {
	n := len(rows)
	sim := make([][]float64, n)
	for i := range sim {
		sim[i] = make([]float64, n)
	}
	for i := 0; i < n; i++ {
		sim[i][i] = 1.0
		for j := i + 1; j < n; j++ {
			s := cosineSimilarity(rows[i], rows[j])
			sim[i][j] = s
			sim[j][i] = s
		}
	}
	return sim
}

// dense expands a sparse row into a full-length vector, sized to len(terms).
// Only used where a genuinely dense result is needed (cluster centroids),
// never in an O(n^2) loop.
func (v SparseVector) dense(width int) []float64 {
	out := make([]float64, width)
	for k, idx := range v.Index {
		out[idx] = v.Value[k]
	}
	return out
}
