package docsbot_test

import (
	"context"
	"errors"
	"maps"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// A failed upload transaction changes nothing: the error comes back, the
// document keeps its state and no status message is opened, so a second tap
// can try again.
func TestService_uploadPortFailureChangesNothing(t *testing.T) {
	tests := []struct {
		name   string
		backup docsbot.BackupStatus
		act    func(*docsbot.Service, docsbot.DocumentID) error
	}{
		{"retry one document", docsbot.BackupFailed, func(svc *docsbot.Service, id docsbot.DocumentID) error {
			return svc.RetryBackup(t.Context(), user, id, docsbot.CardMessage{})
		}},
		{"transfer saved", docsbot.BackupNone, func(svc *docsbot.Service, _ docsbot.DocumentID) error {
			_, ok, err := svc.TransferSaved(t.Context(), user, 5, 50)
			require.False(t, ok)
			return err
		}},
		{"retry every failed", docsbot.BackupFailed, func(svc *docsbot.Service, _ docsbot.DocumentID) error {
			_, ok, err := svc.RetryFailed(t.Context(), user, 5, 50)
			require.False(t, ok)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, BackupStatus: tt.backup})
			boom := errors.New("queue down")
			status := docsbottest.NewFakeStatus(repo)
			uploads := &docsbottest.FakeUploads{Repo: repo, Err: boom}
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, status, &docsbottest.FakeSyncs{Repo: repo})

			err := tt.act(svc, doc.ID)

			require.ErrorIs(t, err, boom)
			require.NotErrorIs(t, err, docsbot.ErrNotRetryable)
			require.Equal(t, tt.backup, repo.Docs[doc.ID].BackupStatus, "the claim is rolled back")
			require.Empty(t, status.Msgs, "no status message is opened")
			require.Empty(t, uploads.Requeued)
		})
	}
}

func TestService_RetryBackup_onlyFromFailed(t *testing.T) {
	tests := []struct {
		name    string
		status  docsbot.BackupStatus
		owner   docsbot.UserID
		wantErr error
	}{
		{"failed is retried", docsbot.BackupFailed, user, nil},
		{"backed up", docsbot.BackupBackedUp, user, docsbot.ErrNotRetryable},
		{"uploading", docsbot.BackupUploading, user, docsbot.ErrNotRetryable},
		{"pending", docsbot.BackupPending, user, docsbot.ErrNotRetryable},
		{"none", docsbot.BackupNone, user, docsbot.ErrNotRetryable},
		{"too large", docsbot.BackupTooLarge, user, docsbot.ErrNotRetryable},
		{"someone else's failed document", docsbot.BackupFailed, stranger, docsbot.ErrNotRetryable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.Seed(docsbot.Document{UserID: tt.owner, Status: docsbot.StatusSaved, BackupStatus: tt.status})
			svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})

			err := svc.RetryBackup(t.Context(), user, doc.ID, docsbot.CardMessage{})

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Empty(t, uploads.Requeued)
				require.Equal(t, tt.status, repo.Docs[doc.ID].BackupStatus, "state must stay untouched")
				return
			}
			require.NoError(t, err)
			require.Equal(t, []docsbot.DocumentID{doc.ID}, uploads.Requeued)
			require.Equal(t, docsbot.BackupPending, repo.Docs[doc.ID].BackupStatus)
		})
	}
}

// The message a retry was asked from becomes the document's status, unless
// another upload of the status message the document is in is still running.
func TestService_RetryBackup_tracksTheUploadOnTheCard(t *testing.T) {
	card := docsbot.CardMessage{ChatID: 5, MessageID: 50}
	tests := []struct {
		name  string
		batch []docsbot.BackupStatus // the other documents of its status message, nil for none
		doc   docsbot.BackupStatus
		card  docsbot.CardMessage
		moved bool
	}{
		{"no status message", nil, docsbot.BackupFailed, card, true},
		{"alone in a status message", []docsbot.BackupStatus{}, docsbot.BackupFailed, card, true},
		{"finished batch", []docsbot.BackupStatus{docsbot.BackupBackedUp, docsbot.BackupFailed}, docsbot.BackupFailed, card, true},
		{"batch still running", []docsbot.BackupStatus{docsbot.BackupBackedUp, docsbot.BackupPending}, docsbot.BackupFailed, card, false},
		{"no card", nil, docsbot.BackupFailed, docsbot.CardMessage{}, false},
		{"nothing to repeat", nil, docsbot.BackupBackedUp, card, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := docsbottest.NewDeps(docsbottest.FakeStorage{IsConnected: true})
			var before docsbot.StatusMessageID
			if tt.batch != nil {
				sm, err := repo.Status.Create(t.Context(), user, 5, 3, docsbot.StatusBatch)
				require.NoError(t, err)
				before = sm.ID
			}
			for _, st := range tt.batch {
				repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: st, StatusMessageID: before})
			}
			id := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: tt.doc, StatusMessageID: before}).ID

			err := svc.RetryBackup(t.Context(), user, id, tt.card)

			if tt.doc == docsbot.BackupFailed {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, docsbot.ErrNotRetryable)
			}
			after := repo.Docs[id].StatusMessageID
			if !tt.moved {
				require.Equal(t, before, after)
				return
			}
			require.NotEqual(t, before, after)
			sm := repo.Status.Msgs[after]
			require.Equal(t, docsbot.StatusSingle, sm.Kind)
			require.Equal(t, card, docsbot.CardMessage{ChatID: sm.ChatID, MessageID: sm.MessageID})
			require.False(t, sm.Closed)
		})
	}
}

