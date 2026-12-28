package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// Documents persists documents in Postgres. It implements the docsbot ports Repo,
// Syncs and Uploads, translating sqlc rows to and from domain types; Syncs and
// Uploads also queue their jobs through JobInserter inside the same transaction.
type Documents struct {
	pool  *pgxpool.Pool
	q     *Queries
	jobs  JobInserter
	locks *CloudLocks
}

var (
	_ docsbot.Repo    = (*Documents)(nil)
	_ docsbot.Syncs   = (*Documents)(nil)
	_ docsbot.Uploads = (*Documents)(nil)
)

// NewDocuments wires Documents around an existing pool; jobs enqueues the jobs
// that commit together with a document change.
func NewDocuments(pool *pgxpool.Pool, jobs JobInserter) *Documents {
	return &Documents{pool: pool, q: New(pool), jobs: jobs, locks: NewCloudLocks(pool)}
}

// CloudLocks returns the session coordinator shared by the storage adapters.
func (r *Documents) CloudLocks() *CloudLocks { return r.locks }

// DocumentByFileUniqueID returns the user's document for a Telegram file.
func (r *Documents) DocumentByFileUniqueID(ctx context.Context, user docsbot.UserID, uniqueID string) (docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return docsbot.Document{}, err
	}
	doc, found, err := documentByUniqueID(ctx, r.q, uid, uniqueID)
	if err != nil {
		return docsbot.Document{}, err
	}
	if !found {
		return docsbot.Document{}, docsbot.ErrNotFound
	}
	return doc, nil
}

// DocumentByID returns the user's document by id.
func (r *Documents) DocumentByID(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (docsbot.Document, error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return docsbot.Document{}, err
	}
	row, err := r.q.GetDocumentByID(ctx, GetDocumentByIDParams{ID: docID, UserID: uid})
	if err != nil {
		return docsbot.Document{}, notFoundOr(err, "get document by id")
	}
	return toDocument(row), nil
}

// PendingByMediaGroup lists the user's pending documents of one album, oldest first.
func (r *Documents) PendingByMediaGroup(ctx context.Context, user docsbot.UserID, group string) ([]docsbot.Document, error) {
	uid, err := parseUUID(string(user))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListPendingByMediaGroup(ctx, ListPendingByMediaGroupParams{
		UserID:       uid,
		MediaGroupID: pgtype.Text{String: group, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("list pending by media group: %w", err)
	}
	return toDocuments(rows), nil
}

// DeletePendingAlbumDocuments removes the offered originals that still await a category.
func (r *Documents) DeletePendingAlbumDocuments(ctx context.Context, user docsbot.UserID, group string, offered []docsbot.DocumentID) (int, error) {
	if group == "" || len(offered) == 0 {
		return 0, nil
	}
	uid, err := parseUUID(string(user))
	if err != nil {
		return 0, err
	}
	docIDs, err := documentUUIDs(offered)
	if err != nil {
		return 0, err
	}
	n, err := r.q.DeletePendingAlbumDocuments(ctx, DeletePendingAlbumDocumentsParams{
		UserID:       uid,
		MediaGroupID: pgtype.Text{String: group, Valid: true},
		DocumentIds:  docIDs,
	})
	if err != nil {
		return 0, fmt.Errorf("delete pending album documents: %w", err)
	}
	return int(n), nil
}

// NumberPendingAlbum retitles the listed documents of one album of the user, those
// still pending, "base (n)" and their extension, in the order of the list. It takes the
// owner lock, as Admit does, which may be moving the same documents to another album.
func (r *Documents) NumberPendingAlbum(ctx context.Context, user docsbot.UserID, group, base string, ordered []docsbot.AlbumPart) error {
	uid, err := parseUUID(string(user))
	if err != nil {
		return err
	}
	docIDs, extensions := make([]pgtype.UUID, len(ordered)), make([]string, len(ordered))
	for i, part := range ordered {
		if docIDs[i], err = parseUUID(string(part.ID)); err != nil {
			return err
		}
		extensions[i] = part.Ext
	}
	return inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := lockOwner(ctx, q, uid); err != nil {
			return err
		}
		err := q.NumberPendingAlbum(ctx, NumberPendingAlbumParams{
			UserID:       uid,
			MediaGroupID: pgtype.Text{String: group, Valid: true},
			Base:         base,
			DocumentIds:  docIDs,
			Extensions:   extensions,
		})
		if err != nil {
			return fmt.Errorf("number pending album: %w", err)
		}
		return nil
	})
}

