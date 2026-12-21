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

func TestService_SyncRemote_cancelledRemoteOutcomeIsUncertain(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending })
	svc, _ := syncService(repo, docsbottest.FakeStorage{PlaceErr: context.Canceled}, docsbottest.FakeFiles{})

	_, err := svc.SyncRemote(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.Equal(t, docsbot.SyncFailed, repo.Docs[doc.ID].SyncStatus)
	require.Equal(t, docsbot.SyncReasonUncertain, repo.Docs[doc.ID].SyncReason)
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
