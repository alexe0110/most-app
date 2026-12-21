package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func optionalText(value string) pgtype.Text {
	return pgtype.Text{String: value, Valid: value != ""}
}

// ClaimRemoteSync marks the sync as in flight before the cloud is touched; false means the document changed meanwhile.
func (r *Documents) ClaimRemoteSync(ctx context.Context, user docsbot.UserID, doc docsbot.Document) (bool, error) {
	docID, uid, err := ids(doc.ID, user)
	if err != nil {
		return false, err
	}
	var n int64
	err = r.cloudWrite(ctx, uid, false, func(q *Queries) error {
		var err error
		n, err = q.ClaimRemoteSync(ctx, ClaimRemoteSyncParams{
			ID: docID, UserID: uid, OldRemoteID: optionalText(doc.RemoteID),
			Provider: optionalText(string(doc.BackupProvider)), Account: optionalText(string(doc.BackupAccount)),
			Version: int32(doc.MetaVersion), FromStatus: string(doc.SyncStatus), FromReason: optionalText(doc.SyncReason),
		})
		return err
	})
	return n > 0 && err == nil, err
}

// CompleteRemoteSync records the outcome of a claimed sync and requeues it if the document was edited meanwhile.
func (r *Documents) CompleteRemoteSync(ctx context.Context, user docsbot.UserID, doc docsbot.Document, outcome docsbot.RemoteSyncOutcome) (docsbot.Document, error) {
	docID, uid, err := ids(doc.ID, user)
	if err != nil {
		return docsbot.Document{}, err
	}
	var updated docsbot.Document
	err = inTx(ctx, r.pool, func(q *Queries, tx pgx.Tx) error {
		if err := lockCloudBinding(ctx, q, uid, false); err != nil {
			return err
		}
		row, err := q.CompleteRemoteSync(ctx, CompleteRemoteSyncParams{
			ID: docID, UserID: uid, OldRemoteID: optionalText(doc.RemoteID),
			Provider: optionalText(string(doc.BackupProvider)), Account: optionalText(string(doc.BackupAccount)),
			Version: int32(doc.MetaVersion), NewRemoteID: optionalText(outcome.RemoteID),
			ToStatus: string(outcome.Status), Reason: optionalText(outcome.Reason),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return docsbot.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("complete remote sync: %w", err)
		}
		updated = toDocument(row)
		if updated.SyncStatus == docsbot.SyncPending && updated.MetaVersion != doc.MetaVersion && outcome.Status != docsbot.SyncPending {
			return r.jobs.InsertSync(ctx, tx, user, doc.ID)
		}
		return nil
	})
	return updated, err
}