// bindingReads counts how often the service reads the connection; after, if set,
// runs once it has.
type bindingReads struct {
	*docsbottest.FakeRepo
	n     int
	after func()
}

func (r *bindingReads) CloudBinding(ctx context.Context, user docsbot.UserID) (docsbot.Binding, error) {
	r.n++
	if r.after != nil {
		defer r.after()
	}
	return r.FakeRepo.CloudBinding(ctx, user)
}

// Without a connection that can take the upload a retry claims nothing: the
// documents stay as they are, and can be repeated once the cloud is back.
func TestService_retryNeedsACloud(t *testing.T) {
	failed := docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonQuota}
	lost := docsbot.Document{BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing, RemoteID: "f1", BackupProvider: docsbot.ProviderGoogle}
	one := func(svc *docsbot.Service, id docsbot.DocumentID, _ docsbot.StatusMessageID) error {
		return svc.RetryBackup(t.Context(), user, id, docsbot.CardMessage{})
	}
	retries := []struct {
		name string
		docs []docsbot.Document
		act  func(*docsbot.Service, docsbot.DocumentID, docsbot.StatusMessageID) error
	}{
		{"failed upload", []docsbot.Document{failed}, one},
		{"lost file", []docsbot.Document{lost}, one},
		{"status message", []docsbot.Document{failed, failed, failed}, func(svc *docsbot.Service, _ docsbot.DocumentID, sm docsbot.StatusMessageID) error {
			n, err := svc.RetryStatusFailed(t.Context(), user, sm)
			if err != nil {
				require.Zero(t, n)
				return err
			}
			require.Equal(t, 3, n)
			return nil
		}},
		{"every failed upload", []docsbot.Document{failed, failed}, func(svc *docsbot.Service, _ docsbot.DocumentID, _ docsbot.StatusMessageID) error {
			_, ok, err := svc.RetryFailed(t.Context(), user, 5, 50)
			require.Equal(t, err == nil, ok)
			return err
		}},
		{"every document not uploaded yet", []docsbot.Document{failed, {}, {}}, func(svc *docsbot.Service, _ docsbot.DocumentID, _ docsbot.StatusMessageID) error {
			_, ok, err := svc.TransferSaved(t.Context(), user, 5, 50)
			require.Equal(t, err == nil, ok)
			return err
		}},
	}
	for _, retry := range retries {
		setup := func(t *testing.T) (*bindingReads, *docsbottest.FakeUploads, func() error) {
			repo := &bindingReads{FakeRepo: docsbottest.NewFakeRepo()}
			status := docsbottest.NewFakeStatus(repo.FakeRepo)
			sm, err := status.Create(t.Context(), user, 7, 70, docsbot.StatusBatch)
			require.NoError(t, err)
			var id docsbot.DocumentID
			for _, doc := range retry.docs {
				doc.UserID, doc.Status, doc.StatusMessageID = user, docsbot.StatusSaved, sm.ID
				id = repo.Seed(doc).ID
			}
			uploads := &docsbottest.FakeUploads{Repo: repo.FakeRepo}
			svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, status, &docsbottest.FakeSyncs{Repo: repo.FakeRepo})
			return repo, uploads, func() error { return retry.act(svc, id, sm.ID) }
		}
		for _, cloud := range docsbottest.UnreadyClouds() {
			t.Run(retry.name+"/"+cloud.Name, func(t *testing.T) {
				repo, uploads, press := setup(t)
				before := maps.Clone(repo.Docs)
				cloud.Set(repo.FakeRepo)

				require.ErrorIs(t, press(), docsbot.ErrCloudNotReady)
				require.Equal(t, before, repo.Docs)
				require.Empty(t, uploads.Requeued)

				repo.Reconnect()
				require.NoError(t, press())
				require.Len(t, uploads.Requeued, len(retry.docs))
			})
		}
		t.Run(retry.name+"/the connection changes before the claim", func(t *testing.T) {
			repo, uploads, press := setup(t)
			before := maps.Clone(repo.Docs)
			repo.after = func() { repo.Chosen = "" }

			require.ErrorIs(t, press(), docsbot.ErrCloudNotReady)
			require.Equal(t, before, repo.Docs)
			require.Empty(t, uploads.Requeued)
		})
	}
}

