//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// claimUsers is twoUsers whose upload job inserts succeed, so a claim commits.
func claimUsers(t *testing.T) (repo *adapters, a, b docsbot.UserID) {
	t.Helper()
	repo = newAdapters(dbtest.New(t), uploadJobs{})
	return repo, docsbot.UserID(makeUser(t, repo, 900).ID.String()), docsbot.UserID(makeUser(t, repo, 901).ID.String())
}

// startGrouped starts a grouped upload of what claim picks and returns the
// documents it took, oldest first; none when nothing qualified.
func startGrouped(t *testing.T, repo *adapters, user docsbot.UserID, claim docsbot.GroupedClaim) ([]docsbot.DocumentID, error) {
	t.Helper()
	id, ok, err := repo.StartGroupedUpload(t.Context(), docsbot.GroupedUpload{User: user, ChatID: 1, MessageID: 1, Claim: claim})
	if err != nil || !ok {
		return nil, err
	}
	docs, err := repo.DocumentsIn(t.Context(), user, id)
	if err != nil {
		return nil, err
	}
	out := make([]docsbot.DocumentID, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.ID)
	}
	return out, nil
}

// mustStartGrouped is startGrouped that fails the test on an error.
func mustStartGrouped(t *testing.T, repo *adapters, user docsbot.UserID, claim docsbot.GroupedClaim) []docsbot.DocumentID {
	t.Helper()
	ids, err := startGrouped(t, repo, user, claim)
	require.NoError(t, err)
	return ids
}

func statusMessageCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(t.Context(), `select count(*) from status_messages`).Scan(&n))
	return n
}

