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

func TestService_race_doubleTapReplaceQueuesOneSync(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.TgFileID, d.TgFileUniqueID = "tg-cur", "uniq-cur" })
	svc, syncs := syncService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{})
	in := docsbot.IncomingFile{FileID: "tg-new", FileUniqueID: "uniq-new", MIME: "application/pdf"}

	parallel(6, func(int) {
		rep, err := svc.ReplaceContent(t.Context(), user, doc.ID, in)
		require.NoError(t, err)
		switch rep.(type) {
		case docsbot.Replaced, docsbot.ReplaceBusy:
		default:
			t.Errorf("unexpected reply %T", rep)
		}
	})

	got := repo.Docs[doc.ID]
	require.Equal(t, "tg-new", got.TgFileID)
	require.Equal(t, 1, got.MetaVersion, "swapped exactly once")
	require.Len(t, syncs.Jobs, 1)
}

func TestService_ReplaceContent(t *testing.T) {
	newFile := docsbot.IncomingFile{FileID: "tg-new", FileUniqueID: "uniq-new", FileSize: 99, MIME: "application/pdf"}

	tests := []struct {
		name       string
		mod        func(d *docsbot.Document)
		noDrive    bool // Drive is not connected
		seedOther  bool // another saved document already has the new file
		in         docsbot.IncomingFile
		wantReply  func(t *testing.T, rep docsbot.Reply, doc docsbot.Document)
		wantErr    error
		wantFile   string // TgFileID of the document afterwards
		wantJobs   int
		wantDirty  bool
		wantSync   docsbot.SyncStatus
		wantMetaUp bool
		wantKind   docsbot.Kind // "" skips the check
	}{
		{
			name: "backed up: swapped and sync queued", in: newFile,
			wantReply: wantReplaced, wantFile: "tg-new", wantJobs: 1, wantDirty: true,
			wantSync: docsbot.SyncPending, wantMetaUp: true,
		},
		{
			name: "backed up but drive disconnected: row only, no sync", in: newFile, noDrive: true,
			wantReply: wantReplaced, wantFile: "tg-new", wantSync: docsbot.SyncOK, wantMetaUp: true,
		},
		{
			name: "backed up to another cloud: row only, the remote file stays", in: newFile,
			mod:       inYandex,
			wantReply: wantReplaced, wantFile: "tg-new", wantSync: docsbot.SyncOK, wantMetaUp: true,
		},
		{
			name: "photo replaced by a pdf changes the kind", in: docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "tg-new", FileUniqueID: "uniq-new", MIME: "application/pdf"},
			mod:       func(d *docsbot.Document) { d.Kind, d.MIME = docsbot.KindPhoto, "image/jpeg" },
			wantReply: wantReplaced, wantFile: "tg-new", wantJobs: 1, wantDirty: true, wantSync: docsbot.SyncPending, wantMetaUp: true,
			wantKind: docsbot.KindDocument,
		},
		{
			name: "not on drive: database only", in: newFile,
			mod:       func(d *docsbot.Document) { d.BackupStatus, d.RemoteID = docsbot.BackupNone, "" },
			wantReply: wantReplaced, wantFile: "tg-new", wantSync: docsbot.SyncOK, wantMetaUp: true,
		},
		{
			name: "failed upload: database only", in: newFile,
			mod:       func(d *docsbot.Document) { d.BackupStatus, d.RemoteID = docsbot.BackupFailed, "" },
			wantReply: wantReplaced, wantFile: "tg-new", wantSync: docsbot.SyncOK, wantMetaUp: true,
		},
		{
			name: "too large: database only", in: newFile,
			mod:       func(d *docsbot.Document) { d.BackupStatus, d.RemoteID = docsbot.BackupTooLarge, "" },
			wantReply: wantReplaced, wantFile: "tg-new", wantSync: docsbot.SyncOK, wantMetaUp: true,
		},
		{
			name: "still pending (no category yet): file swapped, stays pending", in: newFile,
			mod: func(d *docsbot.Document) {
				d.Status, d.Category, d.BackupStatus, d.RemoteID = docsbot.StatusPending, "", docsbot.BackupNone, ""
			},
			wantReply: wantReplaced, wantFile: "tg-new", wantSync: docsbot.SyncOK, wantMetaUp: true,
		},
		{
			name: "same file as current: unchanged", in: docsbot.IncomingFile{FileID: "other-id", FileUniqueID: "uniq-cur"},
			wantReply: wantReplaced, wantFile: "tg-cur", wantSync: docsbot.SyncOK,
		},
		{
			name: "another document has the file", in: newFile, seedOther: true,
			wantReply: func(t *testing.T, rep docsbot.Reply, _ docsbot.Document) {
				got, ok := rep.(docsbot.AlreadySaved)
				require.True(t, ok, "%T", rep)
				require.Equal(t, "Другой", got.Doc.Title)
			},
			wantFile: "tg-cur", wantSync: docsbot.SyncOK,
		},
		{
			name: "uploading is busy", in: newFile,
			mod:       func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupUploading },
			wantReply: wantReply[docsbot.ReplaceBusy], wantFile: "tg-cur", wantSync: docsbot.SyncOK,
		},
		{
			name: "upload queued is busy", in: newFile,
			mod:       func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupPending },
			wantReply: wantReply[docsbot.ReplaceBusy], wantFile: "tg-cur", wantSync: docsbot.SyncOK,
		},
		{
			name: "sync in flight is busy", in: newFile,
			mod:       func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending },
			wantReply: wantReply[docsbot.ReplaceBusy], wantFile: "tg-cur", wantSync: docsbot.SyncPending,
		},
		{
			name: "drive file missing", in: newFile,
			mod: func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing },
			wantReply: func(t *testing.T, rep docsbot.Reply, _ docsbot.Document) {
				require.Equal(t, docsbot.ReplaceMissing{Provider: docsbot.ProviderGoogle}, rep, "names the cloud the file was in")
			},
			wantFile: "tg-cur", wantSync: docsbot.SyncMissing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, func(d *docsbot.Document) {
				d.TgFileID, d.TgFileUniqueID = "tg-cur", "uniq-cur"
				if tt.mod != nil {
					tt.mod(d)
				}
			})
			if tt.seedOther {
				repo.Seed(docsbot.Document{
					UserID: user, Status: docsbot.StatusSaved, Title: "Другой", TgFileID: "o", TgFileUniqueID: tt.in.FileUniqueID,
				})
			}
			svc, syncs := syncService(repo, docsbottest.FakeStorage{IsConnected: !tt.noDrive}, docsbottest.FakeFiles{})

			rep, err := svc.ReplaceContent(t.Context(), user, doc.ID, tt.in)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				tt.wantReply(t, rep, doc)
			}
			got := repo.Docs[doc.ID]
			require.Equal(t, tt.wantFile, got.TgFileID)
			require.Equal(t, tt.wantSync, got.SyncStatus)
			require.Equal(t, tt.wantDirty, got.ContentDirty)
			if tt.wantKind != "" {
				require.Equal(t, tt.wantKind, got.Kind)
			}
			require.Len(t, syncs.Jobs, tt.wantJobs)
			require.Equal(t, doc.Title, got.Title, "title never changes")
			require.Equal(t, doc.Category, got.Category, "category never changes")
			require.Equal(t, doc.Status, got.Status, "status never changes")
			if tt.wantMetaUp {
				require.Equal(t, doc.MetaVersion+1, got.MetaVersion)
			} else {
				require.Equal(t, doc.MetaVersion, got.MetaVersion)
			}
		})
	}
}

