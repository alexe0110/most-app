package docsbot_test

import (
	"cmp"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// syncService builds a Service with the sync port over repo.
// syncService wires storage as Google, the user's chosen cloud, next to a Yandex
// that must stay untouched: a document there is never synced or trashed.
func syncService(repo *docsbottest.FakeRepo, storage docsbottest.FakeStorage, files docsbottest.FakeFiles) (*docsbot.Service, *docsbottest.FakeSyncs) {
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(storage, docsbottest.Untouched{}), docsbottest.Ports{
		Files: files, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo, Status: docsbottest.NewFakeStatus(repo), Syncs: syncs,
	})
	return svc, syncs
}

// inYandex moves a seeded document to Yandex, a cloud the user no longer uses.
func inYandex(d *docsbot.Document) { d.BackupProvider = docsbot.ProviderYandex }

// inInbox puts a seeded document into Inbox.
func inInbox(d *docsbot.Document) { d.Category = docsbot.CatInbox }

func backedUpDoc(repo *docsbottest.FakeRepo, mod func(*docsbot.Document)) docsbot.Document {
	d := docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Договор",
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "remote-1", SyncStatus: docsbot.SyncOK,
		MIME: "application/pdf", Kind: docsbot.KindDocument,
	}
	if mod != nil {
		mod(&d)
	}
	return repo.Seed(d)
}

func TestService_Rename_sync(t *testing.T) {
	tests := []struct {
		name       string
		connected  bool
		mod        func(*docsbot.Document)
		wantSync   docsbot.SyncStatus
		wantJobs   int
		wantNewVer int
	}{
		{"backed up and connected queues a sync", true, nil, docsbot.SyncPending, 1, 1},
		{"not connected only renames", false, nil, docsbot.SyncOK, 0, 1},
		{"not backed up only renames", true, func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupPending; d.RemoteID = "" }, docsbot.SyncOK, 0, 1},
		{"missing remote file is left alone", true, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }, docsbot.SyncMissing, 0, 1},
		{"file in another cloud only renames", true, inYandex, docsbot.SyncOK, 0, 1},
		{"an unconfirmed change does not stop the next one", true, func(d *docsbot.Document) {
			d.SyncStatus, d.SyncReason = docsbot.SyncFailed, docsbot.SyncReasonUncertain
		}, docsbot.SyncPending, 1, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, tt.mod)
			svc, syncs := syncService(repo, docsbottest.FakeStorage{IsConnected: tt.connected}, docsbottest.FakeFiles{})

			card, err := svc.Rename(t.Context(), user, doc.ID, "  Новое   имя ")

			require.NoError(t, err)
			require.Equal(t, "Новое имя", card.Doc.Title)
			require.Equal(t, tt.wantSync, card.Doc.SyncStatus)
			require.Equal(t, tt.wantNewVer, card.Doc.MetaVersion)
			require.Len(t, syncs.Jobs, tt.wantJobs)
		})
	}
}

func TestService_Rename_errors(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, nil)
	svc, _ := syncService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{})

	_, err := svc.Rename(t.Context(), user, doc.ID, "   ")
	require.ErrorIs(t, err, docsbot.ErrEmptyTitle)
	_, err = svc.Rename(t.Context(), stranger, doc.ID, "x")
	require.ErrorIs(t, err, docsbot.ErrNotFound)
}