// A failed job insert rolls the claim back: the documents keep their state, no
// status message exists, and the button can be pressed again. A successful one
// leaves the documents pending, attached to the new message, with their jobs.
func TestUploads_claimAndJobCommitTogether(t *testing.T) {
	tests := []struct {
		name   string
		backup docsbot.BackupStatus
		start  func(*adapters, docsbot.UserID, docsbot.DocumentID) (bool, error)
		status bool // a status message is opened on success
	}{
		{"retry one", docsbot.BackupFailed, func(r *adapters, u docsbot.UserID, id docsbot.DocumentID) (bool, error) {
			return r.RetryUpload(t.Context(), u, id, docsbot.CardMessage{})
		}, false},
		{"retry one from its card", docsbot.BackupFailed, func(r *adapters, u docsbot.UserID, id docsbot.DocumentID) (bool, error) {
			return r.RetryUpload(t.Context(), u, id, docsbot.CardMessage{ChatID: 1, MessageID: 2})
		}, true},
		{"transfer not backed up", docsbot.BackupNone, func(r *adapters, u docsbot.UserID, _ docsbot.DocumentID) (bool, error) {
			_, ok, err := r.StartGroupedUpload(t.Context(), docsbot.GroupedUpload{User: u, ChatID: 1, MessageID: 2, Claim: docsbot.ClaimNotBackedUp})
			return ok, err
		}, true},
		{"retry every failed", docsbot.BackupFailed, func(r *adapters, u docsbot.UserID, _ docsbot.DocumentID) (bool, error) {
			_, ok, err := r.StartGroupedUpload(t.Context(), docsbot.GroupedUpload{User: u, ChatID: 1, MessageID: 2, Claim: docsbot.ClaimFailedUploads})
			return ok, err
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name+" rolls back", func(t *testing.T) {
			pool := dbtest.New(t)
			m := &marker{pool: pool, fail: errBoom}
			repo := newAdapters(pool, m)
			user := docsbot.UserID(makeUser(t, repo, 700).ID.String())
			doc := titled(t, repo, user, "d", "d")
			require.NoError(t, repo.SetBackupStatus(t.Context(), user, doc.ID, tt.backup))

			ok, err := tt.start(repo, user, doc.ID)

			require.ErrorIs(t, err, errBoom)
			require.False(t, ok)
			got := backupOf(t, repo, user, doc.ID)
			require.Equal(t, tt.backup, got.BackupStatus, "the claim is rolled back")
			require.Empty(t, got.StatusMessageID)
			require.Zero(t, statusMessageCount(t, pool), "no status message is left")
			require.Zero(t, m.committed(t), "no job is left")
		})
		t.Run(tt.name+" commits", func(t *testing.T) {
			pool := dbtest.New(t)
			m := &marker{pool: pool}
			repo := newAdapters(pool, m)
			user := docsbot.UserID(makeUser(t, repo, 700).ID.String())
			doc := titled(t, repo, user, "d", "d")
			require.NoError(t, repo.SetBackupStatus(t.Context(), user, doc.ID, tt.backup))

			ok, err := tt.start(repo, user, doc.ID)

			require.NoError(t, err)
			require.True(t, ok)
			got := backupOf(t, repo, user, doc.ID)
			require.Equal(t, docsbot.BackupPending, got.BackupStatus)
			require.Equal(t, 1, m.committed(t), "the job is committed with the claim")
			if tt.status {
				require.NotEmpty(t, got.StatusMessageID, "the document is attached")
				require.Equal(t, 1, statusMessageCount(t, pool))
			}
		})
	}
}

// Nothing to claim writes nothing: no status message, no job.
func TestStartGroupedUpload_nothingToClaim(t *testing.T) {
	pool := dbtest.New(t)
	m := &marker{pool: pool}
	repo := newAdapters(pool, m)
	user := docsbot.UserID(makeUser(t, repo, 700).ID.String())
	backed := titled(t, repo, user, "b", "b")
	require.NoError(t, repo.SetBackupStatus(t.Context(), user, backed.ID, docsbot.BackupBackedUp))

	for _, claim := range []docsbot.GroupedClaim{docsbot.ClaimNotBackedUp, docsbot.ClaimFailedUploads} {
		id, ok, err := repo.StartGroupedUpload(t.Context(), docsbot.GroupedUpload{User: user, ChatID: 1, MessageID: 1, Claim: claim})
		require.NoError(t, err)
		require.False(t, ok, "claim %s", claim)
		require.Empty(t, id)
	}
	require.Zero(t, statusMessageCount(t, pool))
	require.Zero(t, m.calls)
}

func TestRetryUpload_claimsOnlyFailed(t *testing.T) {
	repo, a, b := claimUsers(t)
	ctx := t.Context()

	mk := func(unique string, st docsbot.BackupStatus) docsbot.DocumentID {
		d := titled(t, repo, a, unique, "d")
		require.NoError(t, repo.SetBackupStatus(ctx, a, d.ID, st))
		return d.ID
	}
	failed := mk("failed", docsbot.BackupFailed)

	// Someone else cannot claim it.
	ok, err := repo.RetryUpload(ctx, b, failed, docsbot.CardMessage{})
	require.NoError(t, err)
	require.False(t, ok)
	require.Equal(t, docsbot.BackupFailed, backupOf(t, repo, a, failed).BackupStatus)

	// The owner claims once; the double tap gets nothing.
	ok, err = repo.RetryUpload(ctx, a, failed, docsbot.CardMessage{})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, docsbot.BackupPending, backupOf(t, repo, a, failed).BackupStatus)
	ok, err = repo.RetryUpload(ctx, a, failed, docsbot.CardMessage{})
	require.NoError(t, err)
	require.False(t, ok)

	for _, st := range []docsbot.BackupStatus{docsbot.BackupBackedUp, docsbot.BackupUploading, docsbot.BackupPending, docsbot.BackupNone, docsbot.BackupTooLarge} {
		id := mk("s-"+string(st), st)
		ok, err = repo.RetryUpload(ctx, a, id, docsbot.CardMessage{})
		require.NoError(t, err)
		require.False(t, ok, "%s is not retryable", st)
		require.Equal(t, st, backupOf(t, repo, a, id).BackupStatus)
	}
}

