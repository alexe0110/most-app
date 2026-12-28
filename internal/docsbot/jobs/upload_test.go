package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
)

// Waiting costs the upload nothing: not an attempt, not even the last one, and no
// failure is recorded or told.
func TestUploadWorker_snoozesWithoutMarkingFailure(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want time.Duration
	}{
		{"no room for one more upload", admission.ErrBusy, 5 * time.Second},
		{"an earlier upload may still turn up", docsbot.ErrUploadSettling, docsbot.UploadSettleTime},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &revokedBackuper{err: fmt.Errorf("upload to storage: %w", tt.err)}
			notify := &spyReconnect{}
			w := &uploadWorker{svc: svc, notify: notify, log: slog.New(slog.DiscardHandler)}

			err := w.Work(t.Context(), uploadJob(3))

			var snooze *river.JobSnoozeError
			require.ErrorAs(t, err, &snooze)
			require.Equal(t, tt.want, snooze.Duration)
			require.False(t, svc.marked)
			require.Zero(t, notify.outcome+notify.reconnect)
		})
	}
}

type revokedBackuper struct {
	res    docsbot.BackupResult
	err    error
	marked bool
	reason docsbot.BackupReason
}

func (b *revokedBackuper) Backup(context.Context, docsbot.UserID, docsbot.DocumentID) (docsbot.BackupResult, error) {
	return b.res, b.err
}

func (b *revokedBackuper) MarkBackupFailed(_ context.Context, _ docsbot.UserID, _ docsbot.DocumentID, reason docsbot.BackupReason) error {
	b.marked, b.reason = true, reason
	return nil
}

// spyReconnect records which notices a worker sent. It implements the notifier
// ports of all workers; outcomeIDs keeps the documents of UploadOutcome in order.
type spyReconnect struct {
	outcome, reconnect, syncOutcome, syncDone, kept int
	outcomeIDs                                      []docsbot.DocumentID
	keptIn                                          docsbot.Provider // the cloud of the last kept-file notice
}

func (s *spyReconnect) UploadOutcome(_ context.Context, _ docsbot.UserID, id docsbot.DocumentID) error {
	s.outcome++
	s.outcomeIDs = append(s.outcomeIDs, id)
	return nil
}

func (s *spyReconnect) Reconnect(context.Context, docsbot.UserID) error {
	s.reconnect++
	return nil
}

func (s *spyReconnect) SyncOutcome(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	s.syncOutcome++
	return nil
}

func (s *spyReconnect) SyncDone(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	s.syncDone++
	return nil
}

func (s *spyReconnect) RemoteKept(_ context.Context, _ docsbot.UserID, p docsbot.Provider) error {
	s.kept++
	s.keptIn = p
	return nil
}

