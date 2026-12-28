package docsbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

const reservedPath = "app:/Работа/scan.pdf"

// independentDisk answers a prepared upload with putErr and a continued one with
// resumeErr, and records where each went.
type independentDisk struct {
	docsbottest.FakeStorage
	putErr, resumeErr error
	puts              int
	resumed           []string // locators
	afterPrepare      func()
	duringPut         func()
}

func (d *independentDisk) PrepareUpload(_ context.Context, _ docsbot.UserID, in docsbot.StorageUpload) (docsbot.PreparedUpload, error) {
	if d.afterPrepare != nil {
		d.afterPrepare()
	}
	return docsbot.PreparedUpload{File: docsbot.RemoteFile{ID: "app:/Работа/" + in.Name}, Href: "link"}, nil
}

func (d *independentDisk) PutIndependent(context.Context, docsbot.UserID, docsbot.PreparedUpload, docsbot.StorageUpload) error {
	d.puts++
	if d.duringPut != nil {
		d.duringPut()
	}
	return d.putErr
}

func (d *independentDisk) ResumeIndependent(_ context.Context, _ docsbot.UserID, locator string, _ docsbot.StorageUpload) error {
	d.resumed = append(d.resumed, locator)
	return d.resumeErr
}

// lostIndependentResult fails to store the first result.
type lostIndependentResult struct {
	*docsbottest.FakeRepo
	fail bool
}

var errLostResult = errors.New("result persistence failed")

func (r *lostIndependentResult) lose() error {
	if r.fail {
		r.fail = false
		return errLostResult
	}
	return nil
}

func (r *lostIndependentResult) FinishIndependent(ctx context.Context, u docsbot.UserID, id docsbot.DocumentID, result docsbot.IndependentResult) error {
	if err := r.lose(); err != nil {
		return err
	}
	return r.FakeRepo.FinishIndependent(ctx, u, id, result)
}

func (r *lostIndependentResult) ReleaseIndependent(ctx context.Context, u docsbot.UserID, id docsbot.DocumentID, locator string) error {
	if err := r.lose(); err != nil {
		return err
	}
	return r.FakeRepo.ReleaseIndependent(ctx, u, id, locator)
}

// independentEnv is a user of Yandex Disk with one document called "scan".
type independentEnv struct {
	repo *lostIndependentResult
	disk *independentDisk
	svc  *docsbot.Service
	doc  docsbot.Document
}

func newIndependentEnv(files docsbottest.FakeFiles, mod func(*docsbot.Document)) independentEnv {
	repo := &lostIndependentResult{FakeRepo: docsbottest.NewFakeRepo()}
	repo.Chosen = docsbot.ProviderYandex
	doc := docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending, Category: docsbot.CatWork,
		Title: "scan", TgFileID: "tg", MIME: "application/pdf",
	}
	if mod != nil {
		mod(&doc)
	}
	disk := &independentDisk{FakeStorage: docsbottest.FakeStorage{IsConnected: true}}
	svc := docsbottest.NewCloudsService(repo, docsbot.Storages{docsbot.ProviderYandex: disk}, docsbottest.Ports{
		Files: files, Uploads: &docsbottest.FakeUploads{Repo: repo.FakeRepo}, Folders: repo,
		Status: docsbottest.NewFakeStatus(repo.FakeRepo), Syncs: &docsbottest.FakeSyncs{Repo: repo.FakeRepo},
	})
	return independentEnv{repo: repo, disk: disk, svc: svc, doc: repo.Seed(doc)}
}

// reservedDoc is a document whose upload was sent to reservedPath without a
// known result.
func reservedDoc(d *docsbot.Document) {
	d.BackupStatus, d.BackupReason = docsbot.BackupFailed, docsbot.BackupReasonManual
	d.RemoteID, d.BackupProvider, d.BackupAccount = reservedPath, docsbot.ProviderYandex, docsbottest.AccountA
}