func TestService_Recategorize_sync(t *testing.T) {
	tests := []struct {
		name         string
		connected    bool
		mod          func(*docsbot.Document)
		wantSync     docsbot.SyncStatus
		wantJobs     int
		wantOldPlace bool
	}{
		{"connected queues a sync", true, nil, docsbot.SyncPending, 1, false},
		{"not connected leaves the file in the old folder", false, nil, docsbot.SyncOK, 0, true},
		{"file in another cloud stays in the old folder", true, inYandex, docsbot.SyncOK, 0, true},
		{"sorted out of Inbox: the copy moves, no second upload", true, inInbox, docsbot.SyncPending, 1, false},
		{"sorted out of Inbox, cloud disconnected: the file stays in the Inbox folder", false, inInbox, docsbot.SyncOK, 0, true},
		{"sorted out of Inbox, copy in another cloud: no move", true, func(d *docsbot.Document) { inInbox(d); inYandex(d) }, docsbot.SyncOK, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, tt.mod)
			svc, syncs := syncService(repo, docsbottest.FakeStorage{IsConnected: tt.connected}, docsbottest.FakeFiles{})

			card, err := svc.Recategorize(t.Context(), user, doc.ID, docsbot.CatPassport)

			require.NoError(t, err)
			require.Equal(t, docsbot.CatPassport, card.Doc.Category)
			require.Equal(t, tt.wantSync, card.Doc.SyncStatus)
			require.Equal(t, tt.wantOldPlace, card.FileInOldFolder)
			require.Len(t, syncs.Jobs, tt.wantJobs)
			require.Equal(t, docsbot.BackupBackedUp, card.Doc.BackupStatus, "never uploaded again")
			require.Equal(t, doc.RemoteID, card.Doc.RemoteID)
		})
	}

	svc, _ := syncService(docsbottest.NewFakeRepo(), docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{})
	_, err := svc.Recategorize(t.Context(), user, "nope", docsbot.CatPassport)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = svc.Recategorize(t.Context(), user, "nope", "bogus")
	require.ErrorIs(t, err, docsbot.ErrUnknownCategory)
}

func TestService_Delete_sync(t *testing.T) {
	tests := []struct {
		name       string
		connected  bool
		mod        func(*docsbot.Document)
		want       docsbot.Deleted
		wantTrashs []string
	}{
		{"in drive and connected trashes the file", true, nil, docsbot.Deleted{}, []string{"remote-1"}},
		{"in drive but not connected keeps the file", false, nil, docsbot.Deleted{RemoteKept: true, Provider: docsbot.ProviderGoogle}, nil},
		{"missing file and disconnected: nothing kept", false, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }, docsbot.Deleted{}, nil},
		{"not in drive is a plain delete", true, func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupNone; d.RemoteID = "" }, docsbot.Deleted{}, nil},
		{"in another cloud keeps the file", true, inYandex, docsbot.Deleted{RemoteKept: true, Provider: docsbot.ProviderYandex}, nil},
		{"missing file in another cloud: nothing kept", true, func(d *docsbot.Document) { inYandex(d); d.SyncStatus = docsbot.SyncMissing }, docsbot.Deleted{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, tt.mod)
			svc, syncs := syncService(repo, docsbottest.FakeStorage{IsConnected: tt.connected}, docsbottest.FakeFiles{})

			got, err := svc.Delete(t.Context(), user, doc.ID)

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.wantTrashs, syncs.Trashes)
			require.Empty(t, repo.Docs, "the row is always deleted")
		})
	}
}

