package docsbot_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// renamedDuringUpload renames the document while its file uploads.
type renamedDuringUpload struct {
	docsbottest.FakeStorage
	repo  *docsbottest.FakeRepo
	id    docsbot.DocumentID
	title string
}

func (d renamedDuringUpload) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	if d.title != "" {
		_ = d.repo.SetTitle(ctx, user, d.id, d.title)
	}
	return d.FakeStorage.Upload(ctx, user, in)
}

func TestService_Backup_syncQueuedExactlyWhenVersionChanged(t *testing.T) {
	tests := []struct {
		name     string
		rename   string
		wantJobs int
	}{
		{"no change while uploading", "", 0},
		{"renamed while uploading", "Новое", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(docsbot.Document{
				UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Старое", Kind: docsbot.KindDocument,
				BackupStatus: docsbot.BackupPending, TgFileID: "tg-1", MIME: "application/pdf",
			})
			syncs := &docsbottest.FakeSyncs{Repo: repo}
			storage := renamedDuringUpload{
				FakeStorage: docsbottest.FakeStorage{IsConnected: true, UploadFile: docsbot.RemoteFile{ID: "remote-1"}},
				repo:        repo, id: doc.ID, title: tt.rename,
			}
			svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

			res, err := svc.Backup(t.Context(), user, doc.ID)

			require.NoError(t, err)
			require.Equal(t, docsbot.BackupBackedUp, repo.Docs[doc.ID].BackupStatus)
			require.Len(t, syncs.Jobs, tt.wantJobs)
			if tt.wantJobs > 0 {
				require.Equal(t, docsbot.SyncPending, res.Doc.SyncStatus)
			}
		})
	}
}

// flakySyncs fails the first MarkBackedUp calls, like a worker dying after the
// Drive upload but before the result is saved.
type flakySyncs struct {
	*docsbottest.FakeSyncs
	failMarks int
}

func (s *flakySyncs) MarkBackedUp(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, up docsbot.BackedUp) (bool, error) {
	if s.failMarks > 0 {
		s.failMarks--
		return false, errors.New("db down")
	}
	return s.FakeSyncs.MarkBackedUp(ctx, user, id, up)
}

// idempotentDrive emulates Drive appProperties idempotency: a repeated upload
// for the same DocID returns the file created the first time.
type idempotentDrive struct {
	docsbottest.FakeStorage
	files map[string]docsbot.RemoteFile
	docs  []string // DocID of every Upload call
}

func (d *idempotentDrive) Upload(_ context.Context, _ docsbot.UserID, up docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	d.docs = append(d.docs, up.DocID)
	if f, ok := d.files[up.DocID]; ok {
		return f, nil
	}
	f := docsbot.RemoteFile{ID: "drv-" + up.DocID}
	d.files[up.DocID] = f
	return f, nil
}

// Scenario: the upload reached Drive but MarkBackedUp failed; the retry must
// send the same DocID, so Drive returns the same file (no second copy).
func TestService_Backup_retryAfterLostResultReusesDocID(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	syncs := &flakySyncs{FakeSyncs: &docsbottest.FakeSyncs{Repo: repo}, failMarks: 1}
	doc := repo.Seed(docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatPassport, Title: "t", TgFileID: "tg",
	})
	storage := &idempotentDrive{files: map[string]docsbot.RemoteFile{}}
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{Data: []byte("x")}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

	_, err := svc.Backup(t.Context(), user, doc.ID)
	require.Error(t, err)
	require.Equal(t, docsbot.BackupUploading, repo.Docs[doc.ID].BackupStatus)

	res, err := svc.Backup(t.Context(), user, doc.ID)
	require.NoError(t, err)
	require.False(t, res.Noop)
	require.Equal(t, docsbot.BackupBackedUp, repo.Docs[doc.ID].BackupStatus)
	require.Equal(t, "drv-"+string(doc.ID), repo.Docs[doc.ID].RemoteID)
	require.Equal(t, []string{string(doc.ID), string(doc.ID)}, storage.docs)
	require.Len(t, storage.files, 1, "one file on Drive for one document")
}

