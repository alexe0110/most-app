//go:build integration

package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/jobs"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	pjobs "github.com/alexe0110/most-app/internal/platform/jobs"
)

// txEnv is the real postgres adapters over the real River queue, which is never
// started: every inserted job stays in river_job for the test to count.
type txEnv struct {
	pool *pgxpool.Pool
	jq   *jobs.Queue
	user docsbot.UserID
}

func newTxEnv(t *testing.T) txEnv {
	t.Helper()
	pool := dbtest.New(t)
	log := slog.New(slog.DiscardHandler)
	inserter, err := pjobs.NewInserter(pool, log)
	require.NoError(t, err)
	e := txEnv{pool: pool, jq: jobs.NewQueue(inserter)}
	e.user = e.newUser(t, 1)
	return e
}

// newUser inserts a user with the given Telegram id, Google as the chosen cloud,
// and returns its id.
func (e txEnv) newUser(t *testing.T, tgID int64) docsbot.UserID {
	t.Helper()
	var uid string
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`insert into users (tg_user_id) values ($1) returning id::text`, tgID).Scan(&uid))
	chooseGoogle(t, e.pool, uid)
	return docsbot.UserID(uid)
}

func (e txEnv) docs(ji postgres.JobInserter) *postgres.Documents {
	return postgres.NewDocuments(e.pool, ji)
}

// service is a Service whose Documents insert jobs through ji; Drive is connected or not.
func (e txEnv) service(t *testing.T, ji postgres.JobInserter, connected bool) *docsbot.Service {
	t.Helper()
	if connected {
		connectGoogle(t, e.pool, string(e.user), "active")
	}
	return newService(e.pool, e.docs(ji), e.jq, fakeDrive{})
}