func TestService_SyncRemote(t *testing.T) {
	tests := []struct {
		name        string
		mod         func(*docsbot.Document)
		storage     func(calls *[]string) docsbottest.FakeStorage
		wantErr     error
		wantNoop    bool
		wantMissing bool
		wantSync    docsbot.SyncStatus
		wantReason  string
		wantCalls   []string
		wantRemote  string // "" expects the seeded remote-1
	}{
		{
			name:      "places then marks ok",
			mod:       func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending; d.Title = "a/b" },
			storage:   func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantSync:  docsbot.SyncOK,
			wantCalls: []string{"place:doc-1:remote-1:other:a_b.pdf"},
		},
		{
			name: "new remote id from place is saved",
			mod:  func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending },
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, PlaceID: "remote-2"}
			},
			wantSync:   docsbot.SyncOK,
			wantCalls:  []string{"place:doc-1:remote-1:other:Договор.pdf"},
			wantRemote: "remote-2",
		},
		{
			name: "dirty content is replaced, then placed under a new id",
			mod:  func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending; d.ContentDirty = true },
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, PlaceID: "remote-2"}
			},
			wantSync:   docsbot.SyncOK,
			wantCalls:  []string{"replace:doc-1:remote-1", "place:doc-1:remote-1:other:Договор.pdf"},
			wantRemote: "remote-2",
		},
		{
			name:      "dirty content is replaced first",
			mod:       func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending; d.ContentDirty = true },
			storage:   func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantSync:  docsbot.SyncOK,
			wantCalls: []string{"replace:doc-1:remote-1", "place:doc-1:remote-1:other:Договор.pdf"},
		},
		{
			name:     "already in sync is a no-op",
			storage:  func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantNoop: true, wantSync: docsbot.SyncOK,
		},
		{
			name:     "missing status is a no-op",
			mod:      func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing },
			storage:  func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantNoop: true, wantSync: docsbot.SyncMissing,
		},
		{
			name:     "not backed up is a no-op",
			mod:      func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupPending; d.SyncStatus = docsbot.SyncPending },
			storage:  func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantNoop: true, wantSync: docsbot.SyncPending,
		},
		{
			name: "remote file gone marks missing",
			mod:  func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending },
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, PlaceErr: docsbot.ErrRemoteMissing}
			},
			wantMissing: true, wantSync: docsbot.SyncMissing,
			wantCalls: []string{"place:doc-1:remote-1:other:Договор.pdf"},
		},
		{
			name: "revoked is committed for the worker",
			mod:  func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending },
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, PlaceErr: docsbot.ErrStorageRevoked}
			},
			wantSync: docsbot.SyncFailed, wantReason: docsbot.SyncReasonRevoked, wantCalls: []string{"place:doc-1:remote-1:other:Договор.pdf"},
		},
		{
			name: "disconnected marks failed without a reason",
			mod:  func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending },
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, PlaceErr: docsbot.ErrStorageDisconnected}
			},
			wantNoop: true, wantSync: docsbot.SyncFailed,
			wantCalls: []string{"place:doc-1:remote-1:other:Договор.pdf"},
		},
		{
			name:     "file in another cloud is not touched and fails like a disconnect",
			mod:      func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending; inYandex(d) },
			storage:  func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantNoop: true, wantSync: docsbot.SyncFailed,
		},
		{
			name: "a change its worker never finished is made again",
			mod: func(d *docsbot.Document) {
				d.SyncStatus, d.SyncReason = docsbot.SyncPending, docsbot.SyncReasonInFlight
			},
			storage:   func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantSync:  docsbot.SyncOK,
			wantCalls: []string{"place:doc-1:remote-1:other:Договор.pdf"},
		},
		{
			name: "new content its worker never finished is left to the user",
			mod: func(d *docsbot.Document) {
				d.SyncStatus, d.SyncReason, d.ContentDirty = docsbot.SyncPending, docsbot.SyncReasonInFlight, true
			},
			storage:  func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantSync: docsbot.SyncFailed, wantReason: docsbot.SyncReasonUncertain,
		},
		{
			name: "an unfinished change of a file in another cloud fails like a disconnect",
			mod: func(d *docsbot.Document) {
				d.SyncStatus, d.SyncReason = docsbot.SyncPending, docsbot.SyncReasonInFlight
				d.BackupAccount = accountB
			},
			storage:  func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			wantNoop: true, wantSync: docsbot.SyncFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, tt.mod)
			var calls []string
			svc, _ := syncService(repo, tt.storage(&calls), docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"})

			res, err := svc.SyncRemote(t.Context(), user, doc.ID)

			if tt.wantErr != nil {
				require.Error(t, err)
				if !errors.Is(tt.wantErr, docsbot.ErrStorageRevoked) {
					require.ErrorContains(t, err, tt.wantErr.Error())
				} else {
					require.ErrorIs(t, err, tt.wantErr)
				}
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantNoop, res.Noop)
			require.Equal(t, tt.wantMissing, res.Missing)
			require.Equal(t, tt.wantSync, repo.Docs[doc.ID].SyncStatus)
			require.Equal(t, tt.wantReason, repo.Docs[doc.ID].SyncReason)
			require.Equal(t, tt.wantCalls, calls)
			wantRemote := cmp.Or(tt.wantRemote, "remote-1")
			require.Equal(t, wantRemote, repo.Docs[doc.ID].RemoteID)
			if tt.wantSync == docsbot.SyncOK {
				require.False(t, repo.Docs[doc.ID].ContentDirty)
				require.Equal(t, wantRemote, res.Doc.RemoteID)
			}
		})
	}
}