func TestService_Backup_contextCanceledIsRetryable(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatPassport, TgFileID: "tg"})
	var uploads int
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{Uploads: &uploads, UploadErr: context.Canceled}, docsbottest.FakeFiles{Data: []byte("x")}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	_, err := svc.Backup(t.Context(), user, doc.ID)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, docsbot.BackupUploading, repo.Docs[doc.ID].BackupStatus, "left for the retry or the sweeper")
}

func TestService_SweepStuckUploads_thresholds(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		age        time.Duration
		wantFound  int
		wantFailed bool
	}{
		{name: "exactly 30m is not stuck yet", age: 30 * time.Minute},
		{name: "just over 30m is requeued", age: 30*time.Minute + time.Second, wantFound: 1},
		{name: "just under 24h is requeued", age: 24*time.Hour - time.Second, wantFound: 1},
		{name: "exactly 24h is failed", age: 24 * time.Hour, wantFound: 1, wantFailed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
			repo.Updated = map[docsbot.DocumentID]time.Time{doc.ID: now.Add(-tt.age)}
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo}, docsbot.WithClock(func() time.Time { return now }))

			res, err := svc.SweepStuckUploads(t.Context())
			require.NoError(t, err)
			require.Equal(t, tt.wantFound, res.Found)
			require.Equal(t, tt.wantFailed, len(res.Failed) == 1)
		})
	}
}

// failingRequeue fails every RequeueUpload.
type failingRequeue struct{ *docsbottest.FakeUploads }

func (failingRequeue) RequeueUpload(context.Context, docsbot.UserID, docsbot.DocumentID) error {
	return errors.New("queue down")
}

func TestService_SweepStuckUploads_requeueErrorIsReturned(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupUploading})
	repo.Updated = map[docsbot.DocumentID]time.Time{doc.ID: now.Add(-time.Hour)}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, failingRequeue{&docsbottest.FakeUploads{Repo: repo}}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo}, docsbot.WithClock(func() time.Time { return now }))

	res, err := svc.SweepStuckUploads(t.Context())
	require.Error(t, err)
	require.Equal(t, 1, res.Found)
	require.Zero(t, res.Requeued)
	require.Equal(t, docsbot.BackupUploading, repo.Docs[doc.ID].BackupStatus, "document untouched, next run retries")
}

func TestService_MarkBackupFailed_ignoresForeignDocument(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupUploading})
	svc, _ := edgeService(repo, docsbottest.FakeStorage{})

	require.NoError(t, svc.MarkBackupFailed(t.Context(), stranger, doc.ID, docsbot.BackupReasonQuota))
	require.Equal(t, docsbot.BackupUploading, repo.Docs[doc.ID].BackupStatus)
}

func TestService_Backup_missingDocumentIsNoop(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	var uploads int
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{Uploads: &uploads}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	res, err := svc.Backup(t.Context(), user, "missing")
	require.NoError(t, err)
	require.Equal(t, docsbot.BackupResult{Noop: true}, res)
	require.Zero(t, uploads)
}