// A revoked Drive grant (the mapped error of gdriveStorage.Upload) is terminal:
// the document is marked failed, the user is told, asked to reconnect, and the
// job is not retried. Detecting a file deleted or renamed in Drive needs a new
// Drive call and is deferred.
func TestUploadWorker_revokedAsksToReconnect(t *testing.T) {
	svc := &revokedBackuper{err: docsbot.ErrStorageRevoked}
	notify := &spyReconnect{}
	w := &uploadWorker{svc: svc, notify: notify, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	job := &river.Job[UploadDocumentArgs]{
		JobRow: &rivertype.JobRow{ID: 1, Attempt: 1, MaxAttempts: 3},
		Args:   UploadDocumentArgs{UserID: "u", DocumentID: "d"},
	}

	require.NoError(t, w.Work(t.Context(), job), "revoked is terminal, River must not retry")
	require.True(t, svc.marked)
	require.Equal(t, docsbot.BackupReasonRevoked, svc.reason)
	require.Equal(t, 1, notify.outcome)
	require.Equal(t, 1, notify.reconnect)
}

// A failure is classified into the stored reason: a full Drive is terminal at
// once (no reconnect prompt), the last attempt of any other error is
// "unavailable", and an earlier attempt is left to River. While a file may be in
// the cloud, that is recorded instead, and the user is still asked to reconnect.
func TestUploadWorker_failureReasons(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	const pending, uploading = docsbot.BackupPending, docsbot.BackupUploading
	unclear := func(cause error) error { return fmt.Errorf("%w: %w", docsbot.ErrUploadUnclear, cause) }
	boom := errors.New("boom")
	tests := []struct {
		name          string
		err           error
		attempt       int
		provider      docsbot.Provider
		status        docsbot.BackupStatus // the row after the attempt
		wantReason    docsbot.BackupReason
		wantRetry     bool
		wantReconnect int
	}{
		{"drive full is terminal", docsbot.ErrStorageFull, 1, google, pending, docsbot.BackupReasonQuota, false, 0},
		{"drive full, an earlier file may be there", docsbot.ErrStorageFull, 1, google, uploading, docsbot.BackupReasonUncertain, false, 0},
		{"access lost", docsbot.ErrStorageRevoked, 1, google, pending, docsbot.BackupReasonRevoked, false, 1},
		{"access lost, an earlier file may be there", docsbot.ErrStorageRevoked, 1, google, uploading, docsbot.BackupReasonUncertain, false, 1},
		{"access lost once the file was found", unclear(docsbot.ErrStorageRevoked), 1, google, uploading, docsbot.BackupReasonUncertain, false, 1},
		{"account unknown", docsbot.ErrAccountUnknown, 1, google, pending, docsbot.BackupReasonUnavailable, false, 0},
		{"account unknown, an earlier file may be there", docsbot.ErrAccountUnknown, 1, google, uploading, docsbot.BackupReasonUncertain, false, 0},
		{"unconfirmed Google file, nothing to repeat with", docsbot.ErrStorageManual, 1, google, uploading, docsbot.BackupReasonUncertain, false, 0},
		{"unconfirmed Yandex copy needs manual inspection", docsbot.ErrStorageManual, 1, yandex, pending, docsbot.BackupReasonManual, false, 0},
		{"acknowledged Yandex creation is independent", docsbot.ErrIndependentCopy, 1, yandex, pending, docsbot.BackupReasonIndependent, false, 0},
		{"last attempt is unavailable", boom, 3, google, pending, docsbot.BackupReasonUnavailable, true, 0},
		{"last attempt that may have sent the bytes is uncertain", unclear(boom), 3, google, uploading, docsbot.BackupReasonUncertain, true, 0},
		{"early attempt is retried unmarked", unclear(boom), 1, google, uploading, "", true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &revokedBackuper{err: tt.err, res: docsbot.BackupResult{Binding: &docsbot.Binding{Provider: tt.provider}, Doc: docsbot.Document{BackupStatus: tt.status}}}
			notify := &spyReconnect{}
			w := &uploadWorker{svc: svc, notify: notify, log: slog.New(slog.DiscardHandler)}

			err := w.Work(t.Context(), uploadJob(tt.attempt))
			if tt.wantRetry {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantReason, svc.reason)
			require.Equal(t, tt.wantReconnect, notify.reconnect)
		})
	}
}

type failingNotifier struct{}

func (failingNotifier) UploadOutcome(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	return errors.New("telegram is down")
}

func (failingNotifier) Reconnect(context.Context, docsbot.UserID) error {
	return errors.New("telegram is down")
}

func (failingNotifier) SyncOutcome(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	return errors.New("telegram is down")
}

func (failingNotifier) SyncDone(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	return errors.New("telegram is down")
}

func (failingNotifier) RemoteKept(context.Context, docsbot.UserID, docsbot.Provider) error {
	return errors.New("telegram is down")
}

// A failed notice is logged with ids only and never fails the job: a retry
// would repeat the upload for a message that is best-effort anyway.
func TestUploadWorker_notifyErrorIsLoggedNotReturned(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	w := &uploadWorker{svc: &revokedBackuper{err: docsbot.ErrStorageRevoked}, notify: failingNotifier{}, log: log}
	job := &river.Job[UploadDocumentArgs]{
		JobRow: &rivertype.JobRow{ID: 1, Attempt: 1, MaxAttempts: 3},
		Args:   UploadDocumentArgs{UserID: "u1", DocumentID: "d1"},
	}

	require.NoError(t, w.Work(t.Context(), job))

	out := logs.String()
	require.Contains(t, out, "notify user failed")
	require.Contains(t, out, "notice=UploadOutcome")
	require.Contains(t, out, "notice=Reconnect")
	require.Contains(t, out, "user_id=u1")
	require.Contains(t, out, "doc_id=d1")
}

// debugJSONLog returns a logger that writes every level as JSON into the
// returned buffer. Work is called from the test goroutine, so no lock is needed.
func debugJSONLog() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