// The upload buttons count documents by Document.UploadRetryable, the queries
// decide: whatever the reason of the failure and the cloud, they agree. A file
// that may be in Google Drive is not forgotten by the claim, and what is left of
// the wait for it is neither cut short nor started over.
func TestRetryUpload_claimsWhatTheDomainOffers(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	e := newSyncEnv(t)
	repo := e.with(uploadJobs{})
	e.connect(t, "google", "a", 1)
	e.connect(t, "yandex", "a", 1)
	grouped := func(claim docsbot.GroupedClaim) func(context.Context, docsbot.DocumentID) (bool, error) {
		return func(ctx context.Context, _ docsbot.DocumentID) (bool, error) {
			_, ok, err := repo.StartGroupedUpload(ctx, docsbot.GroupedUpload{User: e.user, ChatID: 1, MessageID: 1, Claim: claim})
			return ok, err
		}
	}
	claims := map[string]func(context.Context, docsbot.DocumentID) (bool, error){
		"one": func(ctx context.Context, id docsbot.DocumentID) (bool, error) {
			return repo.RetryUpload(ctx, e.user, id, docsbot.CardMessage{ChatID: 1, MessageID: 2})
		},
		"every failed":  grouped(docsbot.ClaimFailedUploads),
		"not backed up": grouped(docsbot.ClaimNotBackedUp),
	}
	failures := []struct {
		reason  docsbot.BackupReason
		age     time.Duration
		wantAge time.Duration // once claimed
	}{
		{"", time.Hour, 0},
		{"weird", time.Hour, 0},
		{docsbot.BackupReasonQuota, time.Hour, 0},
		{docsbot.BackupReasonRevoked, time.Hour, 0},
		{docsbot.BackupReasonUnavailable, time.Hour, 0},
		{docsbot.BackupReasonManual, time.Hour, 0},
		{docsbot.BackupReasonIndependent, time.Hour, 0},
		{docsbot.BackupReasonUncertain, time.Hour, docsbot.UploadSettleTime},
		{docsbot.BackupReasonUncertain, 48 * time.Hour, docsbot.UploadSettleTime},
		{docsbot.BackupReasonUncertain, time.Minute, time.Minute},
	}
	for _, chosen := range []docsbot.Provider{google, yandex} {
		_, err := e.pool.Exec(t.Context(), `insert into docs_settings (user_id, storage_provider) values ($1::uuid, $2)
			on conflict (user_id) do update set storage_provider = excluded.storage_provider`, string(e.user), string(chosen))
		require.NoError(t, err)
		ctx := docsbot.WithBinding(t.Context(), docsbot.Binding{Provider: chosen, Active: true, Account: "a", Generation: 1})
		for _, tt := range failures {
			for name, claim := range claims {
				unique := fmt.Sprintf("%s/%s/%s/%s", chosen, tt.reason, tt.age, name)
				t.Run(unique, func(t *testing.T) {
					id := e.seed(t, e.user, unique, "failed", "ok")
					_, err := e.pool.Exec(t.Context(), `update documents set backup_reason = nullif($2, ''), updated_at = now() - $3::interval where id = $1::uuid`,
						string(id), string(tt.reason), tt.age.String())
					require.NoError(t, err)
					failed := backupOf(t, repo, e.user, id)

					claimed, err := claim(ctx, id)

					require.NoError(t, err)
					require.Equal(t, failed.UploadRetryable(chosen), claimed)
					got := backupOf(t, repo, e.user, id)
					if !claimed {
						require.Equal(t, failed, got)
						// Out of the way of the next claims.
						_, err = e.pool.Exec(t.Context(), `delete from documents where id = $1::uuid`, string(id))
						require.NoError(t, err)
						return
					}
					want := docsbot.BackupPending
					if tt.reason == docsbot.BackupReasonUncertain {
						want = docsbot.BackupUploading
					}
					require.Equal(t, want, got.BackupStatus)
					require.Empty(t, got.BackupReason)
					require.WithinDuration(t, time.Now().Add(-tt.wantAge), got.UpdatedAt, 5*time.Second)
				})
			}
		}
	}
}

// The card becomes the document's single status message, unless another upload of
// the status message the document is in is still running.
func TestRetryUpload_tracksTheUploadOnTheCard(t *testing.T) {
	tests := []struct {
		name  string
		other docsbot.BackupStatus // another document of its status message, "" for no message
		moved bool
	}{
		{"no status message", "", true},
		{"finished batch", docsbot.BackupBackedUp, true},
		{"batch still running", docsbot.BackupPending, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, a, _ := claimUsers(t)
			ctx := t.Context()
			id := titled(t, repo, a, "doc", "d").ID
			require.NoError(t, repo.SetBackupStatus(ctx, a, id, docsbot.BackupFailed))
			var before docsbot.StatusMessageID
			if tt.other != "" {
				other := titled(t, repo, a, "other", "d").ID
				require.NoError(t, repo.SetBackupStatus(ctx, a, other, tt.other))
				sm, err := repo.Create(ctx, a, 1, 1, docsbot.StatusBatch)
				require.NoError(t, err)
				require.NoError(t, repo.Attach(ctx, a, id, sm.ID))
				require.NoError(t, repo.Attach(ctx, a, other, sm.ID))
				before = sm.ID
			}

			ok, err := repo.RetryUpload(ctx, a, id, docsbot.CardMessage{ChatID: 1, MessageID: 2})

			require.NoError(t, err)
			require.True(t, ok)
			after := backupOf(t, repo, a, id).StatusMessageID
			if !tt.moved {
				require.Equal(t, before, after)
				return
			}
			require.NotEqual(t, before, after)
			sm, err := repo.ByID(ctx, a, after)
			require.NoError(t, err)
			require.Equal(t, docsbot.StatusSingle, sm.Kind)
			require.Equal(t, 2, sm.MessageID)
			require.False(t, sm.Closed)
		})
	}
}

