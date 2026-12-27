package docsbot_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
)

// The account matrix: every use case that touches a cloud copy, for both
// clouds, against a copy of the connection's account (own), of another account
// (other), of no known account (unverified), a connection whose account is not
// known (unknown key), and a new consent while the job talks to the cloud
// (bumped). Rename, Delete and Settings run on the request's binding, so a
// consent after it is the next request's.

const accountB docsbot.AccountKey = "account-b"

// consentDuring is a cloud whose connection gets a new consent while a job
// talks to it: every call moves the generation on.
type consentDuring struct {
	docsbottest.FakeStorage
	repo *docsbottest.FakeRepo
}

func (c consentDuring) Upload(ctx context.Context, u docsbot.UserID, in docsbot.StorageUpload) (docsbot.RemoteFile, error) {
	c.repo.Generation++
	return c.FakeStorage.Upload(ctx, u, in)
}

func (c consentDuring) Place(ctx context.Context, u docsbot.UserID, p docsbot.Placement) (string, error) {
	c.repo.Generation++
	return c.FakeStorage.Place(ctx, u, p)
}

func (c consentDuring) Owner(ctx context.Context, u docsbot.UserID, f docsbot.RemoteRef) (docsbot.AccountKey, error) {
	c.repo.Generation++
	return c.FakeStorage.Owner(ctx, u, f)
}

func (c consentDuring) FileExists(ctx context.Context, u docsbot.UserID, p docsbot.Placement) (bool, error) {
	c.repo.Generation++
	return c.FakeStorage.FileExists(ctx, u, p)
}

// accountCase is one cell of the matrix: the copy's account ("" unverified),
// the connection's (unknownKey: not known), what the cloud answers, and whether
// a consent lands mid-job.
type accountCase struct {
	name       string
	provider   docsbot.Provider
	copy       docsbot.AccountKey
	unknownKey bool
	bumped     bool
	cloud      docsbottest.FakeStorage
}

// accountEnv runs a case: a connected chosen cloud with one backed-up document.
type accountEnv struct {
	repo  *docsbottest.FakeRepo
	syncs *docsbottest.FakeSyncs
	svc   *docsbot.Service
	doc   docsbot.Document
	calls *[]string
}

func newAccountEnv(t *testing.T, tc accountCase, sync docsbot.SyncStatus) accountEnv {
	t.Helper()
	repo := docsbottest.NewFakeRepo()
	repo.Chosen, repo.Generation = tc.provider, 1
	d := docsbot.Document{
		UserID: user, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "Договор", Kind: docsbot.KindDocument,
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "remote-1", BackupProvider: tc.provider, BackupAccount: tc.copy, SyncStatus: sync,
	}
	seed := repo.Seed
	if tc.copy == "" {
		seed = repo.SeedUnverified
	}
	doc := seed(d)
	if tc.unknownKey {
		repo.Account = ""
	}
	calls := &[]string{}
	cloud := tc.cloud
	cloud.IsConnected, cloud.Calls = true, calls
	var st docsbot.Storage = cloud
	if tc.bumped {
		st = consentDuring{FakeStorage: cloud, repo: repo}
	}
	syncs := &docsbottest.FakeSyncs{Repo: repo}
	svc := docsbottest.NewCloudsService(repo, docsbot.Storages{tc.provider: st}, docsbottest.Ports{
		Files: docsbottest.FakeFiles{Data: []byte("x")}, Uploads: &docsbottest.FakeUploads{Repo: repo}, Folders: repo,
		Status: docsbottest.NewFakeStatus(repo), Syncs: syncs,
	})
	return accountEnv{repo: repo, syncs: syncs, svc: svc, doc: doc, calls: calls}
}

// ops are the cloud calls made, without their arguments.
func (e accountEnv) ops() []string {
	var out []string
	for _, c := range *e.calls {
		out = append(out, strings.SplitN(c, ":", 2)[0])
	}
	return out
}

var errLookup = errors.New("owner lookup failed")

