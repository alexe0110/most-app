package docsbot_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

func TestService_SyncRemote_dirtyContentErrors(t *testing.T) {
	tests := []struct {
		name        string
		storage     func(calls *[]string) docsbottest.FakeStorage
		files       docsbottest.FakeFiles
		wantErr     error
		wantMissing bool
		wantSync    docsbot.SyncStatus
		wantCalls   []string
	}{
		{
			name: "replace 404 marks missing",
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, ReplaceErr: docsbot.ErrRemoteMissing}
			},
			files:       docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"},
			wantMissing: true, wantSync: docsbot.SyncMissing, wantCalls: []string{"replace:doc-1:remote-1"},
		},
		{
			name: "replace revoked is committed as terminal",
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, ReplaceErr: docsbot.ErrStorageRevoked}
			},
			files:    docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"},
			wantSync: docsbot.SyncFailed, wantCalls: []string{"replace:doc-1:remote-1"},
		},
		{
			name: "ambiguous replace requires manual recovery",
			storage: func(c *[]string) docsbottest.FakeStorage {
				return docsbottest.FakeStorage{Calls: c, ReplaceErr: errors.New("429")}
			},
			files:    docsbottest.FakeFiles{Data: []byte("x"), MIME: "application/pdf"},
			wantSync: docsbot.SyncFailed, wantCalls: []string{"replace:doc-1:remote-1"},
		},
		{
			name:     "download error does not touch drive",
			storage:  func(c *[]string) docsbottest.FakeStorage { return docsbottest.FakeStorage{Calls: c} },
			files:    docsbottest.FakeFiles{Err: errors.New("tg down")},
			wantErr:  errors.New("tg down"),
			wantSync: docsbot.SyncPending,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus, d.ContentDirty = docsbot.SyncPending, true })
			var calls []string
			svc, _ := syncService(repo, tt.storage(&calls), tt.files)

			res, err := svc.SyncRemote(t.Context(), user, doc.ID)

			switch {
			case tt.wantErr == nil:
				require.NoError(t, err)
			case errors.Is(tt.wantErr, docsbot.ErrStorageRevoked):
				require.ErrorIs(t, err, docsbot.ErrStorageRevoked)
			default:
				require.ErrorContains(t, err, tt.wantErr.Error())
			}
			require.Equal(t, tt.wantMissing, res.Missing)
			require.Equal(t, tt.wantSync, repo.Docs[doc.ID].SyncStatus)
			require.True(t, repo.Docs[doc.ID].ContentDirty, "content stays dirty until a sync succeeds")
			require.Equal(t, tt.wantCalls, calls)
		})
	}
}

// A move without a confirmed result is repeated on Google Drive, where the file
// keeps its id, and left to the user on Yandex Disk, where it is its path.
func TestService_SyncRemote_unknownOutcome(t *testing.T) {
	boom := errors.New("503")
	outcomes := []struct {
		name    string
		storage docsbottest.FakeStorage
		wantErr error
	}{
		{"answer 503", docsbottest.FakeStorage{PlaceErr: boom}, boom},
		{"cancelled", docsbottest.FakeStorage{PlaceErr: context.Canceled}, context.Canceled},
		{"no id in the answer", docsbottest.FakeStorage{PlaceNoID: true}, nil},
	}
	for _, tt := range outcomes {
		for _, cloud := range []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex} {
			t.Run(string(cloud)+"/"+tt.name, func(t *testing.T) {
				repo := docsbottest.NewFakeRepo()
				repo.Chosen = cloud
				doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus, d.BackupProvider = docsbot.SyncPending, cloud })
				svc := docsbottest.NewCloudsService(repo, docsbot.Storages{cloud: tt.storage}, docsbottest.Ports{Syncs: &docsbottest.FakeSyncs{Repo: repo}})

				res, err := svc.SyncRemote(t.Context(), user, doc.ID)

				got := repo.Docs[doc.ID]
				require.Equal(t, "remote-1", got.RemoteID)
				if cloud == docsbot.ProviderYandex {
					require.NoError(t, err)
					require.True(t, res.Manual)
					require.Equal(t, docsbot.SyncFailed, got.SyncStatus)
					require.Equal(t, docsbot.SyncReasonUncertain, got.SyncReason)
					require.False(t, got.SyncRetryable())
					return
				}
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}
				require.Equal(t, docsbot.SyncPending, got.SyncStatus)
				require.Empty(t, got.SyncReason)

				// The last attempt gives up: an ordinary failure the user may repeat.
				ctx := docsbot.WithSyncSnapshot(docsbot.WithBinding(t.Context(), *res.Binding), res.Doc)
				require.NoError(t, svc.MarkSyncFailed(ctx, user, doc.ID, ""))
				require.True(t, repo.Docs[doc.ID].SyncRetryable())
			})
		}
	}
}