func TestService_SyncRemote_goneDocumentIsNoop(t *testing.T) {
	svc, _ := syncService(docsbottest.NewFakeRepo(), docsbottest.FakeStorage{}, docsbottest.FakeFiles{})
	res, err := svc.SyncRemote(t.Context(), user, "nope")
	require.NoError(t, err)
	require.True(t, res.Noop)
}

// movedDuringSync bumps the document's meta_version while the sync talks to
// Drive, like a rename arriving mid-flight; with provider set the row also moves
// to that cloud meanwhile.
type movedDuringSync struct {
	docsbottest.FakeStorage
	repo     *docsbottest.FakeRepo
	id       docsbot.DocumentID
	provider docsbot.Provider
}

func (d movedDuringSync) Place(ctx context.Context, user docsbot.UserID, p docsbot.Placement) (string, error) {
	_ = d.repo.SetTitle(ctx, user, d.id, "changed meanwhile") // the document exists: seeded by the test
	if d.provider != "" {
		doc := d.repo.Docs[d.id]
		doc.BackupProvider = d.provider
		d.repo.Docs[d.id] = doc
	}
	return d.FakeStorage.Place(ctx, user, p)
}

func TestService_SyncRemote_changeDuringSyncQueuesFollowUp(t *testing.T) {
	tests := []struct {
		name       string
		placeID    string
		provider   docsbot.Provider // the cloud the row moves to during the sync; "" keeps Google
		wantRemote string
	}{
		{name: "same remote id stays", wantRemote: "remote-1"},
		{name: "new remote id is still saved", placeID: "remote-2", wantRemote: "remote-2"},
		{name: "row moved to another provider keeps its id", placeID: "remote-2", provider: docsbot.ProviderYandex, wantRemote: "remote-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending })
			syncs := &docsbottest.FakeSyncs{Repo: repo}
			storage := movedDuringSync{FakeStorage: docsbottest.FakeStorage{PlaceID: tt.placeID}, repo: repo, id: doc.ID, provider: tt.provider}
			svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

			res, err := svc.SyncRemote(t.Context(), user, doc.ID)

			require.NoError(t, err)
			if tt.provider != "" {
				require.True(t, res.Noop)
				require.Empty(t, syncs.Jobs)
				require.Equal(t, tt.wantRemote, repo.Docs[doc.ID].RemoteID)
				return
			}
			require.False(t, res.Noop)
			require.Equal(t, []docsbot.DocumentID{doc.ID}, syncs.Jobs, "follow-up sync queued")
			require.Equal(t, docsbot.SyncPending, repo.Docs[doc.ID].SyncStatus)
			require.Equal(t, tt.wantRemote, repo.Docs[doc.ID].RemoteID)
			require.Equal(t, tt.wantRemote, res.Doc.RemoteID)
		})
	}
}

// failingCompletion emulates losing the local result after a successful move.
type failingCompletion struct {
	*docsbottest.FakeSyncs
	err error
}

func (r failingCompletion) CompleteRemoteSync(context.Context, docsbot.UserID, docsbot.Document, docsbot.RemoteSyncOutcome) (docsbot.Document, error) {
	return docsbot.Document{}, r.err
}