func TestService_SyncRemote_accounts(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		accountCase
		wantErr     error
		wantOps     []string
		wantSync    docsbot.SyncStatus
		wantAccount docsbot.AccountKey
	}{
		{accountCase{name: "google own", provider: google, copy: docsbottest.AccountA}, nil, []string{"place"}, docsbot.SyncOK, docsbottest.AccountA},
		{accountCase{name: "yandex own", provider: yandex, copy: docsbottest.AccountA}, nil, []string{"place"}, docsbot.SyncOK, docsbottest.AccountA},
		{accountCase{name: "google other account is never written", provider: google, copy: accountB}, nil, nil, docsbot.SyncFailed, accountB},
		{accountCase{name: "yandex other account is never written", provider: yandex, copy: accountB}, nil, nil, docsbot.SyncFailed, accountB},
		{accountCase{name: "google unverified, proven own", provider: google}, nil, []string{"owner", "place"}, docsbot.SyncOK, docsbottest.AccountA},
		{accountCase{name: "google unverified, another owner: bound, not written, not missing", provider: google,
			cloud: docsbottest.FakeStorage{OwnerKey: accountB}}, nil, []string{"owner"}, docsbot.SyncFailed, accountB},
		{accountCase{name: "google unverified, gone", provider: google,
			cloud: docsbottest.FakeStorage{OwnerErr: docsbot.ErrRemoteMissing}}, nil, []string{"owner"}, docsbot.SyncFailed, ""},
		{accountCase{name: "google unverified, in the trash", provider: google,
			cloud: docsbottest.FakeStorage{OwnerErr: docsbot.ErrRemoteTrashed}}, nil, []string{"owner"}, docsbot.SyncFailed, ""},
		{accountCase{name: "google unverified, lookup fails: retried", provider: google,
			cloud: docsbottest.FakeStorage{OwnerErr: errLookup}}, errLookup, []string{"owner"}, docsbot.SyncPending, ""},
		{accountCase{name: "yandex unverified cannot sync", provider: yandex}, nil, nil, docsbot.SyncFailed, ""},
		{accountCase{name: "google unknown key: retried until known", provider: google, copy: docsbottest.AccountA, unknownKey: true},
			nil, []string{"owner"}, docsbot.SyncFailed, docsbottest.AccountA},
		{accountCase{name: "yandex unknown key cannot sync", provider: yandex, copy: docsbottest.AccountA, unknownKey: true},
			nil, nil, docsbot.SyncFailed, docsbottest.AccountA},
		{accountCase{name: "google consent during the proof binds nothing", provider: google, bumped: true},
			docsbot.ErrBindingChanged, []string{"owner"}, docsbot.SyncPending, ""},
		{accountCase{name: "google successful stale sync cannot commit", provider: google, copy: docsbottest.AccountA, bumped: true}, docsbot.ErrBindingChanged, []string{"place"}, docsbot.SyncPending, docsbottest.AccountA},
		{accountCase{name: "google gone after a consent is not missing", provider: google, copy: docsbottest.AccountA, bumped: true,
			cloud: docsbottest.FakeStorage{PlaceErr: docsbot.ErrRemoteMissing}}, docsbot.ErrBindingChanged, []string{"place"}, docsbot.SyncPending, docsbottest.AccountA},
		{accountCase{name: "yandex gone after a consent is not missing", provider: yandex, copy: docsbottest.AccountA, bumped: true,
			cloud: docsbottest.FakeStorage{PlaceErr: docsbot.ErrRemoteMissing}}, docsbot.ErrBindingChanged, []string{"place"}, docsbot.SyncPending, docsbottest.AccountA},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAccountEnv(t, tt.accountCase, docsbot.SyncPending)

			_, err := e.svc.SyncRemote(t.Context(), user, e.doc.ID)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantOps, e.ops())
			got := e.repo.Docs[e.doc.ID]
			require.Equal(t, tt.wantSync, got.SyncStatus)
			require.Equal(t, tt.wantAccount, got.BackupAccount)
		})
	}
}