// A lost file is uploaded again only to the account it was in. Whose it was is
// asked last: a connection that takes no upload has to be seen to first.
func TestService_RetryBackup_lostFile(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		name      string
		cloud     docsbot.Provider
		account   docsbot.AccountKey // the copy's, "" unknown
		connected bool
		want      error
	}{
		{"in the connected account", google, docsbottest.AccountA, true, nil},
		{"in another cloud", yandex, docsbottest.AccountA, true, docsbot.ErrCopyElsewhere},
		{"in another account", google, accountB, true, docsbot.ErrCopyElsewhere},
		{"in an account not known", google, "", true, docsbot.ErrCopyElsewhere},
		{"in another cloud, access lost", yandex, docsbottest.AccountA, false, docsbot.ErrCloudNotReady},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := docsbottest.NewFakeRepo()
			doc := repo.SeedUnverified(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupBackedUp,
				SyncStatus: docsbot.SyncMissing, RemoteID: "f1", BackupProvider: tt.cloud})
			doc.BackupAccount = tt.account
			repo.Docs[doc.ID] = doc
			svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: tt.connected})

			err := svc.RetryBackup(t.Context(), user, doc.ID, docsbot.CardMessage{})

			if tt.want == nil {
				require.NoError(t, err)
				require.Equal(t, []docsbot.DocumentID{doc.ID}, uploads.Requeued)
				return
			}
			require.ErrorIs(t, err, tt.want)
			require.NotErrorIs(t, err, docsbot.ErrNotRetryable)
			require.Equal(t, doc, repo.Docs[doc.ID])
			require.Empty(t, uploads.Requeued)
		})
	}
}

// What is not to be repeated is said to be so, cloud or no cloud: seeing to the
// connection would not help it.
func TestService_retryNothingToRepeatWithoutACloud(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Chosen = ""
	status := docsbottest.NewFakeStatus(repo)
	sm, err := status.Create(t.Context(), user, 7, 70, docsbot.StatusBatch)
	require.NoError(t, err)
	uncertain := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, StatusMessageID: sm.ID,
		BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonUncertain})
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{}, docsbottest.FakeFiles{}, uploads, repo, status, &docsbottest.FakeSyncs{Repo: repo})

	require.ErrorIs(t, svc.RetryBackup(t.Context(), user, uncertain.ID, docsbot.CardMessage{}), docsbot.ErrNotRetryable)
	n, err := svc.RetryStatusFailed(t.Context(), user, sm.ID)
	require.NoError(t, err)
	require.Zero(t, n)
	require.Empty(t, uploads.Requeued)
}

func TestService_RetryStatusFailed_readsTheConnectionOnce(t *testing.T) {
	repo := &bindingReads{FakeRepo: docsbottest.NewFakeRepo()}
	status := docsbottest.NewFakeStatus(repo.FakeRepo)
	sm, err := status.Create(t.Context(), user, 7, 70, docsbot.StatusBatch)
	require.NoError(t, err)
	for range 5 {
		repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed, StatusMessageID: sm.ID})
	}
	uploads := &docsbottest.FakeUploads{Repo: repo.FakeRepo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, status, &docsbottest.FakeSyncs{Repo: repo.FakeRepo})

	n, err := svc.RetryStatusFailed(t.Context(), user, sm.ID)

	require.NoError(t, err)
	require.Equal(t, 5, n)
	require.Equal(t, 1, repo.n)
}

func TestService_RetryBackup_doubleTapQueuesOnce(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
	svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})

	require.NoError(t, svc.RetryBackup(t.Context(), user, doc.ID, docsbot.CardMessage{}))
	require.ErrorIs(t, svc.RetryBackup(t.Context(), user, doc.ID, docsbot.CardMessage{}), docsbot.ErrNotRetryable)
	require.Len(t, uploads.Requeued, 1)
}

func TestService_RetryBackup_parallelTapsQueueOnce(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	doc := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
	svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})

	errs := runParallel(20, func(int) error { return svc.RetryBackup(t.Context(), user, doc.ID, docsbot.CardMessage{}) })

	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		require.ErrorIs(t, err, docsbot.ErrNotRetryable)
	}
	require.Equal(t, 1, ok)
	require.Len(t, uploads.Requeued, 1)
}