func TestService_SyncRemote_completionErrorIsReturned(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending })
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	storage := movedDuringSync{FakeStorage: docsbottest.FakeStorage{PlaceID: "remote-2"}, repo: repo, id: doc.ID}
	boom := errors.New("db down")
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), failingCompletion{FakeSyncs: syncs, err: boom})

	_, err := svc.SyncRemote(t.Context(), user, doc.ID)

	require.ErrorIs(t, err, boom)
	require.Empty(t, syncs.Jobs, "no follow-up before the id is stored")
	require.Equal(t, docsbot.SyncReasonInFlight, repo.Docs[doc.ID].SyncReason)
	// The next worker takes the change over and applies the latest edit with it.
	var calls []string
	restarted := docsbottest.NewService(repo, docsbottest.FakeStorage{Calls: &calls}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)
	_, err = restarted.SyncRemote(t.Context(), user, doc.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"place:doc-1:remote-1:other:changed meanwhile.pdf"}, calls)
	require.Equal(t, docsbot.SyncOK, repo.Docs[doc.ID].SyncStatus)
	require.Empty(t, repo.Docs[doc.ID].SyncReason)
}

func TestService_RetrySync(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	failed := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncFailed })
	unconfirmed := backedUpDoc(repo, func(d *docsbot.Document) {
		d.SyncStatus, d.SyncReason = docsbot.SyncFailed, docsbot.SyncReasonUncertain
	})
	manual := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus, d.SyncReason = docsbot.SyncFailed, docsbot.SyncReasonManual })
	yandex := backedUpDoc(repo, func(d *docsbot.Document) {
		d.SyncStatus, d.SyncReason = docsbot.SyncFailed, docsbot.SyncReasonUncertain
		inYandex(d)
	})
	ok := backedUpDoc(repo, nil)
	svc, syncs := syncService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{})

	require.NoError(t, svc.RetrySync(t.Context(), user, failed.ID))
	require.Equal(t, docsbot.SyncPending, repo.Docs[failed.ID].SyncStatus)
	require.Len(t, syncs.Jobs, 1)
	require.ErrorIs(t, svc.RetrySync(t.Context(), user, failed.ID), docsbot.ErrNotRetryable, "second tap")
	require.NoError(t, svc.RetrySync(t.Context(), user, unconfirmed.ID))
	require.Len(t, syncs.Jobs, 2)
	require.ErrorIs(t, svc.RetrySync(t.Context(), user, manual.ID), docsbot.ErrNotRetryable)
	require.ErrorIs(t, svc.RetrySync(t.Context(), user, yandex.ID), docsbot.ErrNotRetryable)
	require.ErrorIs(t, svc.RetrySync(t.Context(), user, ok.ID), docsbot.ErrNotRetryable)
	require.ErrorIs(t, svc.RetrySync(t.Context(), stranger, failed.ID), docsbot.ErrNotRetryable)
}

func TestService_RetryBackup_missingRemoteReuploads(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing })
	svc, _ := syncService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{})

	require.NoError(t, svc.RetryBackup(t.Context(), user, doc.ID, docsbot.CardMessage{}))

	got := repo.Docs[doc.ID]
	require.Equal(t, docsbot.BackupPending, got.BackupStatus)
	require.Equal(t, docsbot.SyncOK, got.SyncStatus)
	require.Empty(t, got.RemoteID)
}

func TestService_MarkSyncFailed(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending })
	svc, _ := syncService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{})

	require.NoError(t, svc.MarkSyncFailed(t.Context(), user, doc.ID, docsbot.SyncReasonRevoked))

	require.Equal(t, docsbot.SyncFailed, repo.Docs[doc.ID].SyncStatus)
	require.Equal(t, docsbot.SyncReasonRevoked, repo.Docs[doc.ID].SyncReason)
}

