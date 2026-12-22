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

// trueDrive reports the file as present and runs onCheck during the lookup.
type trueDrive struct {
	docsbottest.FakeStorage
	onCheck func()
}

func (d *trueDrive) FileExists(context.Context, docsbot.UserID, docsbot.Placement) (bool, error) {
	d.onCheck()
	return true, nil
}

func TestService_OpenCard_missingToOkDoesNotOverwritePendingSync(t *testing.T) {
	// A rename queued a sync while the existence check was in flight: the
	// conditional missing -> ok update must lose to the newer pending state.
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing })
	storage := &trueDrive{FakeStorage: docsbottest.FakeStorage{IsConnected: true}, onCheck: func() {
		_ = repo.SetSyncStatus(context.Background(), user, doc.ID, docsbot.SyncPending, "")
	}}
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	card, err := svc.OpenCard(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.Equal(t, docsbot.SyncMissing, card.Doc.SyncStatus, "card shows what was read")
	require.Equal(t, docsbot.SyncPending, repo.Docs[doc.ID].SyncStatus, "row keeps the newer state")
}

func TestService_OpenCard_cancelledContextLeavesCardUnchanged(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, nil)
	ctx, cancel := context.WithCancel(t.Context())
	storage := &racingDrive{FakeStorage: docsbottest.FakeStorage{IsConnected: true}, onCheck: cancel} // reports "deleted" after cancel
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	// The drive says "gone" but the caller is already cancelled: whatever the
	// service decides, it must not panic and must return the card.
	card, err := svc.OpenCard(ctx, user, doc.ID)

	require.NoError(t, err)
	require.Equal(t, doc.ID, card.Doc.ID)
}

func TestService_OpenCard(t *testing.T) {
	tests := []struct {
		name       string
		connected  bool
		mod        func(*docsbot.Document)
		exists     bool
		existsErr  error
		wantSync   docsbot.SyncStatus
		wantChecks int
	}{
		{"file there: unchanged", true, nil, true, nil, docsbot.SyncOK, 1},
		{"file deleted: ok -> missing", true, nil, false, nil, docsbot.SyncMissing, 1},
		{"file back: missing -> ok", true, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }, true, nil, docsbot.SyncOK, 1},
		{"file present with dirty content stays missing", true, func(d *docsbot.Document) {
			d.SyncStatus, d.ContentDirty = docsbot.SyncMissing, true
		}, true, nil, docsbot.SyncMissing, 1},
		{"uncertain identity gets manual recovery, distinct from missing", true, nil, false, docsbot.ErrStorageManual, docsbot.SyncFailed, 1},
		{"still missing", true, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncMissing }, false, nil, docsbot.SyncMissing, 1},
		{"network error: unchanged", true, nil, false, errors.New("boom"), docsbot.SyncOK, 1},
		{"timeout: unchanged", true, nil, false, context.DeadlineExceeded, docsbot.SyncOK, 1},
		{"revoked: unchanged", true, nil, false, docsbot.ErrStorageRevoked, docsbot.SyncOK, 1},
		{"disconnected on check: unchanged", true, nil, false, docsbot.ErrStorageDisconnected, docsbot.SyncOK, 1},
		{"drive not connected: no check", false, nil, false, nil, docsbot.SyncOK, 0},
		{"sync pending: no check", true, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncPending }, false, nil, docsbot.SyncPending, 0},
		{"sync failed: no check", true, func(d *docsbot.Document) { d.SyncStatus = docsbot.SyncFailed }, false, nil, docsbot.SyncFailed, 0},
		{"not in drive: no check", true, func(d *docsbot.Document) { d.BackupStatus = docsbot.BackupNone }, false, nil, docsbot.SyncOK, 0},
		{"no remote id: no check", true, func(d *docsbot.Document) { d.RemoteID = "" }, false, nil, docsbot.SyncOK, 0},
		{"file in another cloud: no check", true, inYandex, false, nil, docsbot.SyncOK, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := backedUpDoc(repo, tt.mod)
			var calls int
			var left time.Duration
			storage := docsbottest.FakeStorage{IsConnected: tt.connected, ExistsRes: tt.exists, ExistsErr: tt.existsErr, ExistsCalls: &calls, CheckDeadline: &left}
			svc, syncs := syncService(repo, storage, docsbottest.FakeFiles{})

			card, err := svc.OpenCard(t.Context(), user, doc.ID)

			require.NoError(t, err)
			require.Equal(t, tt.wantChecks, calls)
			require.Equal(t, tt.wantSync, card.Doc.SyncStatus, "card")
			require.Equal(t, tt.wantSync, repo.Docs[doc.ID].SyncStatus, "row")
			if errors.Is(tt.existsErr, docsbot.ErrStorageManual) {
				require.Equal(t, docsbot.SyncReasonManual, card.Doc.SyncReason)
				require.Equal(t, docsbot.SyncReasonManual, repo.Docs[doc.ID].SyncReason)
			}
			require.Empty(t, syncs.Jobs, "no re-upload or sync is queued")
			if tt.wantChecks > 0 {
				require.Positive(t, left)
				require.LessOrEqual(t, left, 3*time.Second, "the check is bounded to 3s")
			}
		})
	}
}