func TestRetryUpload_parallelClaimsWinOnce(t *testing.T) {
	repo, a, _ := claimUsers(t)
	d := titled(t, repo, a, "race", "d")
	require.NoError(t, repo.SetBackupStatus(t.Context(), a, d.ID, docsbot.BackupFailed))

	wins := make(chan bool, 10)
	for range 10 {
		go func() {
			ok, err := repo.RetryUpload(t.Context(), a, d.ID, docsbot.CardMessage{})
			if err != nil {
				ok = false
			}
			wins <- ok
		}()
	}
	n := 0
	for range 10 {
		if <-wins {
			n++
		}
	}
	require.Equal(t, 1, n)
}

func TestStartGroupedUpload_notBackedUpTakesOnlyNoneAndFailedOwnedByUser(t *testing.T) {
	repo, a, b := claimUsers(t)
	ctx := t.Context()
	want := map[docsbot.BackupStatus]bool{docsbot.BackupNone: true, docsbot.BackupFailed: true}
	byStatus := map[docsbot.BackupStatus]docsbot.DocumentID{}
	for _, st := range []docsbot.BackupStatus{
		docsbot.BackupNone, docsbot.BackupFailed, docsbot.BackupPending,
		docsbot.BackupUploading, docsbot.BackupBackedUp, docsbot.BackupTooLarge,
	} {
		d := titled(t, repo, a, "n-"+string(st), "d")
		require.NoError(t, repo.SetBackupStatus(ctx, a, d.ID, st))
		byStatus[st] = d.ID
	}
	foreign := titled(t, repo, b, "foreign", "d")

	ids := mustStartGrouped(t, repo, a, docsbot.ClaimNotBackedUp)
	got := map[docsbot.DocumentID]bool{}
	for _, id := range ids {
		got[id] = true
	}
	for st, id := range byStatus {
		require.Equal(t, want[st], got[id], "status %s", st)
	}
	require.False(t, got[foreign.ID])
	require.Equal(t, docsbot.BackupNone, backupOf(t, repo, b, foreign.ID).BackupStatus, "other user's document untouched")
	for id := range got {
		require.Equal(t, docsbot.BackupPending, backupOf(t, repo, a, id).BackupStatus)
	}

	require.Empty(t, mustStartGrouped(t, repo, a, docsbot.ClaimNotBackedUp), "a second claim finds nothing")
}

func TestStartGroupedUpload_parallelClaimsPartitionDocuments(t *testing.T) {
	repo, a, _ := claimUsers(t)
	const docs = 6
	for i := range docs {
		d := titled(t, repo, a, "pc-"+string(rune('a'+i)), "d")
		if i%2 == 0 {
			require.NoError(t, repo.SetBackupStatus(t.Context(), a, d.ID, docsbot.BackupFailed))
		}
	}

	type result struct {
		ids []docsbot.DocumentID
		err error
	}
	res := make(chan result, 8)
	for range 8 {
		go func() {
			ids, err := startGrouped(t, repo, a, docsbot.ClaimNotBackedUp)
			res <- result{ids, err}
		}()
	}
	seen := map[docsbot.DocumentID]int{}
	for range 8 {
		r := <-res
		require.NoError(t, r.err)
		for _, id := range r.ids {
			seen[id]++
		}
	}
	require.Len(t, seen, docs, "every document is claimed")
	for id, n := range seen {
		require.Equal(t, 1, n, "document %s claimed by more than one caller", id)
	}
}

func TestStartGroupedUpload_failedTakesOnlyFailed(t *testing.T) {
	repo, a, b := claimUsers(t)
	ctx := t.Context()
	failed := titled(t, repo, a, "f", "d")
	none := titled(t, repo, a, "n", "d")
	foreign := titled(t, repo, b, "bf", "d")
	require.NoError(t, repo.SetBackupStatus(ctx, a, failed.ID, docsbot.BackupFailed))
	require.NoError(t, repo.SetBackupStatus(ctx, b, foreign.ID, docsbot.BackupFailed))

	require.Equal(t, []docsbot.DocumentID{failed.ID}, mustStartGrouped(t, repo, a, docsbot.ClaimFailedUploads))
	require.Equal(t, docsbot.BackupNone, backupOf(t, repo, a, none.ID).BackupStatus)
	require.Equal(t, docsbot.BackupFailed, backupOf(t, repo, b, foreign.ID).BackupStatus)

	require.Empty(t, mustStartGrouped(t, repo, a, docsbot.ClaimFailedUploads))
}