func TestService_TrashRemote(t *testing.T) {
	tests := []struct {
		name      string
		provider  docsbot.Provider
		noCloud   bool // the user chose no cloud
		err       error
		wantErr   error
		wantCalls []string
	}{
		{"ok", docsbot.ProviderGoogle, false, nil, nil, []string{"trash:remote-1"}},
		{"already gone counts as done", docsbot.ProviderGoogle, false, docsbot.ErrRemoteMissing, nil, []string{"trash:remote-1"}},
		{"revoked is returned", docsbot.ProviderGoogle, false, docsbot.ErrStorageRevoked, docsbot.ErrStorageRevoked, []string{"trash:remote-1"}},
		{"a passing failure is returned for a repeat", docsbot.ProviderGoogle, false, errLookup, errLookup, []string{"trash:remote-1"}},
		{"a job without a provider is Google", "", false, nil, nil, []string{"trash:remote-1"}},
		{"a file in another cloud is left there, like a disconnect", docsbot.ProviderYandex, false, nil, docsbot.ErrStorageDisconnected, nil},
		{"no chosen cloud is a disconnect", docsbot.ProviderGoogle, true, nil, docsbot.ErrStorageDisconnected, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			if tt.noCloud {
				repo.Chosen = ""
			}
			var calls []string
			svc, _ := syncService(repo, docsbottest.FakeStorage{TrashErr: tt.err, Calls: &calls}, docsbottest.FakeFiles{})
			err := svc.TrashRemote(t.Context(), user, tt.provider, docsbot.RemoteRef{DocID: "doc-1", RemoteID: "remote-1", Account: docsbottest.AccountA})
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.NotErrorIs(t, err, docsbot.ErrStorageManual)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantCalls, calls)
		})
	}
}

func TestService_Backup_changeDuringUploadQueuesSync(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "a.jpg", Kind: docsbot.KindPhoto,
		BackupStatus: docsbot.BackupPending, TgFileID: "tg-1", MIME: "application/pdf",
	})
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	var name string
	storage := renamingDrive{
		FakeStorage: docsbottest.FakeStorage{IsConnected: true, UploadFile: docsbot.RemoteFile{ID: "remote-9"}, UploadedAs: &name},
		onUpload:    func() { _ = repo.SetTitle(t.Context(), user, doc.ID, "renamed") },
	}
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

	res, err := svc.Backup(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.False(t, res.Noop)
	require.Equal(t, "a.pdf", name, "extension follows the MIME")
	require.Equal(t, []docsbot.DocumentID{doc.ID}, syncs.Jobs)
	require.Equal(t, docsbot.SyncPending, repo.Docs[doc.ID].SyncStatus)
}

// Scenario: a rename lands during the upload and the atomic "mark backed up +
// queue sync" fails. Nothing may be half-done: the document stays uploading, so
// the retry runs the whole step again instead of seeing backed_up and dropping the sync.
func TestService_Backup_markBackedUpFailureIsAtomic(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "a", Kind: docsbot.KindDocument,
		BackupStatus: docsbot.BackupPending, TgFileID: "tg-1", MIME: "application/pdf",
	})
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	uploads := 0
	storage := renamingDrive{
		FakeStorage: docsbottest.FakeStorage{IsConnected: true, UploadFile: docsbot.RemoteFile{ID: "remote-9"}},
		onUpload: func() {
			if uploads++; uploads > 1 {
				return
			}
			_ = repo.SetTitle(t.Context(), user, doc.ID, "renamed")
			syncs.Err = errors.New("db down") // the next syncs call fails
		},
	}
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

	_, err := svc.Backup(t.Context(), user, doc.ID)

	require.Error(t, err)
	require.Equal(t, docsbot.BackupUploading, repo.Docs[doc.ID].BackupStatus)
	require.Empty(t, syncs.Jobs)

	syncs.Err = nil
	res, err := svc.Backup(t.Context(), user, doc.ID)
	require.NoError(t, err)
	require.False(t, res.Noop, "the retry runs the step again")
	require.Equal(t, docsbot.BackupBackedUp, repo.Docs[doc.ID].BackupStatus)
}

func TestService_Backup_deletedDuringUploadTrashesFile(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "a",
		BackupStatus: docsbot.BackupPending, TgFileID: "tg-1",
	})
	var calls []string
	storage := renamingDrive{
		FakeStorage: docsbottest.FakeStorage{IsConnected: true, UploadFile: docsbot.RemoteFile{ID: "remote-9"}, Calls: &calls},
		onUpload:    func() { _ = repo.DeleteDocument(t.Context(), user, doc.ID) },
	}
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{Data: []byte("x")}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	res, err := svc.Backup(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.True(t, res.Noop)
	require.Equal(t, []string{"trash:remote-9"}, calls)
}

