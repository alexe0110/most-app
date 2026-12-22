package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// JobInserter enqueues jobs inside the caller's transaction, so a row change and
// its job commit or roll back together. Declared here, implemented by
// docsbot/jobs (postgres must not import River's adapter).
type JobInserter interface {
	// CancelUserJobsTx removes pending jobs in the data deletion transaction.
	CancelUserJobsTx(ctx context.Context, tx pgx.Tx, user docsbot.UserID) error
	// InsertUpload enqueues the document's cloud upload. skipped reports that a
	// live upload job already exists, so nothing was inserted.
	InsertUpload(ctx context.Context, tx pgx.Tx, user docsbot.UserID, id docsbot.DocumentID) (skipped bool, err error)
	// InsertSync enqueues a cloud sync of the document.
	InsertSync(ctx context.Context, tx pgx.Tx, user docsbot.UserID, id docsbot.DocumentID) error
	// InsertTrash enqueues moving the cloud file remoteID to provider's trash.
	InsertTrash(ctx context.Context, tx pgx.Tx, user docsbot.UserID, provider docsbot.Provider, file docsbot.RemoteRef) error
}

// UploadCanceller cancels queued uploads inside the local disconnect transaction.
type UploadCanceller interface {
	CancelUploadsTx(ctx context.Context, tx pgx.Tx, user docsbot.UserID) error
}
