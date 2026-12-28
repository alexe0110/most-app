package docsbottest

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// Search follows docsbot.SearchQuery like the SQL: title substring (literal),
// category or trigram similarity to the title (Fuzzy) or its words (FuzzyWord);
// ordered by rank, similarity, newest first, then id.
func (r *FakeRepo) Search(_ context.Context, user docsbot.UserID, q docsbot.SearchQuery) ([]docsbot.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	type hit struct {
		doc  docsbot.Document
		rank int
		sim  float64
	}
	text := docsbot.FoldSearch(q.Text)
	var hits []hit
	for _, d := range r.recentFor(user) {
		title := docsbot.FoldSearch(d.Title)
		h := hit{doc: d}
		if q.Fuzzy {
			h.sim = similarity(title, text)
		}
		fuzzy := h.sim > docsbot.FuzzyThreshold ||
			q.FuzzyWord && strictWordSimilarity(text, title) > docsbot.FuzzyWordThreshold
		h.rank = searchRank(title, text, matchesCategory(d.Category, q.Cats), fuzzy)
		if h.rank != rankNone {
			hits = append(hits, h)
		}
	}
	// recentFor already orders newest first, then by id; a stable sort keeps it within equal rank and similarity.
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].rank != hits[j].rank {
			return hits[i].rank < hits[j].rank
		}
		return hits[i].sim > hits[j].sim
	})
	out := make([]docsbot.Document, len(hits))
	for i, h := range hits {
		out[i] = h.doc
	}
	return page(out, q.Limit, q.Offset), nil
}

// Search ranks, best first, like SearchDocuments.
const (
	rankExact = iota
	rankPrefix
	rankSubstring
	rankCategory
	rankFuzzy
	rankNone
)

// searchRank is the rank of a folded title for a folded text.
func searchRank(title, text string, category, fuzzy bool) int {
	switch {
	case title == text:
		return rankExact
	case strings.HasPrefix(title, text):
		return rankPrefix
	case strings.Contains(title, text):
		return rankSubstring
	case category:
		return rankCategory
	case fuzzy:
		return rankFuzzy
	}
	return rankNone
}

// matchesCategory reports whether cat is one of cats; a retired slug is CatOther.
func matchesCategory(cat docsbot.Category, cats []docsbot.Category) bool {
	return slices.Contains(cats, cat) || slices.Contains(cats, docsbot.CatOther) && !cat.Valid()
}

// recentFor lists the user's saved documents, newest first (ties by id), like the SQL.
func (r *FakeRepo) recentFor(user docsbot.UserID) []docsbot.Document {
	out := r.SavedFor(user)
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// page applies limit/offset like the SQL.
func page(docs []docsbot.Document, limit, offset int) []docsbot.Document {
	if offset >= len(docs) {
		return nil
	}
	docs = docs[offset:]
	if len(docs) > limit {
		docs = docs[:limit]
	}
	return docs
}

func (r *FakeRepo) RecentSaved(_ context.Context, user docsbot.UserID, limit int) ([]docsbot.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return page(r.recentFor(user), limit, 0), nil
}

func (r *FakeRepo) InlineEnabled(_ context.Context, user docsbot.UserID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.InlineErr != nil {
		return false, r.InlineErr
	}
	return r.InlineOn[user], nil
}

func (r *FakeRepo) SetInlineEnabled(_ context.Context, user docsbot.UserID, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.InlineOn == nil {
		r.InlineOn = map[docsbot.UserID]bool{}
	}
	r.InlineOn[user] = on
	return nil
}