func TestService_Backup_yandexOrphanCleanupCarriesExpectedDocument(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Chosen = docsbot.ProviderYandex
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupPending})
	remote := "app:/category/file.pdf"
	var refs []docsbot.RemoteRef
	st := renamingDrive{
		FakeStorage: docsbottest.FakeStorage{UploadFile: docsbot.RemoteFile{ID: remote}, TrashRefs: &refs, TrashErr: docsbot.ErrStorageManual},
		onUpload:    func() { require.NoError(t, repo.DeleteDocument(t.Context(), user, doc.ID)) },
	}
	svc := docsbottest.NewCloudsService(repo, docsbottest.TwoClouds(docsbottest.Untouched{}, st), docsbottest.Ports{
		Files: docsbottest.FakeFiles{Data: []byte("content")}, Syncs: &docsbottest.FakeSyncs{Repo: repo},
	})

	res, err := svc.Backup(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.True(t, res.Noop)
	require.ErrorIs(t, res.OrphanTrashErr, docsbot.ErrStorageManual)
	require.Equal(t, []docsbot.RemoteRef{{DocID: doc.ID, RemoteID: remote, Account: docsbottest.AccountA}}, refs)
	require.Empty(t, repo.Docs)
}

// renamingDrive runs a hook while the upload is in flight.
type renamingDrive struct {
	docsbottest.FakeStorage
	onUpload func()
}

func (d renamingDrive) Upload(ctx context.Context, user docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	d.onUpload()
	return d.FakeStorage.Upload(ctx, user, in)
}

func TestService_SyncRemote_staleManualOutcomeKeepsNewerEditPending(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Chosen = docsbot.ProviderYandex
	doc := backedUpDoc(repo, func(d *docsbot.Document) {
		d.BackupProvider = docsbot.ProviderYandex
		d.SyncStatus = docsbot.SyncPending
	})
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	st := inspectingStore{
		FakeStorage: docsbottest.FakeStorage{IsConnected: true},
		inspect: func() error {
			_, err := syncs.SetTitle(t.Context(), user, doc.ID, "New title", docsbot.Binding{Provider: docsbot.ProviderYandex, Active: true, Account: docsbottest.AccountA})
			require.NoError(t, err)
			return docsbot.ErrStorageManual
		},
	}
	svc := docsbottest.NewCloudsService(repo, docsbot.Storages{docsbot.ProviderYandex: st}, docsbottest.Ports{Syncs: syncs})

	res, err := svc.SyncRemote(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.False(t, res.Manual)
	got := repo.Docs[doc.ID]
	require.Equal(t, "New title", got.Title)
	require.Equal(t, doc.MetaVersion+1, got.MetaVersion)
	require.Equal(t, docsbot.SyncPending, got.SyncStatus)
	require.Empty(t, got.SyncReason)
	require.Len(t, syncs.Jobs, 2) // the edit and atomically settled follow-up
}

type inspectingStore struct {
	docsbottest.FakeStorage
	inspect func() error
}

func (s inspectingStore) Place(_ context.Context, _ docsbot.UserID, _ docsbot.Placement) (string, error) {
	return "", s.inspect()
}

func TestService_TrashRemote_legacyQueuedPayloadDoesNotTouchCloud(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	var calls []string
	svc, _ := syncService(repo, docsbottest.FakeStorage{IsConnected: true, Calls: &calls}, docsbottest.FakeFiles{})
	ctx := docsbot.WithQueuedCloud(t.Context(), nil)
	err := svc.TrashRemote(ctx, user, docsbot.ProviderGoogle, docsbot.RemoteRef{DocID: "doc-1", RemoteID: "remote-1"})
	require.ErrorIs(t, err, docsbot.ErrStorageDisconnected)
	require.Empty(t, calls)
}
