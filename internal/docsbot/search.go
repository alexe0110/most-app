package docsbot

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// fuzzyMinRunes is the shortest query matched by trigram similarity: one or
	// two letters make too few trigrams, so similarity only adds noise.
	fuzzyMinRunes = 3
	// FuzzyThreshold is the trigram similarity above which a title is a fuzzy
	// match. SearchDocuments (postgres) repeats it: SQL cannot read Go constants.
	FuzzyThreshold = 0.3
	// fuzzyWordMinLetters is the shortest query compared with single words of a
	// title: with fewer letters two in common are enough, «код» would find «Кот».
	// Digits do not count: 2025 is not a typo in 2026.
	fuzzyWordMinLetters = 4
	// FuzzyWordThreshold is the similarity to a word of the title, or to several in
	// a row, above which the title is a fuzzy match. It lies between the farthest
	// typo it finds, 4/12 («паспрот» – «Паспорт»), and the closest other word it
	// leaves out, 4/13 («выписка» – «Расписка»). Words with more in common
	// («справка» – «Справочник», 5/14) score like a typo, no threshold parts them;
	// such matches come last. TestSearch_typoInLongTitle holds the titles it was
	// chosen on; SearchDocuments repeats it.
	FuzzyWordThreshold = 0.32
)

// SearchQuery is one search of the user's saved documents, shared by the chat
// search and inline mode so both find and order the same way.
//
// Titles and Text are compared as FoldSearch makes them. A document matches when
// its title contains Text (literally: % and _ are plain characters), its category
// is one of Cats (with CatOther, also a slug outside KnownCategories, which reads
// as CatOther), or by trigram similarity: with Fuzzy, of title and Text above
// FuzzyThreshold; with FuzzyWord, of Text and the closest word of the title, or
// several in a row, above FuzzyWordThreshold, so that the rest of the title does
// not matter.
// Matches are ordered by rank: exact title, title prefix, title substring,
// category, fuzzy only; within a rank by similarity of title and Text when Fuzzy,
// then newest first, then by id, so equal ranks keep a stable order across pages.
type SearchQuery struct {
	Text      string
	Cats      []Category
	Fuzzy     bool
	FuzzyWord bool
	Limit     int
	Offset    int
}

// newSearchQuery builds the search of a normalized, non-blank query.
func newSearchQuery(text string, limit, offset int) SearchQuery {
	folded := FoldSearch(text)
	return SearchQuery{
		Text:      text,
		Cats:      categoriesMatching(folded),
		Fuzzy:     utf8.RuneCountInString(folded) >= fuzzyMinRunes,
		FuzzyWord: countLetters(folded) >= fuzzyWordMinLetters,
		Limit:     limit,
		Offset:    offset,
	}
}

// searchFolder composes the two Russian letters that have a decomposed form, as
// file names from a Mac do, and reads «ё» as «е».
var searchFolder = strings.NewReplacer("е\u0308", "е", "ё", "е", "и\u0306", "й")

// FoldSearch is the form in which search compares texts: lower case, «ё» as «е»,
// composed letters. SearchDocuments (postgres) does the same to titles and the
// query, there for the letters of every language.
func FoldSearch(s string) string { return searchFolder.Replace(strings.ToLower(s)) }

func countLetters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// categoryMinRunes is the shortest query matched against category labels: a
// single letter starts a word of almost every label.
const categoryMinRunes = 2

// categoriesMatching lists the categories, Inbox included, whose label, or a
// word of it, starts with query, a text folded by FoldSearch. Matching inside a
// word would turn short queries such as «ки» into half of the catalog.
func categoriesMatching(query string) []Category {
	if utf8.RuneCountInString(query) < categoryMinRunes {
		return nil
	}
	var out []Category
	for _, c := range KnownCategories() {
		if labelHasPrefix(FoldSearch(c.Label()), query) {
			out = append(out, c)
		}
	}
	return out
}

// labelHasPrefix reports whether the label or one of its words starts with q.
func labelHasPrefix(label, q string) bool {
	if strings.HasPrefix(label, q) {
		return true
	}
	words := strings.FieldsFunc(label, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, q) })
}