// requireNoLeaks fails when the logs carry anything that must stay out of them:
// document titles, tokens and Telegram identifiers (CLAUDE.md, hard rule 7).
func requireNoLeaks(t *testing.T, out string) {
	t.Helper()
	for _, leak := range []string{"ПаспортSECRET", "SECRET", "123:ABC", "chat_id", "tg_user_id"} {
		require.NotContains(t, out, leak)
	}
}

// secretDoc is a document whose title and file id must never reach the logs, so
// requireNoLeaks proves something.
var secretDoc = docsbot.Document{
	ID: "d1", UserID: "u1", Title: "ПаспортSECRET.pdf", TgFileID: "123:ABC",
	Category: docsbot.CatPassport, BackupStatus: docsbot.BackupBackedUp,
}

func uploadJob(attempt int) *river.Job[UploadDocumentArgs] {
	return &river.Job[UploadDocumentArgs]{
		JobRow: &rivertype.JobRow{ID: 7, Attempt: attempt, MaxAttempts: 3},
		Args:   UploadDocumentArgs{UserID: "u1", DocumentID: "d1"},
	}
}

// The worker logs each stage with ids and timings, never the document itself.
func TestUploadWorker_logsLifecycle(t *testing.T) {
	tests := []struct {
		name      string
		svc       *revokedBackuper
		wantErr   bool
		wantLevel string
		wantMsg   string
		wantAttrs []string
	}{
		{
			name:      "success",
			svc:       &revokedBackuper{res: docsbot.BackupResult{Doc: secretDoc}},
			wantLevel: "INFO",
			wantMsg:   "upload finished",
			wantAttrs: []string{`"backup_status":"backed_up"`, `"category":"passport"`, `"duration_ms"`},
		},
		{
			name:      "retry",
			svc:       &revokedBackuper{err: errors.New("telegram down")},
			wantErr:   true,
			wantLevel: "DEBUG",
			wantMsg:   "upload retry",
			wantAttrs: []string{`"attempt":1`},
		},
		{
			name:      "revoke",
			svc:       &revokedBackuper{err: docsbot.ErrStorageRevoked},
			wantLevel: "WARN",
			wantMsg:   "storage upload: access revoked",
			wantAttrs: []string{`"duration_ms"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, buf := debugJSONLog()
			w := &uploadWorker{svc: tt.svc, notify: &spyReconnect{}, log: log}

			err := w.Work(t.Context(), uploadJob(1))

			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			out := buf.String()
			require.Contains(t, out, `"msg":"upload started"`)
			require.Contains(t, out, `"level":"`+tt.wantLevel+`","msg":"`+tt.wantMsg+`"`)
			for _, attr := range append(tt.wantAttrs, `"doc_id":"d1"`, `"user_id":"u1"`, `"job_id":7`) {
				require.Contains(t, out, attr)
			}
			requireNoLeaks(t, out)
		})
	}
}

// Results that need no user-facing notice or carry a side warning.
func TestUploadWorker_resultBranches(t *testing.T) {
	tests := []struct {
		name        string
		res         docsbot.BackupResult
		wantOutcome int
		wantLog     string
		notWantLog  string
	}{
		{"nothing to do stays silent", docsbot.BackupResult{Noop: true}, 0, `"msg":"upload noop"`, `"msg":"upload finished"`},
		{"too large still updates the status line", docsbot.BackupResult{Doc: docsbot.Document{BackupStatus: docsbot.BackupTooLarge}}, 1, `"backup_status":"too_large"`, ""},
		{"orphan trash failure is logged and the upload still ends", docsbot.BackupResult{Doc: secretDoc, OrphanTrashErr: errors.New("drive 500")}, 1, `"msg":"trash orphan remote file failed"`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, buf := debugJSONLog()
			notify := &spyReconnect{}
			w := &uploadWorker{svc: &revokedBackuper{res: tt.res}, notify: notify, log: log}

			require.NoError(t, w.Work(t.Context(), uploadJob(1)))

			require.Equal(t, tt.wantOutcome, notify.outcome)
			out := buf.String()
			require.Contains(t, out, tt.wantLog)
			if tt.notWantLog != "" {
				require.NotContains(t, out, tt.notWantLog)
			}
			requireNoLeaks(t, out)
		})
	}
}

func (*revokedBackuper) LockCloudWork(ctx context.Context, _ docsbot.UserID, _ docsbot.DocumentID) (context.Context, func(), error) {
	return ctx, func() {}, nil
}