func TestService_TrashRemote_accounts(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		accountCase
		wantErr error
		wantOps []string
	}{
		{accountCase{name: "google own", provider: google, copy: docsbottest.AccountA}, nil, []string{"trash"}},
		{accountCase{name: "yandex own", provider: yandex, copy: docsbottest.AccountA}, nil, []string{"trash"}},
		{accountCase{name: "google other account stays", provider: google, copy: accountB}, docsbot.ErrStorageDisconnected, nil},
		{accountCase{name: "yandex other account stays", provider: yandex, copy: accountB}, docsbot.ErrStorageDisconnected, nil},
		{accountCase{name: "google unverified, proven own", provider: google}, nil, []string{"owner", "trash"}},
		{accountCase{name: "google unverified, another owner stays", provider: google,
			cloud: docsbottest.FakeStorage{OwnerKey: accountB}}, docsbot.ErrStorageDisconnected, []string{"owner"}},
		{accountCase{name: "google unverified, already gone", provider: google,
			cloud: docsbottest.FakeStorage{OwnerErr: docsbot.ErrRemoteMissing}}, docsbot.ErrAccountUnknown, []string{"owner"}},
		{accountCase{name: "google unverified, in the trash already: done", provider: google,
			cloud: docsbottest.FakeStorage{OwnerErr: docsbot.ErrRemoteTrashed}}, nil, []string{"owner"}},
		{accountCase{name: "yandex failure is not repeated", provider: yandex, copy: docsbottest.AccountA,
			cloud: docsbottest.FakeStorage{TrashErr: errLookup}}, docsbot.ErrStorageManual, []string{"trash"}},
		{accountCase{name: "google unverified, lookup fails: retried", provider: google,
			cloud: docsbottest.FakeStorage{OwnerErr: errLookup}}, errLookup, []string{"owner"}},
		{accountCase{name: "yandex unverified cannot trash", provider: yandex}, docsbot.ErrStorageManual, nil},
		{accountCase{name: "google unknown key: retried until known", provider: google, copy: docsbottest.AccountA, unknownKey: true},
			docsbot.ErrAccountUnknown, []string{"owner"}},
		{accountCase{name: "yandex unknown key cannot trash", provider: yandex, copy: docsbottest.AccountA, unknownKey: true},
			docsbot.ErrStorageManual, nil},
		{accountCase{name: "google consent while learning the key", provider: google, unknownKey: true, bumped: true},
			docsbot.ErrBindingChanged, []string{"owner"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAccountEnv(t, tt.accountCase, docsbot.SyncOK)
			ref := docsbot.RemoteRef{DocID: e.doc.ID, RemoteID: e.doc.RemoteID, Account: e.doc.BackupAccount}

			err := e.svc.TrashRemote(t.Context(), user, tt.provider, ref)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantOps, e.ops())
		})
	}
}

func TestService_OpenCard_accounts(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		accountCase
		wantOps     []string
		wantSync    docsbot.SyncStatus
		wantOther   bool
		wantAccount docsbot.AccountKey
	}{
		{accountCase{name: "google own is checked", provider: google, copy: docsbottest.AccountA}, []string{"exists"}, docsbot.SyncMissing, false, docsbottest.AccountA},
		{accountCase{name: "yandex own is checked", provider: yandex, copy: docsbottest.AccountA}, []string{"exists"}, docsbot.SyncMissing, false, docsbottest.AccountA},
		{accountCase{name: "google other account is shown, not checked", provider: google, copy: accountB}, nil, docsbot.SyncOK, true, accountB},
		{accountCase{name: "yandex other account is shown, not checked", provider: yandex, copy: accountB}, nil, docsbot.SyncOK, true, accountB},
		{accountCase{name: "google unverified, proven own", provider: google}, []string{"owner"}, docsbot.SyncOK, false, docsbottest.AccountA},
		{accountCase{name: "google unverified, another owner", provider: google,
			cloud: docsbottest.FakeStorage{OwnerKey: accountB}}, []string{"owner"}, docsbot.SyncOK, true, accountB},
		{accountCase{name: "google unverified, gone", provider: google,
			cloud: docsbottest.FakeStorage{OwnerErr: docsbot.ErrRemoteMissing}}, []string{"owner"}, docsbot.SyncOK, false, ""},
		{accountCase{name: "yandex unverified cannot be checked", provider: yandex}, nil, docsbot.SyncOK, false, ""},
		{accountCase{name: "google unknown key leaves the card", provider: google, copy: docsbottest.AccountA, unknownKey: true},
			[]string{"owner"}, docsbot.SyncOK, false, docsbottest.AccountA},
		{accountCase{name: "yandex unknown key cannot be checked", provider: yandex, copy: docsbottest.AccountA, unknownKey: true},
			nil, docsbot.SyncOK, false, docsbottest.AccountA},
		{accountCase{name: "google gone after a consent is not missing", provider: google, copy: docsbottest.AccountA, bumped: true},
			[]string{"exists"}, docsbot.SyncOK, false, docsbottest.AccountA},
		{accountCase{name: "yandex gone after a consent is not missing", provider: yandex, copy: docsbottest.AccountA, bumped: true},
			[]string{"exists"}, docsbot.SyncOK, false, docsbottest.AccountA},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAccountEnv(t, tt.accountCase, docsbot.SyncOK)

			card, err := e.svc.OpenCard(t.Context(), user, e.doc.ID)

			require.NoError(t, err)
			require.Equal(t, tt.wantOps, e.ops())
			require.Equal(t, tt.wantOther, card.OtherAccount)
			require.Equal(t, tt.wantSync, card.Doc.SyncStatus)
			got := e.repo.Docs[e.doc.ID]
			require.Equal(t, tt.wantSync, got.SyncStatus)
			require.Equal(t, tt.wantAccount, got.BackupAccount)
		})
	}
}