// Giving up on a change says nothing about an edit made during the last attempt:
// that one is still to come and has its own job.
func TestService_SyncRemote_lastFailureKeepsNewerEditPending(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending })
	storage := movedDuringSync{FakeStorage: docsbottest.FakeStorage{PlaceErr: errors.New("503")}, repo: repo, id: doc.ID}
	svc := docsbottest.NewCloudsService(repo, docsbot.Storages{docsbot.ProviderGoogle: storage}, docsbottest.Ports{Syncs: &docsbottest.FakeSyncs{Repo: repo}})

	res, err := svc.SyncRemote(t.Context(), user, doc.ID)
	require.Error(t, err)

	ctx := docsbot.WithSyncSnapshot(docsbot.WithBinding(t.Context(), *res.Binding), res.Doc)
	require.ErrorIs(t, svc.MarkSyncFailed(ctx, user, doc.ID, ""), docsbot.ErrBindingChanged)
	require.Equal(t, "changed meanwhile", repo.Docs[doc.ID].Title)
	require.Equal(t, docsbot.SyncPending, repo.Docs[doc.ID].SyncStatus)
}

func TestService_RetrySync_notFailedStates(t *testing.T) {
	for _, st := range []docsbot.SyncStatus{docsbot.SyncOK, docsbot.SyncPending, docsbot.SyncMissing} {
		t.Run(string(st), func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = st })
			svc, syncs := syncService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{})

			require.ErrorIs(t, svc.RetrySync(t.Context(), user, doc.ID), docsbot.ErrNotRetryable)
			require.Equal(t, st, repo.Docs[doc.ID].SyncStatus)
			require.Empty(t, syncs.Jobs)
		})
	}
}

func TestService_race_doubleTapRetrySync(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncFailed })
	svc, syncs := syncService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{})

	var ok atomic.Int32
	parallel(6, func(int) {
		err := svc.RetrySync(t.Context(), user, doc.ID)
		if err == nil {
			ok.Add(1)
		} else if !errors.Is(err, docsbot.ErrNotRetryable) {
			t.Errorf("unexpected error: %v", err)
		}
	})

	require.EqualValues(t, 1, ok.Load())
	require.Len(t, syncs.Jobs, 1)
}

// deletedDuringSync removes the document while the worker talks to Drive.
type deletedDuringSync struct {
	docsbottest.FakeStorage
	syncs *docsbottest.FakeSyncs
	id    docsbot.DocumentID
	svc   func() *docsbot.Service
}

func (d deletedDuringSync) Place(ctx context.Context, user docsbot.UserID, p docsbot.Placement) (string, error) {
	if _, err := d.svc().Delete(ctx, user, d.id); err != nil {
		return "", err
	}
	return d.FakeStorage.Place(ctx, user, p)
}

func TestService_race_deleteDuringSync(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending })
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	var svc *docsbot.Service
	storage := deletedDuringSync{FakeStorage: docsbottest.FakeStorage{IsConnected: true}, syncs: syncs, id: doc.ID, svc: func() *docsbot.Service { return svc }}
	svc = docsbottest.NewService(repo, storage, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), syncs)

	res, err := svc.SyncRemote(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.True(t, res.Noop, "the sync finishes silently once the row is gone")
	require.Empty(t, syncs.Trashes, "a cloud write in flight leaves the remote copy for manual review")
	require.Empty(t, syncs.Jobs, "no follow-up sync for a deleted document")
}