func TestService_Backup(t *testing.T) {
	errBoom := errors.New("boom")
	tests := []struct {
		name         string
		backup       docsbot.BackupStatus
		files        docsbottest.FakeFiles
		storage      docsbottest.FakeStorage // Google, the chosen cloud; Yandex is never called
		wantErr      error
		wantTooLarge bool
		wantNoop     bool
		wantStatus   docsbot.BackupStatus
		wantFileID   string
		wantProvider docsbot.Provider
		wantDownload int
		wantUpload   int
	}{
		{
			name:       "success",
			files:      docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"},
			storage:    docsbottest.FakeStorage{UploadFile: docsbot.RemoteFile{ID: "drv-1"}},
			wantStatus: docsbot.BackupBackedUp, wantFileID: "drv-1", wantProvider: docsbot.ProviderGoogle, wantDownload: 1, wantUpload: 1,
		},
		{
			name:         "too large stays in telegram",
			files:        docsbottest.FakeFiles{Err: docsbot.ErrFileTooLarge},
			wantTooLarge: true, wantStatus: docsbot.BackupTooLarge, wantDownload: 1,
		},
		{
			name:    "revoked grant is terminal",
			files:   docsbottest.FakeFiles{Data: []byte("x")},
			storage: docsbottest.FakeStorage{UploadErr: docsbot.ErrStorageRevoked},
			wantErr: docsbot.ErrStorageRevoked, wantStatus: docsbot.BackupUploading, wantDownload: 1, wantUpload: 1,
		},
		{
			name:    "full drive is terminal",
			files:   docsbottest.FakeFiles{Data: []byte("x")},
			storage: docsbottest.FakeStorage{UploadErr: docsbot.ErrStorageFull},
			wantErr: docsbot.ErrStorageFull, wantStatus: docsbot.BackupUploading, wantDownload: 1, wantUpload: 1,
		},
		{
			name:    "transient upload error is retryable",
			files:   docsbottest.FakeFiles{Data: []byte("x")},
			storage: docsbottest.FakeStorage{UploadErr: errBoom},
			wantErr: errBoom, wantStatus: docsbot.BackupUploading, wantDownload: 1, wantUpload: 1,
		},
		{
			name:    "transient download error is retryable",
			files:   docsbottest.FakeFiles{Err: errBoom},
			wantErr: errBoom, wantStatus: docsbot.BackupUploading, wantDownload: 1,
		},
		{
			name:       "already backed up is a no-op",
			backup:     docsbot.BackupBackedUp,
			wantNoop:   true,
			wantStatus: docsbot.BackupBackedUp,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(docsbot.Document{
				UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatPassport,
				Title: "Паспорт", TgFileID: "tg-1", BackupStatus: tt.backup,
			})
			var downloads, uploads int
			tt.files.Downloads, tt.storage.Uploads = &downloads, &uploads
			syncs := &docsbottest.FakeSyncs{Repo: repo}
			svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(tt.storage, docsbottest.Untouched{}), docsbottest.Ports{
				Files: tt.files, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: syncs,
			})

			res, err := svc.Backup(t.Context(), user, doc.ID)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.wantTooLarge, res.TooLarge)
				require.Equal(t, tt.wantNoop, res.Noop)
				require.Equal(t, tt.wantStatus, res.Doc.BackupStatus)
				require.Equal(t, tt.wantFileID, res.Doc.RemoteID)
			}
			require.Equal(t, tt.wantStatus, repo.Docs[doc.ID].BackupStatus)
			require.Equal(t, tt.wantFileID, repo.Docs[doc.ID].RemoteID)
			require.Equal(t, tt.wantProvider, repo.Docs[doc.ID].BackupProvider)
			require.Equal(t, tt.wantDownload, downloads)
			require.Equal(t, tt.wantUpload, uploads)
		})
	}
}

// With no cloud to upload to the document stays in Telegram, silently.
func TestService_Backup_noCloudFinishesSilently(t *testing.T) {
	tests := []struct {
		name       string
		chosen     docsbot.Provider
		wantUpload int
	}{
		{"user disconnected mid-upload", docsbot.ProviderGoogle, 1},
		{"no chosen cloud", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			repo.Chosen = tt.chosen
			doc := repo.Seed(docsbot.Document{
				UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatPassport,
				TgFileID: "tg-1", BackupStatus: docsbot.BackupPending,
			})
			var uploads int
			storage := docsbottest.FakeStorage{UploadErr: docsbot.ErrStorageDisconnected, Uploads: &uploads}
			svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{Data: []byte("x")}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

			res, err := svc.Backup(t.Context(), user, doc.ID)
			require.NoError(t, err)
			require.True(t, res.Noop)
			require.Equal(t, docsbot.BackupNone, repo.Docs[doc.ID].BackupStatus)
			require.Equal(t, tt.wantUpload, uploads)
		})
	}
}