// Backup makes a new copy: it belongs to the connection's account, unverified
// while that is not known, and a consent during the upload records nothing.
func TestService_Backup_accounts(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		accountCase
		wantErr     error
		wantAccount docsbot.AccountKey
	}{
		{accountCase{name: "google binds the connection's account", provider: google}, nil, docsbottest.AccountA},
		{accountCase{name: "yandex binds the connection's account", provider: yandex}, nil, docsbottest.AccountA},
		{accountCase{name: "google unknown key blocks upload", provider: google, unknownKey: true}, docsbot.ErrAccountUnknown, ""},
		{accountCase{name: "yandex unknown key blocks upload", provider: yandex, unknownKey: true}, docsbot.ErrAccountUnknown, ""},
		{accountCase{name: "google consent during the upload: retried", provider: google, bumped: true}, docsbot.ErrBindingChanged, ""},
		{accountCase{name: "yandex consent during the upload: retried", provider: yandex, bumped: true}, docsbot.ErrBindingChanged, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cloud.UploadFile = docsbot.RemoteFile{ID: "remote-new"}
			e := newAccountEnv(t, tt.accountCase, docsbot.SyncOK)
			pending := e.repo.Docs[e.doc.ID]
			pending.BackupStatus, pending.RemoteID, pending.BackupProvider, pending.BackupAccount = docsbot.BackupPending, "", "", ""
			e.repo.Docs[e.doc.ID] = pending

			_, err := e.svc.Backup(t.Context(), user, e.doc.ID)

			got := e.repo.Docs[e.doc.ID]
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.NotEqual(t, docsbot.BackupBackedUp, got.BackupStatus)
				require.Empty(t, got.RemoteID, "a stale upload records nothing")
				return
			}
			require.NoError(t, err)
			require.Equal(t, docsbot.BackupBackedUp, got.BackupStatus)
			require.Equal(t, tt.wantAccount, got.BackupAccount)
		})
	}
}

func TestService_Backup_queuedConnection(t *testing.T) {
	for _, provider := range []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex} {
		for _, tt := range []struct {
			name       string
			target     *docsbot.CloudTarget
			wantUpload bool
		}{
			{name: "legacy"},
			{name: "old generation", target: &docsbot.CloudTarget{Provider: provider, Generation: 0}},
			{name: "other provider", target: &docsbot.CloudTarget{Provider: "other", Generation: 1}},
			{name: "current generation", target: &docsbot.CloudTarget{Provider: provider, Generation: 1}, wantUpload: true},
		} {
			t.Run(string(provider)+"/"+tt.name, func(t *testing.T) {
				var uploads int
				e := newAccountEnv(t, accountCase{provider: provider, cloud: docsbottest.FakeStorage{Uploads: &uploads, UploadFile: docsbot.RemoteFile{ID: "remote-new"}}}, docsbot.SyncOK)
				pending := e.repo.Docs[e.doc.ID]
				pending.BackupStatus, pending.RemoteID, pending.BackupProvider, pending.BackupAccount = docsbot.BackupPending, "", "", ""
				e.repo.Docs[e.doc.ID] = pending
				result, err := e.svc.Backup(docsbot.WithQueuedCloud(t.Context(), tt.target), user, e.doc.ID)
				require.NoError(t, err)
				if tt.wantUpload {
					require.Equal(t, 1, uploads)
					require.Equal(t, docsbot.BackupBackedUp, e.repo.Docs[e.doc.ID].BackupStatus)
				} else {
					require.True(t, result.Noop)
					require.Zero(t, uploads)
					require.Equal(t, docsbot.BackupPending, e.repo.Docs[e.doc.ID].BackupStatus)
				}
			})
		}
	}
}