func TestService_Backup_independentOutcome(t *testing.T) {
	unclear := errors.New("503")
	tests := []struct {
		name       string
		put        error
		lost       bool // the result is not stored
		wantErr    error
		wantStatus docsbot.BackupStatus
		wantReason docsbot.BackupReason
		wantPath   string
	}{
		{"confirmed", docsbot.ErrIndependentCopy, false, nil, docsbot.BackupFailed, docsbot.BackupReasonIndependent, reservedPath},
		{"confirmation not stored", docsbot.ErrIndependentCopy, true, errLostResult, docsbot.BackupFailed, docsbot.BackupReasonManual, reservedPath},
		{"no space", docsbot.ErrStorageFull, false, nil, docsbot.BackupFailed, docsbot.BackupReasonQuota, ""},
		{"refused", docsbot.ErrUploadRefused, false, docsbot.ErrUploadRefused, docsbot.BackupPending, "", ""},
		{"refusal not stored", docsbot.ErrUploadRefused, true, errLostResult, docsbot.BackupFailed, docsbot.BackupReasonManual, reservedPath},
		{"unclear", unclear, false, unclear, docsbot.BackupFailed, docsbot.BackupReasonManual, reservedPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newIndependentEnv(docsbottest.FakeFiles{Data: []byte("x")}, nil)
			e.repo.fail, e.disk.putErr = tt.lost, tt.put

			res, err := e.svc.Backup(t.Context(), user, e.doc.ID)

			require.ErrorIs(t, err, tt.wantErr)
			require.NotErrorIs(t, err, docsbot.ErrStorageManual, "the worker must repeat, not give up")
			got := e.repo.Docs[e.doc.ID]
			require.Equal(t, tt.wantStatus, got.BackupStatus)
			require.Equal(t, tt.wantReason, got.BackupReason)
			require.Equal(t, tt.wantPath, got.RemoteID)
			require.Equal(t, tt.wantPath != "", got.BackupAccount == docsbottest.AccountA)
			if err == nil {
				require.Equal(t, tt.wantReason, res.Doc.BackupReason)
				require.Equal(t, tt.wantPath, res.Doc.RemoteID)
			}

			// The next delivery sends a new file only when nothing was reserved.
			e.disk.resumeErr = docsbot.ErrIndependentCopy
			if tt.wantStatus == docsbot.BackupPending {
				e.disk.putErr = docsbot.ErrIndependentCopy
			}
			if tt.wantErr == nil {
				return
			}
			_, err = e.svc.Backup(t.Context(), user, e.doc.ID)
			require.NoError(t, err)
			require.Equal(t, docsbot.BackupReasonIndependent, e.repo.Docs[e.doc.ID].BackupReason)
			require.Equal(t, reservedPath, e.repo.Docs[e.doc.ID].RemoteID)
			if tt.wantPath == "" {
				require.Equal(t, 2, e.disk.puts)
				require.Empty(t, e.disk.resumed)
			} else {
				require.Equal(t, 1, e.disk.puts)
				require.Equal(t, []string{reservedPath}, e.disk.resumed)
			}
		})
	}
}

