package postgres

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// This file holds the upload retries and transfers of Documents: each claims
// documents and queues their uploads in one transaction, so a claimed document
// never waits for the sweeper to get its job.

// RetryUpload takes a failed document (or a backed-up one whose remote file is
// missing) and queues its upload in the same transaction. It reports
// false, changing nothing, for any other state or a foreign document. A set card
// becomes the document's status message, see trackOnCard.
func (r *Documents) RetryUpload(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, card docsbot.CardMessage) (queued bool, err error) {
	docID, uid, err := ids(id, user)
	if err != nil {
		return false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockOwner(ctx, q, uid); err != nil {
			return err
		}
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		n, err := q.ClaimFailedForRetry(ctx, ClaimFailedForRetryParams{ID: docID, UserID: uid, Cloud: claimCloud(ctx)})
		if err != nil {
			return fmt.Errorf("claim failed for retry: %w", err)
		}
		if n == 0 {
			return nil
		}
		queued = true
		if card != (docsbot.CardMessage{}) {
			if err := trackOnCard(ctx, q, uid, docID, card); err != nil {
				return err
			}
		}
		err = r.insertBoundUpload(ctx, q, tx, user, id, uid)
		return err
	})
	return queued && err == nil, err
}

// trackOnCard opens a single status message on card and moves the document to it,
// unless its present status message still has another upload running.
func trackOnCard(ctx context.Context, q *Queries, uid, docID pgtype.UUID, card docsbot.CardMessage) error {
	doc, err := q.GetDocumentByID(ctx, GetDocumentByIDParams{ID: docID, UserID: uid})
	if err != nil {
		return fmt.Errorf("read retried document: %w", err)
	}
	if doc.StatusMessageID.Valid {
		rows, err := q.ListDocumentsByStatusMessage(ctx, ListDocumentsByStatusMessageParams{StatusMessageID: doc.StatusMessageID, UserID: uid})
		if err != nil {
			return fmt.Errorf("list status documents: %w", err)
		}
		if docsbot.UploadsRunning(toDocuments(rows), docsbot.DocumentID(docID.String())) {
			return nil
		}
	}
	sm, err := q.InsertStatusMessage(ctx, InsertStatusMessageParams{
		UserID: uid, ChatID: card.ChatID, MessageID: int64(card.MessageID), Kind: string(docsbot.StatusSingle),
	})
	if err != nil {
		return fmt.Errorf("insert status message: %w", err)
	}
	if err := q.AttachDocumentToStatus(ctx, AttachDocumentToStatusParams{ID: docID, UserID: uid, StatusMessageID: sm.ID}); err != nil {
		return fmt.Errorf("attach document to status: %w", err)
	}
	return nil
}

// StartGroupedUpload claims the documents g.Claim picks, opens a transfer status
// message on g's Telegram message, attaches them and queues their uploads, oldest
// first, in one transaction. ok is false when nothing was claimed; the
// transaction then wrote nothing.
func (r *Documents) StartGroupedUpload(ctx context.Context, g docsbot.GroupedUpload) (id docsbot.StatusMessageID, ok bool, err error) {
	uid, err := parseUUID(string(g.User))
	if err != nil {
		return "", false, err
	}
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockOwner(ctx, q, uid); err != nil {
			return err
		}
		if err := lockCloudBinding(ctx, q, uid, true); err != nil {
			return err
		}
		claimed, err := claimGrouped(ctx, q, uid, g.Claim)
		if err != nil || len(claimed) == 0 {
			return err
		}
		sm, err := q.InsertStatusMessage(ctx, InsertStatusMessageParams{
			UserID: uid, ChatID: g.ChatID, MessageID: int64(g.MessageID), Kind: string(docsbot.StatusTransfer),
		})
		if err != nil {
			return fmt.Errorf("insert status message: %w", err)
		}
		for _, c := range claimed {
			if err := q.AttachDocumentToStatus(ctx, AttachDocumentToStatusParams{ID: c.id, UserID: uid, StatusMessageID: sm.ID}); err != nil {
				return fmt.Errorf("attach document to status: %w", err)
			}
			if err := r.insertBoundUpload(ctx, q, tx, g.User, docsbot.DocumentID(c.id.String()), uid); err != nil {
				return err
			}
		}
		id, ok = docsbot.StatusMessageID(sm.ID.String()), true
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return id, ok, nil
}

// claimCloud is the active cloud of the connection the claim was checked under, ""
// when it is not known.
func claimCloud(ctx context.Context) string {
	b, _ := docsbot.ExpectedBinding(ctx)
	return string(b.Cloud())
}

// claimGrouped takes the user's documents that claim picks and returns them
// oldest first.
func claimGrouped(ctx context.Context, q *Queries, uid pgtype.UUID, claim docsbot.GroupedClaim) ([]claimedID, error) {
	var out []claimedID
	switch claim {
	case docsbot.ClaimNotBackedUp:
		rows, err := q.ClaimTransferableDocuments(ctx, ClaimTransferableDocumentsParams{UserID: uid, Cloud: claimCloud(ctx)})
		if err != nil {
			return nil, fmt.Errorf("claim transferable documents: %w", err)
		}
		for _, row := range rows {
			out = append(out, claimedID{id: row.ID, createdAt: row.CreatedAt.Time})
		}
	case docsbot.ClaimFailedUploads:
		rows, err := q.ClaimFailedDocuments(ctx, ClaimFailedDocumentsParams{UserID: uid, Cloud: claimCloud(ctx)})
		if err != nil {
			return nil, fmt.Errorf("claim failed documents: %w", err)
		}
		for _, row := range rows {
			out = append(out, claimedID{id: row.ID, createdAt: row.CreatedAt.Time})
		}
	default:
		return nil, fmt.Errorf("unknown grouped claim %q", claim)
	}
	// UPDATE ... RETURNING has no order; the uploads go oldest first.
	slices.SortFunc(out, func(a, b claimedID) int { return a.createdAt.Compare(b.createdAt) })
	return out, nil
}

// claimedID is a claimed document with the time to order the batch by.
type claimedID struct {
	id        pgtype.UUID
	createdAt time.Time
}
