package docsbottest

import (
	"strings"
	"unicode"
)

// similarity mirrors pg_trgm's similarity(): the share of distinct trigrams the
// two strings have in common. Each word (letters and digits, lower-cased) is
// padded with two spaces in front and one behind before cutting it into
// trigrams.
func similarity(a, b string) float64 {
	ta, tb := trigrams(a), trigrams(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	common := 0
	for t := range ta {
		if tb[t] {
			common++
		}
	}
	return float64(common) / float64(len(ta)+len(tb)-common)
}

// strictWordSimilarity mirrors pg_trgm's strict_word_similarity(): the best
// similarity of query to a word of text or to several in a row, so the rest of a
// long text does not count.
func strictWordSimilarity(query, text string) float64 {
	want, words := trigrams(query), wordTrigrams(text)
	best := 0.0
	for i := range words {
		run, common := map[string]bool{}, 0
		for _, word := range words[i:] {
			for _, t := range word {
				if !run[t] && want[t] {
					common++
				}
				run[t] = true
			}
			best = max(best, float64(common)/float64(len(want)+len(run)-common))
		}
	}
	return best
}

// trigrams is the set of padded word trigrams of s.
func trigrams(s string) map[string]bool {
	out := map[string]bool{}
	for _, word := range wordTrigrams(s) {
		for _, t := range word {
			out[t] = true
		}
	}
	return out
}

// wordTrigrams lists the padded trigrams of each word of s.
func wordTrigrams(s string) [][]string {
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := make([][]string, len(words))
	for i, w := range words {
		r := []rune("  " + w + " ")
		for j := 0; j+3 <= len(r); j++ {
			out[i] = append(out[i], string(r[j:j+3]))
		}
	}
	return out
}