// An upload without a known result continues at its own path, or stays for the
// user to look at. The row never leaves the reservation without an answer.
func TestService_Backup_resumesReservedUpload(t *testing.T) {
	unclear := errors.New("503")
	file := docsbottest.FakeFiles{Data: []byte("x")}
	tests := []struct {
		name       string
		mod        func(*docsbot.Document)
		repo       func(*docsbottest.FakeRepo)
		files      docsbottest.FakeFiles
		resume     error
		queued     *docsbot.CloudTarget // the generation the job was queued for
		wantErr    error
		wantReason docsbot.BackupReason
		wantResume bool
		wantNoop   bool
	}{
		{name: "confirmed", files: file, resume: docsbot.ErrIndependentCopy, wantReason: docsbot.BackupReasonIndependent, wantResume: true},
		{name: "renamed and moved meanwhile", files: file, resume: docsbot.ErrIndependentCopy, wantReason: docsbot.BackupReasonIndependent, wantResume: true,
			mod: func(d *docsbot.Document) { d.Title, d.Category, d.MetaVersion = "other", docsbot.CatPassport, 2 }},
		{name: "still unclear", files: file, resume: unclear, wantErr: unclear, wantReason: docsbot.BackupReasonManual, wantResume: true},
		{name: "another file at the path", files: file, resume: docsbot.ErrStorageManual, wantErr: docsbot.ErrStorageManual, wantReason: docsbot.BackupReasonManual, wantResume: true},
		{name: "no space for the repeat", files: file, resume: docsbot.ErrStorageFull, wantErr: docsbot.ErrStorageFull, wantReason: docsbot.BackupReasonManual, wantResume: true},
		{name: "access revoked", files: file, resume: docsbot.ErrStorageRevoked, wantErr: docsbot.ErrStorageRevoked, wantReason: docsbot.BackupReasonManual, wantResume: true},
		{name: "disconnected during the attempt", files: file, resume: docsbot.ErrStorageDisconnected, wantReason: docsbot.BackupReasonManual, wantResume: true},
		{name: "file cannot be downloaded", files: docsbottest.FakeFiles{Err: unclear}, wantErr: unclear, wantReason: docsbot.BackupReasonManual},
		{name: "file too large to compare", files: docsbottest.FakeFiles{Err: docsbot.ErrFileTooLarge}, wantErr: docsbot.ErrStorageManual, wantReason: docsbot.BackupReasonManual},
		{name: "job of an earlier connection", files: file, wantReason: docsbot.BackupReasonManual, wantNoop: true,
			queued: &docsbot.CloudTarget{Provider: docsbot.ProviderYandex, Generation: -1}},
		{name: "another account", files: file, wantReason: docsbot.BackupReasonManual, wantNoop: true,
			repo: func(r *docsbottest.FakeRepo) { r.Account = accountB }},
		{name: "account not known", files: file, wantReason: docsbot.BackupReasonManual, wantNoop: true,
			repo: func(r *docsbottest.FakeRepo) { r.Account = "" }},
		{name: "another cloud", files: file, wantReason: docsbot.BackupReasonManual, wantNoop: true,
			repo: func(r *docsbottest.FakeRepo) { r.Chosen = docsbot.ProviderGoogle }},
		{name: "a possible earlier copy has no path to look at", files: file, wantReason: docsbot.BackupReasonManual,
			mod: func(d *docsbot.Document) { d.RemoteID, d.BackupProvider, d.BackupAccount = "", "", "" }},
		{name: "already confirmed", files: file, wantReason: docsbot.BackupReasonIndependent,
			mod: func(d *docsbot.Document) { d.BackupReason = docsbot.BackupReasonIndependent }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newIndependentEnv(tt.files, func(d *docsbot.Document) {
				reservedDoc(d)
				if tt.mod != nil {
					tt.mod(d)
				}
			})
			if tt.repo != nil {
				tt.repo(e.repo.FakeRepo)
			}
			e.disk.resumeErr = tt.resume

			ctx := t.Context()
			if tt.queued != nil {
				ctx = docsbot.WithQueuedCloud(ctx, tt.queued)
			}

			res, err := e.svc.Backup(ctx, user, e.doc.ID)

			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.wantNoop, res.Noop)
			require.Zero(t, e.disk.puts, "never a new path")
			if tt.wantResume {
				require.Equal(t, []string{reservedPath}, e.disk.resumed)
			} else {
				require.Empty(t, e.disk.resumed)
			}
			want := e.doc
			want.BackupReason = tt.wantReason
			require.Equal(t, want, e.repo.Docs[e.doc.ID])

			// Giving up after the last attempt keeps the path and offers no repeat.
			require.NoError(t, e.svc.MarkBackupFailed(t.Context(), user, e.doc.ID, docsbot.BackupReasonUnavailable))
			require.Equal(t, want, e.repo.Docs[e.doc.ID])
			require.ErrorIs(t, e.svc.RetryBackup(t.Context(), user, e.doc.ID, docsbot.CardMessage{}), docsbot.ErrNotRetryable)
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