func TestService_MarkBackupFailed(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupUploading})
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	require.NoError(t, svc.MarkBackupFailed(t.Context(), user, doc.ID, docsbot.BackupReasonQuota))
	require.Equal(t, docsbot.BackupFailed, repo.Docs[doc.ID].BackupStatus)
	require.Equal(t, docsbot.BackupReasonQuota, repo.Docs[doc.ID].BackupReason)

	// Any later status change clears the reason.
	require.NoError(t, repo.SetBackupStatus(t.Context(), user, doc.ID, docsbot.BackupPending))
	require.Empty(t, repo.Docs[doc.ID].BackupReason)
}

func TestService_SweepStuckUploads(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		age          time.Duration
		backup       docsbot.BackupStatus
		wantFound    int
		wantRequeued int
		wantFailed   bool
		wantStatus   docsbot.BackupStatus
	}{
		{name: "stale uploading is requeued", age: time.Hour, backup: docsbot.BackupUploading, wantFound: 1, wantRequeued: 1, wantStatus: docsbot.BackupUploading},
		{name: "stale pending is requeued", age: 31 * time.Minute, backup: docsbot.BackupPending, wantFound: 1, wantRequeued: 1, wantStatus: docsbot.BackupPending},
		{name: "older than a day is failed", age: 25 * time.Hour, backup: docsbot.BackupUploading, wantFound: 1, wantFailed: true, wantStatus: docsbot.BackupFailed},
		{name: "fresh is skipped", age: 10 * time.Minute, backup: docsbot.BackupUploading, wantStatus: docsbot.BackupUploading},
		{name: "backed up is skipped", age: 25 * time.Hour, backup: docsbot.BackupBackedUp, wantStatus: docsbot.BackupBackedUp},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: tt.backup})
			// The fake has no updated_at column; tests set it here.
			repo.Updated = map[docsbot.DocumentID]time.Time{doc.ID: now.Add(-tt.age)}
			uploads := &docsbottest.FakeUploads{Repo: repo}
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo}, docsbot.WithClock(func() time.Time { return now }))

			res, err := svc.SweepStuckUploads(t.Context())
			require.NoError(t, err)
			require.Equal(t, tt.wantFound, res.Found)
			require.Equal(t, tt.wantRequeued, res.Requeued)
			require.Equal(t, tt.wantFailed, len(res.Failed) == 1)
			require.Equal(t, tt.wantStatus, repo.Docs[doc.ID].BackupStatus)
			if tt.wantRequeued == 1 {
				require.Equal(t, []docsbot.DocumentID{doc.ID}, uploads.Requeued)
			} else {
				require.Empty(t, uploads.Requeued)
			}
			if tt.wantFailed {
				require.Equal(t, docsbot.BackupReasonUnavailable, repo.Docs[doc.ID].BackupReason)
				require.Equal(t, doc.ID, res.Failed[0].ID)
				require.Equal(t, user, res.Failed[0].User)
			}
		})
	}
}

type independentDisk struct {
	docsbottest.FakeStorage
	putErr       error
	puts         int
	afterPrepare func()
	duringPut    func()
}

func (d *independentDisk) PrepareUpload(_ context.Context, _ docsbot.UserID, in docsbot.StorageUpload) (docsbot.PreparedUpload, error) {
	if d.afterPrepare != nil {
		d.afterPrepare()
	}
	return docsbot.PreparedUpload{File: docsbot.RemoteFile{ID: "app:/Работа/" + in.Name}, Href: "link"}, nil
}

func (d *independentDisk) PutIndependent(_ context.Context, _ docsbot.PreparedUpload, _ docsbot.StorageUpload) error {
	d.puts++
	if d.duringPut != nil {
		d.duringPut()
	}
	return d.putErr
}

type lostIndependentResult struct {
	*docsbottest.FakeRepo
	fail bool
}

func (r *lostIndependentResult) FinishIndependent(ctx context.Context, u docsbot.UserID, id docsbot.DocumentID, result docsbot.IndependentResult) error {
	if r.fail {
		r.fail = false
		return errors.New("result persistence failed")
	}
	return r.FakeRepo.FinishIndependent(ctx, u, id, result)
}