// PurgeStalePending deletes pending documents created before olderThan, for all
// users, and returns how many were removed.
func (r *Documents) PurgeStalePending(ctx context.Context, olderThan time.Time) (int, error) {
	n, err := r.q.DeleteStalePending(ctx, pgtype.Timestamptz{Time: olderThan, Valid: true})
	if err != nil {
		return 0, fmt.Errorf("delete stale pending: %w", err)
	}
	return int(n), nil
}

// documentUUIDs parses a list of document ids, keeping their order.
func documentUUIDs(list []docsbot.DocumentID) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, len(list))
	for i, id := range list {
		var err error
		if out[i], err = parseUUID(string(id)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ids parses a (document, user) id pair in one step.
func ids(id docsbot.DocumentID, user docsbot.UserID) (docID, uid pgtype.UUID, err error) {
	if docID, err = parseUUID(string(id)); err != nil {
		return
	}
	uid, err = parseUUID(string(user))
	return
}

// uniqueViolation is the SQLSTATE of a unique constraint violation.
const uniqueViolation = "23505"

// isUniqueViolation reports whether err is a unique constraint violation.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}

// notFoundOr maps pgx.ErrNoRows to the domain ErrNotFound, else wraps with ctx.
func notFoundOr(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return docsbot.ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

func toDocument(d Document) docsbot.Document {
	var statusID docsbot.StatusMessageID
	if d.StatusMessageID.Valid {
		statusID = docsbot.StatusMessageID(d.StatusMessageID.String())
	}
	var account docsbot.AccountKey
	if d.RemoteID.Valid {
		// Without a copy the account is a leftover (see migration 0019).
		account = docsbot.AccountKey(d.BackupAccount.String)
	}
	return docsbot.Document{
		StatusMessageID: statusID,
		ID:              docsbot.DocumentID(d.ID.String()),
		UserID:          docsbot.UserID(d.UserID.String()),
		Status:          docsbot.Status(d.Status),
		Category:        docsbot.Category(d.Category),
		Title:           d.Title,
		Kind:            docsbot.Kind(d.Kind),
		TgFileID:        d.TgFileID,
		TgFileUniqueID:  d.TgFileUniqueID,
		RemoteID:        d.RemoteID.String,
		BackupProvider:  docsbot.Provider(d.BackupProvider.String),
		BackupAccount:   account,
		FileSize:        d.FileSize.Int64,
		PageCount:       int(d.PageCount.Int32),
		Width:           int(d.ImageWidth.Int32),
		Height:          int(d.ImageHeight.Int32),
		MIME:            d.MimeType.String,
		MediaGroupID:    d.MediaGroupID.String,
		BackupStatus:    docsbot.BackupStatus(d.BackupStatus),
		SyncStatus:      docsbot.SyncStatus(d.SyncStatus),
		SyncReason:      d.SyncReason.String,
		BackupReason:    docsbot.BackupReason(d.BackupReason.String),
		MetaVersion:     int(d.MetaVersion),
		ContentDirty:    d.ContentDirty,
		CreatedAt:       d.CreatedAt.Time,
		UpdatedAt:       d.UpdatedAt.Time,
	}
}

func toDocuments(rows []Document) []docsbot.Document {
	out := make([]docsbot.Document, 0, len(rows))
	for _, d := range rows {
		out = append(out, toDocument(d))
	}
	return out
}
