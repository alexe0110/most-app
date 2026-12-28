package docsbot_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// lastUpload keeps the last upload it was asked for and may cancel the job in
// the middle of it.
type lastUpload struct {
	docsbottest.FakeStorage
	in     docsbot.StorageUpload
	cancel context.CancelFunc
}

func (d *lastUpload) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	d.in = in
	if d.cancel != nil {
		d.cancel()
	}
	return d.FakeStorage.Upload(ctx, user, in)
}

// strictRepo writes a status only while ctx is alive, as the database does, and
// none at all once it is down.
type strictRepo struct {
	*docsbottest.FakeRepo
	down error
}

func (r strictRepo) SetBackupStatus(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, s docsbot.BackupStatus) error {
	if err := cmp.Or(ctx.Err(), r.down); err != nil {
		return err
	}
	return r.FakeRepo.SetBackupStatus(ctx, user, id, s)
}

// uploading means «a file may have been sent»: an attempt that sent nothing does
// not leave it behind, one that may have starts the wait before the next send, and
// a repeat that did neither changes nothing.
func TestService_Backup_failedAttempt(t *testing.T) {
	const pending, uploading = docsbot.BackupPending, docsbot.BackupUploading
	boom := errors.New("boom")
	unclear := func(cause error) error { return fmt.Errorf("%w: %w", docsbot.ErrUploadUnclear, cause) }
	tests := []struct {
		name       string
		from       docsbot.BackupStatus
		age        time.Duration // since the last update of the document
		uploadErr  error         // nil: the file is stored, but that cannot be recorded
		canceled   bool          // the job, during the upload
		down       error         // the database, once the upload has failed
		findOnly   bool          // what the storage is asked for
		wantErr    error
		wantStatus docsbot.BackupStatus
		wantWait   bool // the wait before the next send starts now
	}{
		{name: "nothing sent", from: pending, uploadErr: boom, wantErr: boom, wantStatus: pending},
		{name: "nothing sent, job canceled", from: pending, uploadErr: context.Canceled, canceled: true, wantErr: context.Canceled, wantStatus: pending},
		{name: "access lost before anything was sent", from: pending, uploadErr: docsbot.ErrStorageRevoked, wantErr: docsbot.ErrStorageRevoked, wantStatus: pending},
		{name: "answer lost", from: pending, age: time.Hour, uploadErr: unclear(boom), wantErr: boom, wantStatus: uploading, wantWait: true},
		{name: "answer lost, job canceled", from: pending, age: time.Hour, uploadErr: unclear(context.Canceled), canceled: true,
			wantErr: context.Canceled, wantStatus: uploading, wantWait: true},
		{name: "answer lost, which cannot be recorded: the job waits", from: pending, uploadErr: unclear(boom), down: errors.New("database is down"),
			wantErr: docsbot.ErrUploadSettling, wantStatus: uploading},
		{name: "file stored, not recorded", from: pending, age: time.Hour, wantErr: docsbot.ErrUploadUnclear, wantStatus: uploading, wantWait: true},

		{name: "early repeat, not there yet", from: uploading, age: docsbot.UploadSettleTime - time.Second, uploadErr: docsbot.ErrUploadSettling, findOnly: true,
			wantErr: docsbot.ErrUploadSettling, wantStatus: uploading},
		{name: "early repeat, no access to look", from: uploading, age: time.Second, uploadErr: docsbot.ErrStorageRevoked, findOnly: true,
			wantErr: docsbot.ErrStorageRevoked, wantStatus: uploading},
		{name: "early repeat, found but not placed", from: uploading, age: time.Second, uploadErr: unclear(docsbot.ErrStorageRevoked), findOnly: true,
			wantErr: docsbot.ErrStorageRevoked, wantStatus: uploading, wantWait: true},
		{name: "repeat after the wait, nothing sent", from: uploading, age: docsbot.UploadSettleTime, uploadErr: boom, wantErr: boom, wantStatus: uploading},
		{name: "repeat after the wait, answer lost again", from: uploading, age: docsbot.UploadSettleTime, uploadErr: unclear(boom),
			wantErr: boom, wantStatus: uploading, wantWait: true},
		{name: "repeat after a crash", from: uploading, age: 24 * time.Hour, uploadErr: boom, wantErr: boom, wantStatus: uploading},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				repo := docsbottest.NewFakeRepo()
				doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, TgFileID: "tg", BackupStatus: tt.from})
				before := time.Now().Add(-tt.age)
				repo.Updated = map[docsbot.DocumentID]time.Time{doc.ID: before}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				storage := &lastUpload{FakeStorage: docsbottest.FakeStorage{UploadErr: tt.uploadErr}}
				if tt.canceled {
					storage.cancel = cancel
				}
				syncs := &flakySyncs{FakeSyncs: &docsbottest.FakeSyncs{Repo: repo}, failMarks: 1}
				svc := docsbottest.NewService(strictRepo{repo, tt.down}, storage, docsbottest.FakeFiles{Data: []byte("x")}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

				res, err := svc.Backup(ctx, user, doc.ID)

				require.ErrorIs(t, err, tt.wantErr)
				require.Equal(t, tt.findOnly, storage.in.FindOnly)
				require.Equal(t, tt.wantStatus, repo.Docs[doc.ID].BackupStatus)
				require.Equal(t, tt.wantStatus, res.Doc.BackupStatus, "what the reason is decided by")
				require.Equal(t, errors.Is(tt.uploadErr, docsbot.ErrUploadSettling) || tt.down != nil, errors.Is(err, docsbot.ErrUploadSettling))
				if tt.from == uploading || tt.wantWait || tt.down != nil {
					want := before
					if tt.wantWait {
						want = time.Now()
					}
					require.Equal(t, want, repo.Updated[doc.ID])
				}
			})
		})
	}
}