func wantReplaced(t *testing.T, rep docsbot.Reply, doc docsbot.Document) {
	t.Helper()
	got, ok := rep.(docsbot.Replaced)
	require.True(t, ok, "%T", rep)
	require.Equal(t, doc.ID, got.Doc.ID)
}

// wantReply checks the reply is of type T.
func wantReply[T docsbot.Reply](t *testing.T, rep docsbot.Reply, _ docsbot.Document) {
	t.Helper()
	require.IsType(t, *new(T), rep)
}

// racingSyncs makes ReplaceContent lose the unique-constraint race against a
// save of the same file that lands in between.
type racingSyncs struct {
	*docsbottest.FakeSyncs
	repo *docsbottest.FakeRepo
}

func (s racingSyncs) ReplaceContent(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID, in docsbot.IncomingFile, cloud docsbot.Binding) (bool, error) {
	s.repo.Seed(docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Title: "Параллельный", TgFileID: "r", TgFileUniqueID: in.FileUniqueID,
	})
	return s.FakeSyncs.ReplaceContent(ctx, user, id, in, cloud)
}

func TestService_ReplaceContent_raceBecomesAlreadySaved(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.TgFileID, d.TgFileUniqueID = "tg-cur", "uniq-cur" })
	syncs := racingSyncs{FakeSyncs: &docsbottest.FakeSyncs{Repo: repo}, repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

	rep, err := svc.ReplaceContent(t.Context(), user, doc.ID, docsbot.IncomingFile{FileID: "n", FileUniqueID: "uniq-new"})

	require.NoError(t, err)
	got, ok := rep.(docsbot.AlreadySaved)
	require.True(t, ok, "%T", rep)
	require.Equal(t, "Параллельный", got.Doc.Title)
	require.Equal(t, "tg-cur", repo.Docs[doc.ID].TgFileID)
}

