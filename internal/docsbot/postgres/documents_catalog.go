package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// This file holds the read side of Documents: counts, listings and search.

// CountSaved counts the user's saved documents.
func (r *Documents) CountSaved(ctx context.Context, user docsbot.UserID) (int, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountSavedDocuments(ctx, uid)
	if err != nil {
		return 0, fmt.Errorf("count saved documents: %w", err)
	}
	return int(n), nil
}

// CountNotBackedUp counts saved documents not yet in the cloud.
func (r *Documents) CountNotBackedUp(ctx context.Context, user docsbot.UserID) (int, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountDocumentsNotBackedUp(ctx, uid)
	if err != nil {
		return 0, fmt.Errorf("count documents not backed up: %w", err)
	}
	return int(n), nil
}

// CategoryCounts returns per-category saved-document counts.
func (r *Documents) CategoryCounts(ctx context.Context, user docsbot.UserID) ([]docsbot.CategoryCount, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.DocumentCategoryCounts(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("category counts: %w", err)
	}
	out := make([]docsbot.CategoryCount, 0, len(rows))
	for _, row := range rows {
		out = append(out, docsbot.CategoryCount{Category: docsbot.Category(row.Category), Count: int(row.N)})
	}
	return out, nil
}

// ListByCategory returns one page of a category's saved documents, newest first.
func (r *Documents) ListByCategory(ctx context.Context, user docsbot.UserID, cat docsbot.Category, limit, offset int) ([]docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListDocumentsByCategory(ctx, ListDocumentsByCategoryParams{
		UserID:   uid,
		Category: string(cat),
		Known:    knownCategories(),
		Lim:      int32(limit),
		Off:      int32(offset),
	})
	if err != nil {
		return nil, fmt.Errorf("list documents by category: %w", err)
	}
	return toDocuments(rows), nil
}

// knownCategories are the registered category slugs, Inbox included; "other"
// also collects the rows whose slug is not among them.
func knownCategories() []string {
	known := docsbot.KnownCategories()
	out := make([]string, len(known))
	for i, c := range known {
		out[i] = string(c)
	}
	return out
}

// likeEscaper escapes the LIKE metacharacters so user input matches literally;
// the query's ILIKE uses the default backslash escape.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Search finds one page of saved documents matching q, best match first.
func (r *Documents) Search(ctx context.Context, user docsbot.UserID, q docsbot.SearchQuery) ([]docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	cats := make([]string, len(q.Cats))
	for i, c := range q.Cats {
		cats[i] = string(c)
	}
	rows, err := r.q.SearchDocuments(ctx, SearchDocumentsParams{
		UserID:  uid,
		Pattern: pgtype.Text{String: likeEscaper.Replace(q.Text), Valid: true},
		Query:   q.Text,
		Cats:    cats,
		Known:   knownCategories(),
		Fuzzy:   q.Fuzzy,
		Lim:     int32(q.Limit),
		Off:     int32(q.Offset),
	})
	if err != nil {
		return nil, fmt.Errorf("search documents: %w", err)
	}
	return toDocuments(rows), nil
}

// RecentSaved lists up to limit of the user's saved documents, newest first.
func (r *Documents) RecentSaved(ctx context.Context, user docsbot.UserID, limit int) ([]docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.RecentSavedDocuments(ctx, RecentSavedDocumentsParams{UserID: uid, Lim: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("recent saved documents: %w", err)
	}
	return toDocuments(rows), nil
}