// Rename, Delete and Settings act on, or count, a copy the binding acts on;
// another account's copy is left where it is and counted apart. Settings
// counts an unverified copy as recorded in the active cloud.
func TestService_requests_accounts(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	tests := []struct {
		accountCase
		wantQueued  bool // Rename queues a sync
		wantTrash   bool // Delete queues the trash
		wantDeleted docsbot.Deleted
		wantInDrive int
		wantOther   int
	}{
		{accountCase{name: "google own", provider: google, copy: docsbottest.AccountA}, true, true, docsbot.Deleted{}, 1, 0},
		{accountCase{name: "yandex own", provider: yandex, copy: docsbottest.AccountA}, true, true, docsbot.Deleted{}, 1, 0},
		{accountCase{name: "google other account", provider: google, copy: accountB}, false, false,
			docsbot.Deleted{RemoteKept: true, Provider: google, OtherAccount: true}, 0, 1},
		{accountCase{name: "yandex other account", provider: yandex, copy: accountB}, false, false,
			docsbot.Deleted{RemoteKept: true, Provider: yandex, OtherAccount: true}, 0, 1},
		{accountCase{name: "google unverified: the job proves the owner", provider: google}, true, true, docsbot.Deleted{}, 1, 0},
		{accountCase{name: "yandex unverified", provider: yandex}, false, false, docsbot.Deleted{RemoteKept: true, Provider: yandex}, 1, 0},
		{accountCase{name: "google unknown key", provider: google, copy: accountB, unknownKey: true}, true, true, docsbot.Deleted{}, 1, 0},
		{accountCase{name: "yandex unknown key", provider: yandex, copy: accountB, unknownKey: true}, false, false, docsbot.Deleted{RemoteKept: true, Provider: yandex}, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAccountEnv(t, tt.accountCase, docsbot.SyncOK)
			view, err := e.svc.Settings(t.Context(), user)
			require.NoError(t, err)
			require.Equal(t, tt.wantInDrive, view.InDrive)
			require.Equal(t, tt.wantOther, view.OtherAccount)

			_, err = e.svc.Rename(t.Context(), user, e.doc.ID, "Новое")
			require.NoError(t, err)
			require.Equal(t, tt.wantQueued, len(e.syncs.Jobs) == 1)

			deleted, err := e.svc.Delete(t.Context(), user, e.doc.ID)
			require.NoError(t, err)
			require.Equal(t, tt.wantDeleted, deleted)
			require.Equal(t, tt.wantTrash, len(e.syncs.Trashes) == 1)
			require.Empty(t, e.ops(), "a request never calls the cloud itself")
		})
	}
}

func TestService_OpenCard_recoversUnverifiedSync(t *testing.T) {
	tests := []struct{ name, reason string }{
		{"manual recovery", docsbot.SyncReasonManual},
		{"exhausted transient retries", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAccountEnv(t, accountCase{provider: docsbot.ProviderGoogle}, docsbot.SyncFailed)
			d := e.repo.Docs[e.doc.ID]
			d.SyncReason, d.ContentDirty = tt.reason, true
			e.repo.Docs[e.doc.ID] = d
			card, err := e.svc.OpenCard(t.Context(), user, e.doc.ID)
			require.NoError(t, err)
			require.False(t, card.Unverified)
			require.Equal(t, docsbot.SyncFailed, card.Doc.SyncStatus)
			require.Empty(t, card.Doc.SyncReason)
			got := e.repo.Docs[e.doc.ID]
			require.True(t, got.ContentDirty)
			require.Equal(t, docsbottest.AccountA, got.BackupAccount)
			require.Empty(t, got.SyncReason)
			require.Equal(t, []string{"owner"}, e.ops())
		})
	}
}