func TestService_OpenCard_throttle(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, nil)
	other := backedUpDoc(repo, func(d *docsbot.Document) { d.TgFileUniqueID = "other" })
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	var calls int
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true, ExistsRes: true, ExistsCalls: &calls}, docsbottest.FakeFiles{},
		&docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo},
		docsbot.WithClock(func() time.Time { return now }))
	open := func(id docsbot.DocumentID) {
		t.Helper()
		_, err := svc.OpenCard(t.Context(), user, id)
		require.NoError(t, err)
	}

	open(doc.ID)
	require.Equal(t, 1, calls)
	open(doc.ID)
	require.Equal(t, 1, calls, "second open within a minute is not checked")
	open(other.ID)
	require.Equal(t, 2, calls, "the throttle is per document")

	now = now.Add(59 * time.Second)
	open(doc.ID)
	require.Equal(t, 2, calls)
	now = now.Add(time.Second)
	open(doc.ID)
	require.Equal(t, 3, calls, "a minute later it is checked again")
}

func TestService_OpenCard_failedCheckIsThrottledToo(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, nil)
	var calls int
	svc, _ := syncService(repo, docsbottest.FakeStorage{IsConnected: true, ExistsErr: errors.New("net"), ExistsCalls: &calls}, docsbottest.FakeFiles{})
	for range 3 {
		_, err := svc.OpenCard(t.Context(), user, doc.ID)
		require.NoError(t, err)
	}
	require.Equal(t, 1, calls, "an outage must not turn every tap into a Drive call")
}

func TestService_OpenCard_notFound(t *testing.T) {
	svc, _ := syncService(docsbottest.NewFakeRepo(), docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{})
	_, err := svc.OpenCard(t.Context(), user, "nope")
	require.ErrorIs(t, err, docsbot.ErrNotFound)
}

func TestService_OpenCard_doesNotOverwriteNewerSync(t *testing.T) {
	// The row moved to pending between the read and the transition (an edit queued
	// a sync): the conditional update must not clobber it.
	repo := docsbottest.NewFakeRepo()
	doc := backedUpDoc(repo, nil)
	storage := &racingDrive{FakeStorage: docsbottest.FakeStorage{IsConnected: true}, onCheck: func() {
		_ = repo.SetSyncStatus(context.Background(), user, doc.ID, docsbot.SyncPending, "")
	}}
	svc := docsbottest.NewService(repo, storage, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo}, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	card, err := svc.OpenCard(t.Context(), user, doc.ID)

	require.NoError(t, err)
	require.Equal(t, docsbot.SyncOK, card.Doc.SyncStatus, "card shows what was read")
	require.Equal(t, docsbot.SyncPending, repo.Docs[doc.ID].SyncStatus, "row keeps the newer state")

	require.NoError(t, repo.SetSyncStatus(t.Context(), user, doc.ID, docsbot.SyncOK, ""))
	storage.onCheck = func() {}
	card, err = svc.OpenCard(t.Context(), user, doc.ID)
	require.NoError(t, err)
	require.Equal(t, docsbot.SyncMissing, card.Doc.SyncStatus, "the lost transition did not leave a cached verdict")
}

