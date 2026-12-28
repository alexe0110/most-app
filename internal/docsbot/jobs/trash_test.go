package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

type fakeTrasher struct {
	err      error
	user     docsbot.UserID
	provider docsbot.Provider
	remoteID string
	account  docsbot.AccountKey
}

func (t *fakeTrasher) TrashRemote(_ context.Context, user docsbot.UserID, provider docsbot.Provider, file docsbot.RemoteRef) error {
	t.user, t.provider, t.remoteID, t.account = user, provider, file.RemoteID, file.Account
	return t.err
}

func trashJob(attempt, maxAttempts int) *river.Job[StorageTrashArgs] {
	return &river.Job[StorageTrashArgs]{
		JobRow: &rivertype.JobRow{ID: 7, Attempt: attempt, MaxAttempts: maxAttempts},
		Args:   StorageTrashArgs{UserID: "u1", RemoteID: "remote-1", DocumentID: "doc-1", Provider: "google", OwnedDeletion: true, Generation: new(int64)},
	}
}

// The user is told the cloud file stays only when the worker gives up on it:
// no access, or no attempts left. A transient error is River's to retry.
func TestTrashWorker_work(t *testing.T) {
	boom := errors.New("drive 503")
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		name     string
		provider docsbot.Provider
		err      error
		attempt  int
		wantErr  error
		wantKept int
		wantLog  string
	}{
		{"trashed", google, nil, 1, nil, 0, "remote trash completed"},
		{"revoked access: file stays, not retried", google, docsbot.ErrStorageRevoked, 1, nil, 1, "remote trash skipped: no storage access"},
		{"disconnected by user: file stays, not retried", google, docsbot.ErrStorageDisconnected, 1, nil, 1, "remote trash skipped: no storage access"},
		{"another owner: file stays, not retried", google, docsbot.ErrStorageManual, 1, nil, 1, "remote trash requires manual recovery"},
		{"early failure is retried silently", google, boom, 1, boom, 0, "trash retry"},
		{"later failure is retried silently", google, boom, 2, boom, 0, "trash retry"},
		{"repeat that worked says nothing", google, nil, 2, nil, 0, "remote trash completed"},
		{"last failure tells the user", google, boom, 3, boom, 1, "remote trash failed permanently"},
		{"rescued Yandex attempt tells the user and skips mutation", yandex, boom, 3, nil, 1, "remote trash requires manual recovery"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, buf := debugJSONLog()
			svc := &fakeTrasher{err: tt.err}
			notify := &spyReconnect{}
			w := &trashWorker{svc: svc, notify: notify, log: log}

			job := trashJob(tt.attempt, 3)
			job.Args.Provider = string(tt.provider)
			err := w.Work(t.Context(), job)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, "trash remote")
			} else {
				require.NoError(t, err)
			}
			if tt.provider == google || tt.attempt == 1 {
				require.Equal(t, docsbot.UserID("u1"), svc.user)
				require.Equal(t, tt.provider, svc.provider)
				require.Equal(t, "remote-1", svc.remoteID)
			} else {
				require.Empty(t, svc.remoteID)
			}
			require.Empty(t, svc.account, "account keys are not stored in retained jobs")
			require.Equal(t, tt.wantKept, notify.kept)
			if tt.wantKept > 0 {
				require.Equal(t, tt.provider, notify.keptIn, "the notice names the job's cloud")
			}
			require.Zero(t, notify.outcome+notify.syncOutcome+notify.reconnect, "only the kept-file notice")
			out := buf.String()
			require.Contains(t, out, `"msg":"`+tt.wantLog+`"`)
			// The remote id is a Drive file id: it must not be logged.
			require.NotContains(t, out, "remote-1")
			requireNoLeaks(t, out)
		})
	}
}

// A failed notice never fails the job: for a revoked grant a retry cannot
// succeed, and the file is already left behind.
func TestTrashWorker_notifyErrorIsLoggedNotReturned(t *testing.T) {
	log, buf := debugJSONLog()
	w := &trashWorker{svc: &fakeTrasher{err: docsbot.ErrStorageRevoked}, notify: failingNotifier{}, log: log}

	require.NoError(t, w.Work(t.Context(), trashJob(1, 3)))

	out := buf.String()
	require.Contains(t, out, `"msg":"notify user failed"`)
	require.Contains(t, out, `"notice":"RemoteKept"`)
}

func TestTrashWorker_legacyYandexArgsFinishWithoutCloudAccess(t *testing.T) {
	log, buf := debugJSONLog()
	repo := docsbottest.NewFakeRepo()
	svc := docsbot.NewService(docsbot.Ports{Repo: repo})
	notify := &spyReconnect{}
	w := &trashWorker{svc: svc, notify: notify, log: log}
	job := trashJob(1, 3)
	job.Args = StorageTrashArgs{}
	require.NoError(t, json.Unmarshal([]byte(`{"UserID":"u1","Provider":"yandex","RemoteID":"app:/a/b.pdf"}`), &job.Args))

	require.NoError(t, w.Work(t.Context(), job))

	require.Empty(t, job.Args.DocumentID)
	require.Equal(t, 1, notify.kept)
	require.Equal(t, docsbot.ProviderYandex, notify.keptIn)
	require.NotContains(t, buf.String(), "b.pdf")
}

func (*fakeTrasher) LockCloudWork(ctx context.Context, _ docsbot.UserID, _ docsbot.DocumentID) (context.Context, func(), error) {
	return ctx, func() {}, nil
}
