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
)

// SearchQuery is one search of the user's saved documents, shared by the chat
// search and inline mode so both find and order the same way.
//
// A document matches when its title contains Text (case-insensitive, literally:
// LIKE wildcards in Text are plain characters), its category is one of Cats
// (with CatOther, also a slug outside KnownCategories, which reads as CatOther),
// or, with Fuzzy, the trigram similarity of title and Text is above
// FuzzyThreshold.
// Matches are ordered by rank: exact title, title prefix, title substring,
// category, fuzzy only; within a rank by similarity when Fuzzy, then newest
// first, then by id, so equal ranks keep a stable order across pages.
type SearchQuery struct {
	Text   string
	Cats   []Category
	Fuzzy  bool
	Limit  int
	Offset int
}

// newSearchQuery builds the search of a normalized, non-blank query.
func newSearchQuery(text string, limit, offset int) SearchQuery {
	return SearchQuery{
		Text:   text,
		Cats:   categoriesMatching(text),
		Fuzzy:  utf8.RuneCountInString(text) >= fuzzyMinRunes,
		Limit:  limit,
		Offset: offset,
	}
}

// categoryMinRunes is the shortest query matched against category labels: a
// single letter starts a word of almost every label.
const categoryMinRunes = 2

// categoriesMatching lists the categories, Inbox included, whose label, or a
// word of it, starts with query, ignoring case. Matching inside a word would
// turn short queries such as «ки» into half of the catalog.
func categoriesMatching(query string) []Category {
	if utf8.RuneCountInString(query) < categoryMinRunes {
		return nil
	}
	q := strings.ToLower(query)
	var out []Category
	for _, c := range KnownCategories() {
		if labelHasPrefix(strings.ToLower(c.Label()), q) {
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