func TestService_ReplaceContent_unknownAndForeign(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, nil)
	svc, _ := syncService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{})
	in := docsbot.IncomingFile{FileID: "n", FileUniqueID: "u"}

	_, err := svc.ReplaceContent(t.Context(), user, "nope", in)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = svc.ReplaceContent(t.Context(), stranger, doc.ID, in)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
}

func TestService_ReplaceContent_storageError(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, nil)
	svc, syncs := syncService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{})
	syncs.Err = errors.New("db down")

	_, err := svc.ReplaceContent(t.Context(), user, doc.ID, docsbot.IncomingFile{FileID: "n", FileUniqueID: "u"})

	require.Error(t, err)
}

// inFlight leaves a seeded document's change as its dead worker did.
func inFlight(d *docsbot.Document) { d.SyncReason = docsbot.SyncReasonInFlight }

func TestService_SweepStuckSyncs(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		age          time.Duration
		mod          func(*docsbot.Document)
		wantRequeued int
		wantFailed   int
		wantSync     docsbot.SyncStatus
		wantReason   string
	}{
		{"fresh is left alone", 10 * time.Minute, nil, 0, 0, docsbot.SyncPending, ""},
		{"stale is requeued", time.Hour, nil, 1, 0, docsbot.SyncPending, ""},
		{"stuck for a day is failed", 24 * time.Hour, nil, 0, 1, docsbot.SyncFailed, ""},
		{"unfinished change is requeued", time.Hour, inFlight, 1, 0, docsbot.SyncPending, docsbot.SyncReasonInFlight},
		{"unfinished change stuck for a day is failed", 24 * time.Hour, inFlight, 0, 1, docsbot.SyncFailed, ""},
		{"unfinished change on Yandex Disk is left to the user", time.Hour, func(d *docsbot.Document) { inFlight(d); inYandex(d) }, 0, 1, docsbot.SyncFailed, docsbot.SyncReasonUncertain},
		{"unfinished new content is left to the user", time.Hour, func(d *docsbot.Document) { inFlight(d); d.ContentDirty = true }, 0, 1, docsbot.SyncFailed, docsbot.SyncReasonUncertain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, func(d *docsbot.Document) {
				d.SyncStatus = docsbot.SyncPending
				if tt.mod != nil {
					tt.mod(d)
				}
			})
			repo.Updated = map[docsbot.DocumentID]time.Time{doc.ID: now.Add(-tt.age)}
			syncs := &docsbottest.FakeSyncs{Repo: repo}
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs, docsbot.WithClock(func() time.Time { return now }))

			res, err := svc.SweepStuckUploads(t.Context())

			require.NoError(t, err)
			require.Equal(t, tt.wantRequeued, res.SyncsRequeued)
			require.Equal(t, tt.wantFailed, res.SyncsFailed)
			require.Len(t, syncs.Jobs, tt.wantRequeued)
			require.Equal(t, tt.wantSync, repo.Docs[doc.ID].SyncStatus)
			require.Equal(t, tt.wantReason, repo.Docs[doc.ID].SyncReason)
		})
	}
}

func TestService_Backup_orphanTrashFailureIsReported(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "a",
		BackupStatus: docsbot.BackupPending, TgFileID: "tg-1",
	})
	boom := errors.New("drive down")
	storage := renamingDrive{
		FakeStorage: docsbottest.FakeStorage{IsConnected: true, UploadFile: docsbot.RemoteFile{ID: "remote-9"}, TrashErr: boom},
		onUpload:    func() { _ = repo.DeleteDocument(t.Context(), user, doc.ID) },
	}
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{Data: []byte("x")}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	res, err := svc.Backup(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.True(t, res.Noop)
	require.ErrorIs(t, res.OrphanTrashErr, boom)
}
