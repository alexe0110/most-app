package docsbottest

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// Search follows docsbot.SearchQuery like the SQL: title substring (literal),
// category or, with Fuzzy, trigram similarity; ordered by rank, similarity,
// newest first, then id.
func (r *FakeRepo) Search(_ context.Context, user docsbot.UserID, q docsbot.SearchQuery) ([]docsbot.Document, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	type hit struct {
		doc  docsbot.Document
		rank int
		sim  float64
	}
	var hits []hit
	for _, d := range r.recentFor(user) {
		h := hit{doc: d, rank: searchRank(d, q)}
		if q.Fuzzy {
			h.sim = similarity(d.Title, q.Text)
		}
		if h.rank == rankNone {
			continue
		}
		if h.rank == rankFuzzy && h.sim <= docsbot.FuzzyThreshold {
			continue
		}
		hits = append(hits, h)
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

// searchRank is d's rank for q; rankFuzzy only says no other rule matched.
func searchRank(d docsbot.Document, q docsbot.SearchQuery) int {
	title, text := strings.ToLower(d.Title), strings.ToLower(q.Text)
	switch {
	case title == text:
		return rankExact
	case strings.HasPrefix(title, text):
		return rankPrefix
	case strings.Contains(title, text):
		return rankSubstring
	case slices.Contains(q.Cats, d.Category), slices.Contains(q.Cats, docsbot.CatOther) && !d.Category.Valid():
		return rankCategory
	case q.Fuzzy:
		return rankFuzzy
	}
	return rankNone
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