// Once a file may be in the cloud, that is what is recorded, whatever ended the
// upload; an attempt that sent nothing keeps its own reason.
func TestGiveUpReason(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	for _, cause := range []docsbot.BackupReason{docsbot.BackupReasonUnavailable, docsbot.BackupReasonRevoked, docsbot.BackupReasonQuota} {
		for _, tt := range []struct {
			status   docsbot.BackupStatus
			provider docsbot.Provider
			want     docsbot.BackupReason
		}{
			{docsbot.BackupPending, google, cause},
			{docsbot.BackupPending, yandex, cause},
			{docsbot.BackupUploading, google, docsbot.BackupReasonUncertain},
			{docsbot.BackupUploading, yandex, docsbot.BackupReasonManual},
		} {
			t.Run(fmt.Sprintf("%s/%s/%s", cause, tt.status, tt.provider), func(t *testing.T) {
				require.Equal(t, tt.want, docsbot.GiveUpReason(docsbot.Document{BackupStatus: tt.status}, tt.provider, cause))
			})
		}
	}
}

// A document of unknown outcome is repeated only to Google Drive, by every retry
// alike, and stays «maybe there» while it waits. A late retry may send the file
// right after looking for it, an early one waits.
func TestService_retriesOfAnUnknownOutcome(t *testing.T) {
	retries := []struct {
		name string
		do   func(*docsbot.Service, docsbot.Document) (bool, error)
	}{
		{"its card", func(s *docsbot.Service, d docsbot.Document) (bool, error) {
			err := s.RetryBackup(t.Context(), user, d.ID, docsbot.CardMessage{})
			return err == nil, err
		}},
		{"its status message", func(s *docsbot.Service, d docsbot.Document) (bool, error) {
			n, err := s.RetryStatusFailed(t.Context(), user, d.StatusMessageID)
			return n > 0, err
		}},
		{"all failed uploads", func(s *docsbot.Service, _ docsbot.Document) (bool, error) {
			_, ok, err := s.RetryFailed(t.Context(), user, 1, 2)
			return ok, err
		}},
		{"everything not uploaded", func(s *docsbot.Service, _ docsbot.Document) (bool, error) {
			_, ok, err := s.TransferSaved(t.Context(), user, 1, 2)
			return ok, err
		}},
	}
	tests := []struct {
		name    string
		chosen  docsbot.Provider
		age     time.Duration // since the failure
		wantAge time.Duration // of the claimed document, for the wait
		queued  bool
		cardErr error
	}{
		{"Google Drive, long after", docsbot.ProviderGoogle, time.Hour, docsbot.UploadSettleTime, true, nil},
		{"Google Drive, at once", docsbot.ProviderGoogle, time.Second, time.Second, true, nil},
		{"Yandex Disk", docsbot.ProviderYandex, time.Hour, time.Hour, false, docsbot.ErrCloudNotReady},
	}
	for _, tt := range tests {
		for i, retry := range retries {
			t.Run(tt.name+"/"+retry.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					cloud := docsbottest.FakeStorage{IsConnected: true}
					svc, repo := docsbottest.NewCloudsDeps(docsbottest.TwoClouds(cloud, cloud))
					repo.Chosen = tt.chosen
					sm, err := repo.Status.Create(t.Context(), user, 1, 1, docsbot.StatusBatch)
					require.NoError(t, err)
					doc := repo.Seed(docsbot.Document{
						UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, StatusMessageID: sm.ID,
						BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonUncertain,
					})
					repo.Updated = map[docsbot.DocumentID]time.Time{doc.ID: time.Now().Add(-tt.age)}

					queued, err := retry.do(svc, doc)

					if i == 0 && tt.cardErr != nil {
						require.ErrorIs(t, err, tt.cardErr)
					} else {
						require.NoError(t, err)
					}
					require.Equal(t, tt.queued, queued)
					got := repo.Docs[doc.ID]
					require.Equal(t, tt.wantAge, time.Since(repo.Updated[doc.ID]))
					if tt.queued {
						require.Equal(t, docsbot.BackupUploading, got.BackupStatus)
						require.Empty(t, got.BackupReason)
						return
					}
					require.Equal(t, docsbot.BackupFailed, got.BackupStatus)
					require.Equal(t, docsbot.BackupReasonUncertain, got.BackupReason)
				})
			})
		}
	}
}
