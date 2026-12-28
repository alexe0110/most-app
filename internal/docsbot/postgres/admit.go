package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// Admit decides on a received file and stores it as pending in one short
// transaction. The owner lock comes first, so one user's parallel sends are
// checked and inserted one at a time while other users are not blocked; then
// the duplicate (askAgain, if it is pending), the counts and limits.Verdict, and
// the insert.
func (r *Documents) Admit(ctx context.Context, in docsbot.IncomingFile, limits docsbot.IntakeLimits) (docsbot.Admission, error) {
	uid, err := parseUUID(string(in.UserID))
	if err != nil {
		return docsbot.Admission{}, err
	}
	var adm docsbot.Admission
	err = inTx(ctx, r.pool, func(q *Queries, _ pgx.Tx) error {
		if err := lockOwner(ctx, q, uid); err != nil {
			return err
		}
		existing, found, err := documentByUniqueID(ctx, q, uid, in.FileUniqueID)
		if err != nil {
			return err
		}
		if found && existing.Status == docsbot.StatusPending {
			if existing, found, err = askAgain(ctx, q, uid, existing, in.MediaGroupID); err != nil {
				return err
			}
		}
		if found {
			adm = docsbot.Admission{Outcome: docsbot.AdmissionDuplicate, Doc: existing}
			return nil
		}
		st, err := q.UserIntakeStats(ctx, UserIntakeStatsParams{
			UserID: uid,
			Since:  pgtype.Timestamptz{Time: limits.RecentSince, Valid: true},
		})
		if err != nil {
			return fmt.Errorf("user intake stats: %w", err)
		}
		adm.Outcome = limits.Verdict(docsbot.IntakeStats{Pending: int(st.Pending), Recent: int(st.Recent), Total: int(st.Total)})
		if adm.Outcome != docsbot.AdmissionCreated {
			return nil
		}
		adm, err = insertPending(ctx, q, uid, in)
		return err
	})
	if err != nil {
		return docsbot.Admission{}, err
	}
	return adm, nil
}

// askAgain readies a pending document, sent again with the album group ("" for
// none), for another question about its category: the wait starts over, and the
// document joins that album. The album it leaves goes along: the picker of an album
// saves the album of its document, so whatever stayed behind could lose its picker.
// found is false when the purge, which takes no owner lock, has deleted the document.
func askAgain(ctx context.Context, q *Queries, uid pgtype.UUID, doc docsbot.Document, group string) (renewed docsbot.Document, found bool, err error) {
	id, err := parseUUID(string(doc.ID))
	if err != nil {
		return docsbot.Document{}, false, err
	}
	to := pgtype.Text{String: group, Valid: group != ""}
	if to.Valid && doc.MediaGroupID != "" && doc.MediaGroupID != group {
		err := q.MovePendingAlbum(ctx, MovePendingAlbumParams{
			UserID: uid, FromGroup: pgtype.Text{String: doc.MediaGroupID, Valid: true}, ToGroup: to,
		})
		if err != nil {
			return docsbot.Document{}, false, fmt.Errorf("move pending album: %w", err)
		}
	}
	row, err := q.RenewPending(ctx, RenewPendingParams{ID: id, UserID: uid, MediaGroupID: to})
	if errors.Is(err, pgx.ErrNoRows) {
		return docsbot.Document{}, false, nil
	}
	if err != nil {
		return docsbot.Document{}, false, fmt.Errorf("renew pending document: %w", err)
	}
	return toDocument(row), true, nil
}

// insertPending stores the file as a pending document. A conflict on the file
// key means a writer that does not take the owner lock (ReplaceContent) gave an
// existing document this file after Admit looked: the answer is that document,
// visible to the next statement once its transaction committed.
func insertPending(ctx context.Context, q *Queries, uid pgtype.UUID, in docsbot.IncomingFile) (docsbot.Admission, error) {
	row, err := q.InsertDocument(ctx, InsertDocumentParams{
		UserID:         uid,
		Status:         string(docsbot.StatusPending),
		Kind:           string(in.Kind),
		Category:       "",
		Title:          in.Title,
		TgFileID:       in.FileID,
		TgFileUniqueID: in.FileUniqueID,
		FileSize:       pgtype.Int8{Int64: in.FileSize, Valid: in.FileSize > 0},
		MimeType:       pgtype.Text{String: in.MIME, Valid: in.MIME != ""},
		MediaGroupID:   pgtype.Text{String: in.MediaGroupID, Valid: in.MediaGroupID != ""},
		PageCount:      int32(in.PageCount),
		ImageWidth:     int32(in.Width),
		ImageHeight:    int32(in.Height),
	})
	if err == nil {
		return docsbot.Admission{Outcome: docsbot.AdmissionCreated, Doc: toDocument(row)}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) { // on conflict do nothing returns no row
		return docsbot.Admission{}, fmt.Errorf("insert document: %w", err)
	}
	winner, found, err := documentByUniqueID(ctx, q, uid, in.FileUniqueID)
	if err != nil {
		return docsbot.Admission{}, err
	}
	if !found {
		return docsbot.Admission{}, errors.New("insert document: the conflicting document is gone")
	}
	return docsbot.Admission{Outcome: docsbot.AdmissionDuplicate, Doc: winner}, nil
}

// documentByUniqueID looks up the user's document for a Telegram file through q,
// in a transaction or not; found is false when there is none.
func documentByUniqueID(ctx context.Context, q *Queries, uid pgtype.UUID, uniqueID string) (docsbot.Document, bool, error) {
	row, err := q.GetDocumentByUniqueID(ctx, GetDocumentByUniqueIDParams{UserID: uid, TgFileUniqueID: uniqueID})
	if errors.Is(err, pgx.ErrNoRows) {
		return docsbot.Document{}, false, nil
	}
	if err != nil {
		return docsbot.Document{}, false, fmt.Errorf("get document by unique id: %w", err)
	}
	return toDocument(row), true, nil
}

// lockOwner takes the owner lock (LockUserActive) that admission and category
// saves share with data deletion and OAuth: always the users row before any of
// the user's documents. A missing or soft-deleted user is ErrNotFound, so
// nothing is stored for a user whose data is being deleted.
func lockOwner(ctx context.Context, q *Queries, uid pgtype.UUID) error {
	active, err := q.LockUserActive(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return fmt.Errorf("lock user: %w", docsbot.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("lock user: %w", err)
	}
	return nil
}