func TestService_Backup_independentOutcomeIsDurable(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		lost bool
		want docsbot.BackupReason
	}{
		{"confirmed", docsbot.ErrIndependentCopy, false, docsbot.BackupReasonIndependent},
		{"timeout", docsbot.ErrStorageManual, false, docsbot.BackupReasonManual},
		{"acknowledgement lost before persistence", docsbot.ErrIndependentCopy, true, docsbot.BackupReasonManual},
		{"quota", docsbot.ErrStorageFull, false, docsbot.BackupReasonQuota},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &lostIndependentResult{FakeRepo: docsbottest.NewFakeRepo(), fail: tt.lost}
			repo.Chosen = docsbot.ProviderYandex
			doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending, Category: docsbot.CatWork, Title: "scan", TgFileID: "tg", MIME: "application/pdf"})
			disk := &independentDisk{FakeStorage: docsbottest.FakeStorage{IsConnected: true}, putErr: tt.err}
			svc := docsbottest.NewCloudsService(repo, docsbot.Storages{docsbot.ProviderYandex: disk}, docsbottest.Ports{
				Files: docsbottest.FakeFiles{Data: []byte("x")}, Uploads: &docsbottest.FakeUploads{Repo: repo.FakeRepo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo.FakeRepo), Syncs: &docsbottest.FakeSyncs{Repo: repo.FakeRepo},
			})
			_, err := svc.Backup(t.Context(), user, doc.ID)
			if tt.lost {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			got := repo.Docs[doc.ID]
			require.Equal(t, tt.want, got.BackupReason)
			require.Equal(t, docsbot.BackupFailed, got.BackupStatus)
			if tt.want.Manual() {
				require.Equal(t, "app:/Работа/scan.pdf", got.RemoteID)
				require.Equal(t, docsbottest.AccountA, got.BackupAccount)
				_, err = svc.Backup(t.Context(), user, doc.ID)
				require.NoError(t, err)
				require.Equal(t, 1, disk.puts)
			} else {
				require.Empty(t, got.RemoteID)
			}
		})
	}
}

func TestService_Backup_independentPreparationAndResultUseVersion(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Chosen = docsbot.ProviderYandex
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending, Category: docsbot.CatWork, Title: "scan", Kind: docsbot.KindDocument, TgFileID: "tg", MIME: "application/pdf", PageCount: 7})
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	disk := &independentDisk{FakeStorage: docsbottest.FakeStorage{IsConnected: true}, putErr: docsbot.ErrIndependentCopy}
	disk.afterPrepare = func() {
		require.NoError(t, repo.SetTitle(t.Context(), user, doc.ID, "renamed"))
		disk.afterPrepare = nil
	}
	disk.duringPut = func() {
		ok, err := syncs.ReplaceContent(t.Context(), user, doc.ID, docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "new", FileUniqueID: "new", MIME: "application/pdf", PageCount: 2}, docsbot.Binding{})
		require.NoError(t, err)
		require.True(t, ok)
	}
	svc := docsbottest.NewCloudsService(repo, docsbot.Storages{docsbot.ProviderYandex: disk}, docsbottest.Ports{
		Files: docsbottest.FakeFiles{Data: []byte("x")}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: syncs,
	})
	_, err := svc.Backup(t.Context(), user, doc.ID)
	require.ErrorIs(t, err, docsbot.ErrUploadChanged)
	require.Zero(t, disk.puts)
	require.Empty(t, repo.Docs[doc.ID].RemoteID)
	_, err = svc.Backup(t.Context(), user, doc.ID)
	require.NoError(t, err)
	require.Equal(t, 1, disk.puts)
	got := repo.Docs[doc.ID]
	require.Equal(t, "app:/Работа/renamed.pdf", got.RemoteID)
	require.Equal(t, docsbot.BackupReasonIndependent, got.BackupReason)
	require.Equal(t, 2, got.PageCount)
	require.Equal(t, "new", got.TgFileID)
	require.Empty(t, syncs.Jobs)
}