// seed inserts a document with the given states and returns its id.
func (e txEnv) seed(t *testing.T, status, backup, syncStatus string) docsbot.DocumentID {
	t.Helper()
	const unique = "a"
	category, remote, provider := "other", "", ""
	if status == "pending" {
		category = ""
	}
	if backup == "backed_up" {
		remote, provider = "remote-"+unique, string(docsbot.ProviderGoogle)
	}
	var id string
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider, sync_status, mime_type)
		 values ($1::uuid, $2, 'document', $3, 'Старое', $4, $5, $6, nullif($7, ''), nullif($8, ''), $9, 'application/pdf') returning id::text`,
		string(e.user), status, category, "file-"+unique, unique, backup, remote, provider, syncStatus).Scan(&id))
	return docsbot.DocumentID(id)
}

// snapshot is the whole document row, so "unchanged" covers every column.
func (e txEnv) snapshot(t *testing.T, id docsbot.DocumentID) string {
	t.Helper()
	var s string
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`select coalesce((select to_jsonb(d)::text from documents d where id = $1::uuid), 'gone')`, string(id)).Scan(&s))
	return s
}

// state is the columns a category choice moves.
type state struct{ Status, Category, Backup string }

func (e txEnv) state(t *testing.T, id docsbot.DocumentID) (s state, title string) {
	t.Helper()
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`select status, category, backup_status, title from documents where id = $1::uuid`, string(id)).Scan(&s.Status, &s.Category, &s.Backup, &title))
	return s, title
}

// jobCount counts the user's queued jobs of a kind; "" counts every kind.
func (e txEnv) jobCount(t *testing.T, kind string) int {
	t.Helper()
	var n int
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`select count(*) from river_job where args->>'UserID' = $1 and ($2 = '' or kind = $2)`, string(e.user), kind).Scan(&n))
	return n
}

// receive stores a pending document through the real Receive.
func (e txEnv) receive(t *testing.T, svc *docsbot.Service, unique string, size int64) docsbot.Document {
	t.Helper()
	rep, err := svc.Receive(t.Context(), docsbot.IncomingFile{
		UserID: e.user, Kind: docsbot.KindDocument, FileID: "f-" + unique, FileUniqueID: unique, FileSize: size,
	})
	require.NoError(t, err)
	need, ok := rep.(docsbot.NeedCategory)
	require.True(t, ok)
	return need.Doc
}

// failAfterInsert inserts the job for real, then fails, so a test sees whether a
// job that already reached river_job rolls back with the failed transaction.
type failAfterInsert struct {
	postgres.JobInserter
	err error
}

func (f failAfterInsert) InsertUpload(ctx context.Context, tx pgx.Tx, u docsbot.UserID, id docsbot.DocumentID) (bool, error) {
	if _, err := f.JobInserter.InsertUpload(ctx, tx, u, id); err != nil {
		return false, err
	}
	return false, f.err
}

func (f failAfterInsert) InsertSync(ctx context.Context, tx pgx.Tx, u docsbot.UserID, id docsbot.DocumentID) error {
	if err := f.JobInserter.InsertSync(ctx, tx, u, id); err != nil {
		return err
	}
	return f.err
}

func (f failAfterInsert) InsertTrash(ctx context.Context, tx pgx.Tx, u docsbot.UserID, provider docsbot.Provider, file docsbot.RemoteRef) error {
	if err := f.JobInserter.InsertTrash(ctx, tx, u, provider, file); err != nil {
		return err
	}
	return f.err
}

func TestQueue_failedTxLeavesNoJobAndNoRowChange(t *testing.T) {
	in := docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "new", FileUniqueID: "new-u", FileSize: 5, MIME: "application/pdf"}
	var (
		upKind    = jobs.UploadDocumentArgs{}.Kind()
		syncKind  = jobs.StorageSyncArgs{}.Kind()
		trashKind = jobs.StorageTrashArgs{}.Kind()
	)
	type op func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error
	tests := []struct {
		name                      string
		status, backup, syncState string
		wantKind                  string
		run                       op
	}{
		{"set title", "saved", "backed_up", "ok", syncKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			_, err := d.SetTitle(ctx, u, id, "Новое", active(docsbot.ProviderGoogle))
			return err
		}},
		{"set category", "saved", "backed_up", "ok", syncKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			_, err := d.SetCategory(ctx, u, id, docsbot.CatPassport, active(docsbot.ProviderGoogle))
			return err
		}},
		{"mark backed up after a rename", "saved", "uploading", "ok", syncKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			_, err := d.MarkBackedUp(ctx, u, id, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-x", StartVersion: -1})
			return err
		}},
		{"replace content", "saved", "backed_up", "ok", syncKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			_, err := d.ReplaceContent(ctx, u, id, in, active(docsbot.ProviderGoogle))
			return err
		}},
		{"enqueue sync", "saved", "backed_up", "ok", syncKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			return d.EnqueueSync(ctx, u, id)
		}},
		{"retry sync", "saved", "backed_up", "failed", syncKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			_, err := d.RetrySync(ctx, u, id)
			return err
		}},
		{"delete with trash", "saved", "backed_up", "ok", trashKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			_, err := d.DeleteDocument(ctx, u, id, active(docsbot.ProviderGoogle))
			return err
		}},
		{"requeue upload", "saved", "none", "ok", upKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			return d.RequeueUpload(ctx, u, id)
		}},
		{"requeue sync", "saved", "backed_up", "ok", syncKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			return d.RequeueSync(ctx, u, id)
		}},
		{"save chosen with upload", "pending", "none", "ok", upKind, func(ctx context.Context, d *postgres.Documents, u docsbot.UserID, id docsbot.DocumentID) error {
			_, _, err := d.SaveChosen(ctx, docsbot.SaveChoice{User: u, ID: id, Category: docsbot.CatPassport, TitleBase: "Имя", Backup: docsbot.BackupPending})
			return err
		}},
	}
	boom := errors.New("queue down")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTxEnv(t)
			ctx := t.Context()
			id := e.seed(t, tt.status, tt.backup, tt.syncState)
			before := e.snapshot(t, id)

			err := tt.run(ctx, e.docs(failAfterInsert{JobInserter: e.jq, err: boom}), e.user, id)

			require.ErrorIs(t, err, boom)
			require.Zero(t, e.jobCount(t, ""), "the job inserted before the failure rolled back")
			require.Equal(t, before, e.snapshot(t, id), "the document is untouched")

			// Control: the same call on the healthy queue commits one job, so the zero
			// above is the rollback and not a call that never inserts.
			require.NoError(t, tt.run(ctx, e.docs(e.jq), e.user, id))
			require.Equal(t, 1, e.jobCount(t, tt.wantKind))
			require.Equal(t, 1, e.jobCount(t, ""))
		})
	}
}

func TestRequeue_dedupsUploadsAndLeavesTheDocumentAlone(t *testing.T) {
	e := newTxEnv(t)
	ctx := t.Context()
	id := e.seed(t, "saved", "backed_up", "ok")
	_, err := e.pool.Exec(ctx, `update documents set updated_at = now() - interval '2 days' where id = $1::uuid`, string(id))
	require.NoError(t, err)
	before := e.snapshot(t, id)
	docs := e.docs(e.jq)
	upload := jobs.UploadDocumentArgs{}.Kind()

	require.NoError(t, docs.RequeueUpload(ctx, e.user, id))
	require.NoError(t, docs.RequeueUpload(ctx, e.user, id))
	require.Equal(t, 1, e.jobCount(t, upload), "a live upload job dedups")

	// A finished job no longer blocks: a retry or a post-reconnect upload must run.
	_, err = e.pool.Exec(ctx, `update river_job set state = 'completed', finalized_at = now() where args->>'UserID' = $1`, string(e.user))
	require.NoError(t, err)
	require.NoError(t, docs.RequeueUpload(ctx, e.user, id))
	require.Equal(t, 2, e.jobCount(t, upload))

	// Sync jobs are not unique on purpose: a change during a running sync needs its follow-up.
	require.NoError(t, docs.RequeueSync(ctx, e.user, id))
	require.NoError(t, docs.RequeueSync(ctx, e.user, id))
	require.Equal(t, 2, e.jobCount(t, jobs.StorageSyncArgs{}.Kind()))

	require.Equal(t, before, e.snapshot(t, id), "requeue keeps the stuck clock and every status")
}

func TestDeleteDocument_trashArgsPreserveOwnerProviderDocumentAndAccount(t *testing.T) {
	for _, provider := range []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex} {
		t.Run(string(provider), func(t *testing.T) {
			e := newTxEnv(t)
			id := e.seed(t, "saved", "backed_up", "ok")
			ctx := t.Context()
			remote := "object-id"
			if provider == docsbot.ProviderYandex {
				remote = "app:/category/file.pdf"
			}
			_, err := e.pool.Exec(ctx, "update documents set backup_provider = $1, remote_id = $2, backup_account = $3 where id = $4::uuid",
				string(provider), remote, testAccount, string(id))
			require.NoError(t, err)

			_, err = e.docs(e.jq).DeleteDocument(ctx, e.user, id, docsbot.Binding{Provider: provider, Active: true, Account: testAccount})
			require.NoError(t, err)

			require.Equal(t, "gone", e.snapshot(t, id))
			require.Equal(t, 1, e.jobCount(t, ""))
			var raw []byte
			require.NoError(t, e.pool.QueryRow(ctx, "select args from river_job where kind = $1", (jobs.StorageTrashArgs{}).Kind()).Scan(&raw))
			var got jobs.StorageTrashArgs
			require.NoError(t, json.Unmarshal(raw, &got))
			require.Equal(t, jobs.StorageTrashArgs{
				UserID: string(e.user), Provider: string(provider), RemoteID: remote, DocumentID: string(id), OwnedDeletion: true, Generation: new(int64),
			}, got)
		})
	}
}

// Deleting a user's data must stop everything queued for them, whatever the
// kind, without touching another user's jobs.
func TestQueue_cancelUserJobsRemovesOnlyTheUsersPendingJobs(t *testing.T) {
	e := newTxEnv(t)
	ctx := t.Context()
	other := e
	other.user = e.newUser(t, 2)
	id := e.seed(t, "saved", "none", "ok")

	for _, owner := range []docsbot.UserID{e.user, other.user} {
		tx, err := e.pool.Begin(ctx)
		require.NoError(t, err)
		_, err = e.jq.InsertUpload(ctx, tx, owner, id)
		require.NoError(t, err)
		require.NoError(t, e.jq.InsertSync(ctx, tx, owner, id))
		require.NoError(t, e.jq.InsertTrash(ctx, tx, owner, docsbot.ProviderGoogle, docsbot.RemoteRef{RemoteID: "remote-1"}))
		require.NoError(t, tx.Commit(ctx))
	}
	require.Equal(t, 3, e.jobCount(t, ""))

	require.NoError(t, e.docs(e.jq).DeleteUserData(ctx, e.user))

	require.Zero(t, e.jobCount(t, ""), "upload, sync and trash jobs are cancelled")
	require.Equal(t, 3, other.jobCount(t, ""), "another user's jobs are untouched")
}
