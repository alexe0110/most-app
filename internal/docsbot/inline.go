package docsbot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const (
	// inlinePageSize is how many documents one inline answer carries.
	inlinePageSize = 20
	// inlineRecentLimit is how many recent documents a blank inline query shows.
	inlineRecentLimit = 5
)

// InlineState tells the channel adapter how to present an inline answer.
type InlineState int

// Inline answer states.
const (
	// InlineOK: the answer is the document list; Docs may be empty when nothing matched.
	InlineOK InlineState = iota
	// InlineUnknown: the sender never started the bot.
	InlineUnknown
	// InlineDisabled: the user turned inline mode off in /settings.
	InlineDisabled
	// InlineEmpty: the user has no saved documents at all.
	InlineEmpty
)

// InlineResult is the answer to an inline query. NextOffset is the offset of the
// next page, empty on the last one.
type InlineResult struct {
	State      InlineState
	Docs       []Document
	NextOffset string
}

// Inline answers an inline query: the user's own saved documents, the few most
// recent ones for a blank query, otherwise the SearchQuery matches page by page.
// An empty user is a sender who never started the bot; nothing is read for them.
func (s *Service) Inline(ctx context.Context, user UserID, query, offset string) (InlineResult, error) {
	if user == "" {
		return InlineResult{State: InlineUnknown}, nil
	}
	enabled, err := s.repo.InlineEnabled(ctx, user)
	if err != nil {
		return InlineResult{}, fmt.Errorf("inline enabled: %w", err)
	}
	if !enabled {
		return InlineResult{State: InlineDisabled}, nil
	}

	res, first, err := s.inlineDocs(ctx, user, normalizeQuery(query), offset)
	if err != nil {
		return InlineResult{}, fmt.Errorf("inline documents: %w", err)
	}
	if len(res.Docs) == 0 && first {
		total, err := s.repo.CountSaved(ctx, user)
		if err != nil {
			return InlineResult{}, fmt.Errorf("count saved: %w", err)
		}
		if total == 0 {
			res.State = InlineEmpty
		}
	}
	return res, nil
}

// inlineDocs reads the documents of one answer; first reports the first page.
// A blank query gets a handful of the newest documents and no next page, so
// just typing @bot in a chat shows little. Otherwise it is one page of the
// SearchQuery matches; an offset issued for another query, or not by us, starts
// from the top.
func (s *Service) inlineDocs(ctx context.Context, user UserID, query, offset string) (res InlineResult, first bool, err error) {
	res.State = InlineOK
	if query == "" {
		res.Docs, err = s.repo.RecentSaved(ctx, user, inlineRecentLimit)
		return res, true, err
	}
	off := parseInlineOffset(offset, query)
	docs, err := s.repo.Search(ctx, user, newSearchQuery(query, inlinePageSize+1, off))
	if err != nil {
		return InlineResult{}, false, err
	}
	res.Docs = docs
	if len(docs) > inlinePageSize {
		res.Docs = docs[:inlinePageSize]
		res.NextOffset = inlineOffset(off+inlinePageSize, query)
	}
	return res, off == 0, nil
}

// SetInlineEnabled turns inline mode on or off for the user.
func (s *Service) SetInlineEnabled(ctx context.Context, user UserID, on bool) error {
	if err := s.repo.SetInlineEnabled(ctx, user, on); err != nil {
		return fmt.Errorf("set inline enabled: %w", err)
	}
	return nil
}

// inlineOffset is the opaque offset of the page starting at n: the position and
// a short fingerprint of the query it belongs to. Telegram sends it back as is.
func inlineOffset(n int, query string) string {
	return strconv.Itoa(n) + "." + queryFingerprint(query)
}

// parseInlineOffset reads an offset issued by inlineOffset for query: a
// non-negative position capped at MaxDocumentsPerUser. An offset of another
// query or anything else starts from the top.
func parseInlineOffset(offset, query string) int {
	pos, fp, ok := strings.Cut(offset, ".")
	if !ok || fp != queryFingerprint(query) {
		return 0
	}
	n, err := strconv.Atoi(pos)
	if err != nil || n < 0 {
		return 0
	}
	return min(n, MaxDocumentsPerUser)
}

// queryFingerprint tells queries apart in an offset: 8 hex digits of the
// SHA-256 of the lower-cased query, as matching ignores case.
func queryFingerprint(query string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(query)))
	return hex.EncodeToString(sum[:4])
}
