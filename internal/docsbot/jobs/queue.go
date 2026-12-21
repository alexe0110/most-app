package jobs

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/alexe0110/most-app/internal/docsbot"
	pjobs "github.com/alexe0110/most-app/internal/platform/jobs"
)

// Queue puts this bot's jobs on the River queue. Its Insert* methods run inside
// the caller's transaction (they satisfy postgres.JobInserter, checked where the
// two are wired in cmd/docsbot); the cancel methods implement docsbot.JobCanceler.
type Queue struct {
	client *pjobs.Inserter
}

var _ docsbot.JobCanceler = (*Queue)(nil)

// NewQueue wraps the insert-only job client.
func NewQueue(client *pjobs.Inserter) *Queue {
	return &Queue{client: client}
}

// Fair ordering between owners. River fetches by priority, then schedule, then
// id, so an owner's jobs beyond the first fairBurst live ones go in at
// backlogPriority: another owner's first jobs then overtake a long backlog
// without reordering anything already queued. Priority is not part of River's
// unique key, so deduplication is unchanged.
const (
	fairBurst       = 3
	backlogPriority = 3
)

// insertCloud enqueues one cloud job of user in tx, demoting it behind other
// owners' first jobs when user already has a backlog. Concurrent transactions
// of one owner may both see fewer than fairBurst jobs; that only lets a few
// more jobs keep the default priority.
func (q *Queue) insertCloud(ctx context.Context, tx pgx.Tx, user docsbot.UserID, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	backlog, err := q.client.LiveJobsAtLeastTx(ctx, tx, UploadQueue, map[string]string{"UserID": string(user)}, fairBurst)
	if err != nil {
		return nil, fmt.Errorf("count owner cloud jobs: %w", err)
	}
	if backlog {
		opts.Priority = backlogPriority
	}
	return q.client.InsertTx(ctx, tx, args, opts)
}

// uploadInsertOpts makes an upload job unique by args among live states, so a
// repeated insert while an upload is queued or running is skipped. Finished
// states are excluded so a retry or a post-reconnect upload still runs.
func uploadInsertOpts() *river.InsertOpts {
	return &river.InsertOpts{
		Queue: UploadQueue,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable,
				rivertype.JobStatePending,
				rivertype.JobStateRunning,
				rivertype.JobStateScheduled,
				rivertype.JobStateRetryable,
			},
		},
	}
}

// InsertUpload enqueues the document's upload in tx. skipped reports that a live
// upload job already exists, so nothing was inserted.
func (q *Queue) InsertUpload(ctx context.Context, tx pgx.Tx, user docsbot.UserID, id docsbot.DocumentID) (skipped bool, err error) {
	args := UploadDocumentArgs{UserID: string(user), DocumentID: string(id)}
	if b, ok := docsbot.ExpectedBinding(ctx); ok {
		args.Target = &docsbot.CloudTarget{Provider: b.Provider, Generation: b.Generation}
	}
	res, err := q.insertCloud(ctx, tx, user, args, uploadInsertOpts())
	if err != nil {
		return false, fmt.Errorf("insert upload job: %w", err)
	}
	return res.UniqueSkippedAsDuplicate, nil
}

// InsertSync enqueues a cloud sync of the document in tx. Duplicates are fine:
// see syncInsertOpts.
func (q *Queue) InsertSync(ctx context.Context, tx pgx.Tx, user docsbot.UserID, id docsbot.DocumentID) error {
	if _, err := q.insertCloud(ctx, tx, user, StorageSyncArgs{UserID: string(user), DocumentID: string(id)}, syncInsertOpts()); err != nil {
		return fmt.Errorf("insert sync job: %w", err)
	}
	return nil
}

// InsertTrash enqueues moving the cloud file remoteID to provider's trash in tx.
func (q *Queue) InsertTrash(ctx context.Context, tx pgx.Tx, user docsbot.UserID, provider docsbot.Provider, file docsbot.RemoteRef) error {
	args := StorageTrashArgs{
		UserID: string(user), RemoteID: file.RemoteID, Provider: string(provider), DocumentID: string(file.DocID), OwnedDeletion: true,
	}
	if b, ok := docsbot.ExpectedBinding(ctx); ok {
		args.Generation = &b.Generation
	}
	if _, err := q.insertCloud(ctx, tx, user, args, trashInsertOpts()); err != nil {
		return fmt.Errorf("insert trash job: %w", err)
	}
	return nil
}

// A document is deleted once. Keep terminal trash jobs as deduplication
// evidence for as long as River retains them.
func trashInsertOpts() *river.InsertOpts {
	opts := uploadInsertOpts()
	opts.UniqueOpts.ByState = append(opts.UniqueOpts.ByState, rivertype.JobStateCompleted, rivertype.JobStateCancelled, rivertype.JobStateDiscarded)
	return opts
}

// CancelUploadsTx removes queued uploads as part of the same local disconnect.
func (q *Queue) CancelUploadsTx(ctx context.Context, tx pgx.Tx, user docsbot.UserID) error {
	if _, err := q.client.DeleteJobsByArgTx(ctx, tx, UploadDocumentArgs{}.Kind(), "UserID", string(user)); err != nil {
		return fmt.Errorf("cancel uploads: %w", err)
	}
	return nil
}

// CancelUserJobs removes the user's pending upload_document, storage_sync,
// storage_trash and expiry_reminder jobs.
func (q *Queue) CancelUserJobs(ctx context.Context, user docsbot.UserID) error {
	return q.cancel(ctx, user, UploadDocumentArgs{}.Kind(), StorageSyncArgs{}.Kind(), StorageTrashArgs{}.Kind(), ExpiryReminderArgs{}.Kind())
}

func (q *Queue) cancel(ctx context.Context, user docsbot.UserID, kinds ...string) error {
	for _, kind := range kinds {
		if _, err := q.client.DeleteJobsByArg(ctx, kind, "UserID", string(user)); err != nil {
			return fmt.Errorf("cancel jobs: %w", err)
		}
	}
	return nil
}