func TestService_TransferSaved_secondTapHasNothingToTransfer(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, BackupStatus: docsbot.BackupFailed})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, BackupStatus: docsbot.BackupPending})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, BackupStatus: docsbot.BackupUploading})
	svc, uploads := edgeService(repo, docsbottest.FakeStorage{IsConnected: true})

	view, ok, err := svc.TransferSaved(t.Context(), user, 5, 50)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, view.Lines, 2, "only none and failed are transferred")

	_, ok, err = svc.TransferSaved(t.Context(), user, 5, 51)
	require.NoError(t, err)
	require.False(t, ok, "the second tap must not open a second status message")
	require.Len(t, uploads.Requeued, 2)
}

func TestService_parallelTransferSaved_exactlyOnce(t *testing.T) {
	t.Parallel()
	repo := docsbottest.NewFakeRepo()
	for range 5 {
		repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther})
	}
	status := docsbottest.NewFakeStatus(repo)
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, status, &docsbottest.FakeSyncs{Repo: repo})

	var mu sync.Mutex
	started := 0
	errs := runParallel(10, func(i int) error {
		_, ok, err := svc.TransferSaved(t.Context(), user, 5, 50+i)
		mu.Lock()
		defer mu.Unlock()
		if ok {
			started++
		}
		return err
	})

	for _, err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, started, "exactly one tap starts the transfer")
	require.Len(t, status.Msgs, 1, "and only one status message exists")
	require.Len(t, uploads.Requeued, 5, "each document is queued once")
	for _, d := range repo.Docs {
		require.Equal(t, docsbot.BackupPending, d.BackupStatus)
	}
}

func TestService_parallelRetryFailed_exactlyOnce(t *testing.T) {
	t.Parallel()
	repo := docsbottest.NewFakeRepo()
	for range 3 {
		repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
	}
	status := docsbottest.NewFakeStatus(repo)
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, status, &docsbottest.FakeSyncs{Repo: repo})

	var mu sync.Mutex
	started := 0
	runParallel(10, func(i int) error {
		_, ok, err := svc.RetryFailed(t.Context(), user, 5, 50+i)
		mu.Lock()
		defer mu.Unlock()
		if ok {
			started++
		}
		return err
	})

	require.Equal(t, 1, started)
	require.Len(t, status.Msgs, 1)
	require.Len(t, uploads.Requeued, 3)
}

func TestService_TransferSaved(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	a := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, BackupStatus: docsbot.BackupBackedUp})
	b := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, BackupStatus: docsbot.BackupFailed})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusPending})
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	view, ok, err := svc.TransferSaved(t.Context(), user, 5, 50)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, view.Lines, 2)
	require.Equal(t, docsbot.StatusTransfer, view.Message.Kind)
	require.Equal(t, 50, view.Message.MessageID)
	require.Equal(t, view.Message.ID, repo.Docs[a.ID].StatusMessageID)
	require.Equal(t, view.Message.ID, repo.Docs[b.ID].StatusMessageID)
	require.Equal(t, []docsbot.DocumentID{a.ID, b.ID}, uploads.Requeued)
}

func TestService_TransferSaved_nothingToDo(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	_, ok, err := svc.TransferSaved(t.Context(), user, 5, 50)
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, uploads.Requeued)
}

func TestService_RetryFailed(t *testing.T) {
	repo := docsbottest.NewFakeRepo()
	a := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupBackedUp})
	b := repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed})
	repo.Seed(docsbot.Document{UserID: user, Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupNone})
	uploads := &docsbottest.FakeUploads{Repo: repo}
	svc := docsbottest.NewService(repo, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, uploads, repo, docsbottest.NewFakeStatus(repo), &docsbottest.FakeSyncs{Repo: repo})

	view, ok, err := svc.RetryFailed(t.Context(), user, 5, 50)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, view.Lines, 2)
	require.Equal(t, docsbot.StatusTransfer, view.Message.Kind)
	require.Equal(t, view.Message.ID, repo.Docs[a.ID].StatusMessageID)
	require.Equal(t, []docsbot.DocumentID{a.ID, b.ID}, uploads.Requeued)

	empty := docsbottest.NewFakeRepo()
	_, ok, err = docsbottest.NewService(empty, docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeFiles{}, &docsbottest.FakeUploads{Repo: empty}, empty, docsbottest.NewFakeStatus(empty), &docsbottest.FakeSyncs{Repo: empty}).
		RetryFailed(t.Context(), user, 5, 50)
	require.NoError(t, err)
	require.False(t, ok)
}