// racingDrive runs onCheck during FileExists and reports the file as deleted.
type racingDrive struct {
	docsbottest.FakeStorage
	onCheck func()
}

func (d *racingDrive) FileExists(context.Context, docsbot.UserID, docsbot.Placement) (bool, error) {
	d.onCheck()
	return false, nil
}

func TestService_OpenCard_replacementIsCheckedImmediately(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{gone: map[string]bool{"r0": true}})
	doc := e.seed(1, nil)[0]
	card, err := e.svc.OpenCard(t.Context(), user, doc.ID)
	require.NoError(t, err)
	require.Equal(t, docsbot.SyncMissing, card.Doc.SyncStatus)

	doc.RemoteID = "new"
	e.repo.Seed(doc)
	res, err := e.svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
	require.NoError(t, err)
	require.Equal(t, 1, res.Present)
	require.Zero(t, res.Recent)
	require.Equal(t, []string{"exists:r0", "exists:new"}, e.cloud.Calls())
}

type failingBindRepo struct{ *docsbottest.FakeRepo }

func (failingBindRepo) BindCopy(context.Context, docsbot.UserID, docsbot.DocumentID, docsbot.CopyBinding) (bool, error) {
	return false, errors.New("bind failed")
}

func TestService_CheckCopies_ownerDatabaseFailure(t *testing.T) {
	e := newCheckEnv(t, docsbot.ProviderGoogle, &copyCloud{})
	e.seed(1, unverified)
	svc := docsbottest.NewCloudsService(failingBindRepo{e.repo}, docsbottest.Google(e.cloud), docsbottest.Ports{})
	for range 2 {
		_, err := svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
		require.ErrorContains(t, err, "bind failed")
	}
	require.Len(t, e.cloud.Calls(), 2)
}

// failingTransitionRepo fails the conditional sync-status update.
type failingTransitionRepo struct{ *docsbottest.FakeRepo }

func (failingTransitionRepo) TransitionSyncStatus(context.Context, docsbot.UserID, docsbot.DocumentID, docsbot.SyncTransition) (bool, error) {
	return false, errors.New("db down")
}

func TestService_OpenCard_databaseErrorsComeBackWithTheCard(t *testing.T) {
	t.Run("transition", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		doc := backedUpDoc(repo, nil)
		svc := docsbottest.NewService(failingTransitionRepo{repo}, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: repo},
			repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

		card, err := svc.OpenCard(t.Context(), user, doc.ID)

		require.Error(t, err)
		require.Equal(t, doc.ID, card.Doc.ID)
		require.Equal(t, docsbot.SyncOK, card.Doc.SyncStatus)
		_, err = svc.CheckCopies(t.Context(), user, docsbot.CopyCursor{})
		require.ErrorContains(t, err, "db down", "failed writes must not leave a cached missing verdict")
	})
	t.Run("a Drive check failure is not an error", func(t *testing.T) {
		repo := docsbottest.NewFakeRepo()
		doc := backedUpDoc(repo, nil)
		svc, _ := syncService(repo, docsbottest.FakeStorage{IsConnected: true, ExistsErr: errors.New("net")}, docsbottest.FakeFiles{})
		_, err := svc.OpenCard(t.Context(), user, doc.ID)
		require.NoError(t, err)
	})
}
