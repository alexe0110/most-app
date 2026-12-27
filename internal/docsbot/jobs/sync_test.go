package jobs

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
)

func TestSyncWorkerAdmissionSnoozesWithoutMarkingFailure(t *testing.T) {
	svc := &fakeSyncer{err: fmt.Errorf("admission: %w", admission.ErrBusy)}
	notify := &spyReconnect{}
	log, _ := debugJSONLog()
	w := &syncWorker{svc: svc, notify: notify, log: log}
	err := w.Work(t.Context(), syncJob(3))
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.False(t, svc.marked)
	require.Zero(t, notify.syncOutcome+notify.reconnect)
}

type fakeSyncer struct {
	res     docsbot.SyncResult
	err     error
	markErr error
	marked  bool
	reason  string
}

func (s *fakeSyncer) SyncRemote(context.Context, docsbot.UserID, docsbot.DocumentID) (docsbot.SyncResult, error) {
	return s.res, s.err
}

func (s *fakeSyncer) MarkSyncFailed(_ context.Context, _ docsbot.UserID, _ docsbot.DocumentID, reason string) error {
	s.marked, s.reason = true, reason
	return s.markErr
}

func syncJob(attempt int) *river.Job[StorageSyncArgs] {
	return &river.Job[StorageSyncArgs]{
		JobRow: &rivertype.JobRow{ID: 7, Attempt: attempt, MaxAttempts: 3},
		Args:   StorageSyncArgs{UserID: "u1", DocumentID: "d1"},
	}
}

// Every outcome of one sync attempt maps to what is stored, what the user is
// told and whether River retries.
func TestSyncWorker_work(t *testing.T) {
	boom := errors.New("drive 503")
	tests := []struct {
		name          string
		syncer        fakeSyncer
		attempt       int
		wantErr       error
		wantMarked    bool
		wantReason    string
		wantOutcome   int
		wantDone      int
		wantReconnect int
		wantLog       string
	}{
		{
			name:   "revoked grant is terminal and asks to reconnect",
			syncer: fakeSyncer{err: fmt.Errorf("move: %w", docsbot.ErrStorageRevoked)}, attempt: 1,
			wantMarked: true, wantReason: docsbot.SyncReasonRevoked, wantOutcome: 1, wantReconnect: 1,
			wantLog: "storage sync: access revoked",
		},
		{
			name:   "early failure is left to River unmarked",
			syncer: fakeSyncer{err: boom}, attempt: 1, wantErr: boom,
			wantLog: "sync retry",
		},
		{
			name:   "last attempt marks failed without a reason and tells the user",
			syncer: fakeSyncer{err: boom, res: docsbot.SyncResult{Binding: &docsbot.Binding{}}}, attempt: 3, wantErr: boom,
			wantMarked: true, wantOutcome: 1,
			wantLog: "storage sync failed permanently",
		},
		{
			name:   "missing remote file tells the user",
			syncer: fakeSyncer{res: docsbot.SyncResult{Missing: true}}, attempt: 1,
			wantOutcome: 1,
			wantLog:     "storage sync: remote file missing",
		},
		{
			name:   "manual recovery notifies without retrying",
			syncer: fakeSyncer{res: docsbot.SyncResult{Manual: true}}, attempt: 1,
			wantOutcome: 1, wantLog: "storage sync requires manual recovery",
		},
		{
			name:   "nothing to do stays silent",
			syncer: fakeSyncer{res: docsbot.SyncResult{Noop: true}}, attempt: 1,
			wantLog: "sync noop",
		},
		{
			name:   "synced redraws the card that waits for it",
			syncer: fakeSyncer{}, attempt: 1,
			wantDone: 1, wantLog: "sync finished",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, buf := debugJSONLog()
			notify := &spyReconnect{}
			w := &syncWorker{svc: &tt.syncer, notify: notify, log: log}

			err := w.Work(t.Context(), syncJob(tt.attempt))

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.ErrorContains(t, err, "sync document")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantMarked, tt.syncer.marked)
			require.Equal(t, tt.wantReason, tt.syncer.reason)
			require.Equal(t, tt.wantOutcome, notify.syncOutcome)
			require.Equal(t, tt.wantDone, notify.syncDone)
			require.Equal(t, tt.wantReconnect, notify.reconnect)
			require.Zero(t, notify.outcome+notify.kept, "only sync notices")
			out := buf.String()
			require.Contains(t, out, `"msg":"`+tt.wantLog+`"`)
			require.Contains(t, out, `"doc_id":"d1"`)
			require.Contains(t, out, `"user_id":"u1"`)
			requireNoLeaks(t, out)
		})
	}
}

// A failed notice is logged and never fails the job: a retry would redo a sync
// that already ended, only to repeat a best-effort message.
func TestSyncWorker_notifyErrorIsLoggedNotReturned(t *testing.T) {
	tests := []struct {
		name    string
		syncer  fakeSyncer
		attempt int
		notices []string
	}{
		{"revoked", fakeSyncer{err: docsbot.ErrStorageRevoked}, 1, []string{"SyncOutcome", "Reconnect"}},
		{"missing", fakeSyncer{res: docsbot.SyncResult{Missing: true}}, 1, []string{"SyncOutcome"}},
		{"synced", fakeSyncer{}, 1, []string{"SyncDone"}},
		{"permanent failure", fakeSyncer{err: errors.New("boom"), res: docsbot.SyncResult{Binding: &docsbot.Binding{}}}, 3, []string{"SyncOutcome"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, buf := debugJSONLog()
			w := &syncWorker{svc: &tt.syncer, notify: failingNotifier{}, log: log}

			err := w.Work(t.Context(), syncJob(tt.attempt))

			if tt.syncer.err != nil && !errors.Is(tt.syncer.err, docsbot.ErrStorageRevoked) {
				require.Error(t, err, "the sync error itself is still returned")
			} else {
				require.NoError(t, err)
			}
			out := buf.String()
			require.Contains(t, out, `"msg":"notify user failed"`)
			for _, notice := range tt.notices {
				require.Contains(t, out, `"notice":"`+notice+`"`)
			}
			requireNoLeaks(t, out)
		})
	}
}

// A failure to store the failed state is logged; the job still ends as the
// sync outcome dictates and the user is still told.
func TestSyncWorker_markFailureIsLoggedNotReturned(t *testing.T) {
	log, buf := debugJSONLog()
	notify := &spyReconnect{}
	syncer := &fakeSyncer{err: docsbot.ErrStorageRevoked, markErr: errors.New("db down")}
	w := &syncWorker{svc: syncer, notify: notify, log: log}

	require.NoError(t, w.Work(t.Context(), syncJob(1)))

	require.Contains(t, buf.String(), `"msg":"mark sync failed"`)
	require.Equal(t, 1, notify.syncOutcome)
	require.Equal(t, 1, notify.reconnect)
}

func (*fakeSyncer) LockCloudWork(ctx context.Context, _ docsbot.UserID, _ docsbot.DocumentID) (context.Context, func(), error) {
	return ctx, func() {}, nil
}
