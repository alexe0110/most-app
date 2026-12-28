//go:build integration

package postgres_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// savedDoc creates a saved document for user.
func savedDoc(t *testing.T, repo *adapters, user docsbot.UserID, unique string) docsbot.Document {
	t.Helper()
	doc, err := createDoc(t.Context(), repo, docsbot.IncomingFile{
		UserID: user, Kind: docsbot.KindDocument, Title: "t", FileID: "f-" + unique, FileUniqueID: unique,
	})
	require.NoError(t, err)
	mustSave(t, repo, user, doc.ID, docsbot.CatOther)
	return doc
}

func TestBackups_markAndList(t *testing.T) {
	repo, user := domainRepoWith(t, uploadJobs{})
	ctx := t.Context()

	a := savedDoc(t, repo, user, "a")
	b := savedDoc(t, repo, user, "b")

	require.NoError(t, repo.MarkUploading(ctx, user, a.ID, docsbot.BackupNone))
	_, err := repo.MarkBackedUp(ctx, user, a.ID, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-a"})
	require.NoError(t, err)
	got, err := repo.DocumentByID(ctx, user, a.ID)
	require.NoError(t, err)
	require.Equal(t, docsbot.BackupBackedUp, got.BackupStatus)
	require.Equal(t, "drive-a", got.RemoteID)
	require.Equal(t, docsbot.ProviderGoogle, got.BackupProvider)

	require.Equal(t, []docsbot.DocumentID{b.ID}, mustStartGrouped(t, repo, user, docsbot.ClaimNotBackedUp), "the backed-up document is not claimed")
}

func TestBackups_excludesTooLarge(t *testing.T) {
	repo, user := domainRepoWith(t, uploadJobs{})
	ctx := t.Context()

	large := savedDoc(t, repo, user, "large")
	failed := savedDoc(t, repo, user, "failed")
	require.NoError(t, repo.SetBackupStatus(ctx, user, large.ID, docsbot.BackupTooLarge))
	require.NoError(t, repo.SetBackupStatus(ctx, user, failed.ID, docsbot.BackupFailed))

	require.Equal(t, []docsbot.DocumentID{failed.ID}, mustStartGrouped(t, repo, user, docsbot.ClaimNotBackedUp))
}

// The sweeper only recovers uploads that are old, still in flight and belong to
// a user whose chosen cloud is connected; anything else it must leave alone.
func TestBackups_stuckUploadsListsOnlyOldInFlightOfActiveIntegrations(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	// integration is the status of the Google integration, storage the chosen
	// cloud; "" means none.
	seed := func(tgID int64, integration, storage, backup, age string) docsbot.DocumentID {
		t.Helper()
		user := docsbot.UserID(makeUser(t, repo, tgID).ID.String())
		if integration != "" {
			_, err := pool.Exec(ctx, `insert into integrations (user_id, bot, provider, status) values ($1::uuid, 'docs', 'google', $2)`, string(user), integration)
			require.NoError(t, err)
		}
		if storage != "" {
			_, err := pool.Exec(ctx, `insert into docs_settings (user_id, storage_provider) values ($1::uuid, $2)`, string(user), storage)
			require.NoError(t, err)
		}
		doc := savedDoc(t, repo, user, strconv.FormatInt(tgID, 10))
		_, err := pool.Exec(ctx, `update documents set backup_status = $2, updated_at = now() - $3::interval where id = $1::uuid`, string(doc.ID), backup, age)
		require.NoError(t, err)
		return doc.ID
	}
	pending := seed(940, "active", "google", "pending", "31 minutes")
	uploading := seed(941, "active", "google", "uploading", "2 hours")
	seed(942, "active", "google", "uploading", "1 minute")
	seed(943, "active", "google", "backed_up", "2 hours")
	seed(944, "active", "google", "none", "2 hours")
	seed(945, "revoked", "google", "uploading", "2 hours")
	seed(946, "", "", "uploading", "2 hours")
	seed(947, "active", "", "uploading", "2 hours")
	seed(948, "disconnected", "", "uploading", "2 hours")
	seed(949, "active", "yandex", "uploading", "2 hours")
	seed(950, "", "google", "uploading", "2 hours")
	olderThan := time.Now().Add(-30 * time.Minute)

	got, err := repo.StuckUploads(ctx, olderThan, 10)

	require.NoError(t, err)
	ids := make([]docsbot.DocumentID, 0, len(got))
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	require.Equal(t, []docsbot.DocumentID{uploading, pending}, ids, "oldest first")

	limited, err := repo.StuckUploads(ctx, olderThan, 1)
	require.NoError(t, err)
	require.Len(t, limited, 1)
	require.Equal(t, uploading, limited[0].ID)
}

func TestBackups_saveChosenTx(t *testing.T) {
	tests := []struct {
		name       string
		jobs       postgres.JobInserter
		wantErr    error
		wantStatus docsbot.Status
		wantBackup docsbot.BackupStatus
	}{
		{"insert fails: nothing is saved", uploadJobs{err: errBoom}, errBoom, docsbot.StatusPending, docsbot.BackupNone},
		{"live job skipped: the choice still commits", uploadJobs{skipped: true}, nil, docsbot.StatusSaved, docsbot.BackupPending},
		{"job queued", uploadJobs{}, nil, docsbot.StatusSaved, docsbot.BackupPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, user := domainRepoWith(t, tt.jobs)
			ctx := t.Context()
			doc, err := createDoc(ctx, repo, docsbot.IncomingFile{UserID: user, Kind: docsbot.KindDocument, Title: "t", FileID: "f", FileUniqueID: "u"})
			require.NoError(t, err)

			_, _, err = repo.SaveChosen(ctx, docsbot.SaveChoice{User: user, ID: doc.ID, Category: docsbot.CatOther, Backup: docsbot.BackupPending})

			require.ErrorIs(t, err, tt.wantErr)
			got, err := repo.DocumentByID(ctx, user, doc.ID)
			require.NoError(t, err)
			require.Equal(t, tt.wantStatus, got.Status)
			require.Equal(t, tt.wantBackup, got.BackupStatus)
		})
	}
}

// The reason of a failed backup is stored with the status and cleared whenever
// the document leaves the failed state (any other status, retry claims).
func TestBackups_failReason(t *testing.T) {
	repo, user := domainRepoWith(t, uploadJobs{})
	ctx := t.Context()
	reason := func(id docsbot.DocumentID) docsbot.BackupReason {
		t.Helper()
		d, err := repo.DocumentByID(ctx, user, id)
		require.NoError(t, err)
		return d.BackupReason
	}

	doc := savedDoc(t, repo, user, "quota")
	require.NoError(t, repo.FailBackup(ctx, user, doc.ID, docsbot.BackupReasonQuota))
	got, err := repo.DocumentByID(ctx, user, doc.ID)
	require.NoError(t, err)
	require.Equal(t, docsbot.BackupFailed, got.BackupStatus)
	require.Equal(t, docsbot.BackupReasonQuota, got.BackupReason)

	claimed, err := repo.RetryUpload(ctx, user, doc.ID, docsbot.CardMessage{})
	require.NoError(t, err)
	require.True(t, claimed)
	require.Empty(t, reason(doc.ID), "a retry clears the reason")

	require.NoError(t, repo.FailBackup(ctx, user, doc.ID, docsbot.BackupReasonRevoked))
	require.NoError(t, repo.SetBackupStatus(ctx, user, doc.ID, docsbot.BackupBackedUp))
	require.Empty(t, reason(doc.ID), "another status clears the reason")

	other := savedDoc(t, repo, user, "bulk")
	require.NoError(t, repo.FailBackup(ctx, user, other.ID, docsbot.BackupReasonUnavailable))
	require.Contains(t, mustStartGrouped(t, repo, user, docsbot.ClaimNotBackedUp), other.ID)
	require.Empty(t, reason(other.ID), "a bulk claim clears the reason")

	// A late result cannot overwrite a failed document.
	late := savedDoc(t, repo, user, "late")
	require.NoError(t, repo.FailBackup(ctx, user, late.ID, docsbot.BackupReasonUnavailable))
	require.NoError(t, repo.MarkUploading(ctx, user, late.ID, docsbot.BackupFailed))
	require.Empty(t, reason(late.ID), "uploading clears the reason")
	require.NoError(t, repo.FailBackup(ctx, user, late.ID, docsbot.BackupReasonUnavailable))
	_, err = repo.MarkBackedUp(ctx, user, late.ID, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-late"})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	require.Equal(t, docsbot.BackupReasonUnavailable, reason(late.ID), "a late completion must leave the current failure")

	foreign := docsbot.UserID("00000000-0000-0000-0000-000000000000")
	require.NoError(t, repo.FailBackup(ctx, foreign, doc.ID, docsbot.BackupReasonQuota))
	require.Empty(t, reason(doc.ID), "a foreign user cannot fail the document")
}

// A refused upload is queued again without its path. Nothing but that very
// reservation, under the same connection, may be released.
func TestBackups_releaseReservation(t *testing.T) {
	const locator = "app:/Работа/scan.pdf"
	tests := []struct {
		name    string
		setup   string // applied to the reserved row
		locator string
		foreign bool
		consent bool // a new one since the reservation
		want    bool
	}{
		{name: "own reservation", locator: locator, want: true},
		{name: "renamed since", setup: "title = 'new', meta_version = 5", locator: locator, want: true},
		{name: "another path", locator: "app:/Работа/scan (1).pdf"},
		{name: "confirmed copy", setup: "backup_reason = 'independent'", locator: locator},
		{name: "another user", locator: locator, foreign: true},
		{name: "new consent", locator: locator, consent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()
			exec := func(q string, args ...any) {
				_, err := e.pool.Exec(ctx, q, args...)
				require.NoError(t, err)
			}
			for _, u := range []docsbot.UserID{e.user, e.otherUser} {
				exec(`insert into docs_settings (user_id, storage_provider) values ($1::uuid, 'yandex')`, string(u))
				exec(`insert into integrations (user_id, bot, provider, status, account_key, generation) values ($1::uuid, 'docs', 'yandex', 'active', 'a', 1)`, string(u))
			}
			id := e.seed(t, e.user, "disk", "pending", "ok")
			bound := docsbot.WithBinding(ctx, docsbot.Binding{Provider: docsbot.ProviderYandex, Active: true, Account: "a", Generation: 1})
			ok, err := e.repo.ReserveIndependent(bound, e.user, id, docsbot.IndependentReservation{Locator: locator})
			require.NoError(t, err)
			require.True(t, ok)
			if tt.setup != "" {
				exec(`update documents set `+tt.setup+` where id = $1::uuid`, string(id))
			}
			if tt.consent {
				exec(`update integrations set generation = 2`)
			}
			before := backupOf(t, e.repo, e.user, id)
			user := e.user
			if tt.foreign {
				user = e.otherUser
			}

			err = e.repo.ReleaseIndependent(bound, user, id, tt.locator)

			if tt.consent {
				require.ErrorIs(t, err, docsbot.ErrBindingChanged)
			} else {
				require.NoError(t, err)
			}
			want := before
			if tt.want {
				want.BackupStatus, want.BackupReason = docsbot.BackupPending, ""
				want.RemoteID, want.BackupProvider, want.BackupAccount = "", "", ""
			}
			require.Equal(t, want, backupOf(t, e.repo, e.user, id))
			ok, err = e.repo.ReserveIndependent(bound, e.user, id, docsbot.IndependentReservation{Locator: "app:/Работа/scan (2).pdf", Version: want.MetaVersion})
			if tt.consent {
				require.ErrorIs(t, err, docsbot.ErrBindingChanged)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, ok, "a new path only after the old one is given up")
		})
	}
}

func TestBackups_independentReservationSurvivesStaleWork(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "disk", "pending", "ok")
	_, err := e.pool.Exec(ctx, `insert into docs_settings (user_id, storage_provider) values ($1::uuid, 'yandex')`, string(e.user))
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `insert into integrations (user_id, bot, provider, status, account_key, generation) values ($1::uuid, 'docs', 'yandex', 'active', 'a', 1)`, string(e.user))
	require.NoError(t, err)
	bound := docsbot.WithBinding(ctx, docsbot.Binding{Provider: docsbot.ProviderYandex, Active: true, Account: "a", Generation: 1})
	const locator = "app:/Работа/scan.pdf"
	versioned := e.seed(t, e.user, "edited", "pending", "ok")
	_, err = e.pool.Exec(ctx, `update documents set meta_version = 1 where id = $1::uuid`, string(versioned))
	require.NoError(t, err)
	ok, err := e.repo.ReserveIndependent(bound, e.user, versioned, docsbot.IndependentReservation{Locator: locator})
	require.NoError(t, err)
	require.False(t, ok, "stale preparation cannot reserve")
	ok, err = e.repo.ReserveIndependent(bound, e.user, versioned, docsbot.IndependentReservation{Locator: locator, Version: 1})
	require.NoError(t, err)
	require.True(t, ok)
	_, err = e.pool.Exec(ctx, `update documents set meta_version = 2, page_count = 9 where id = $1::uuid`, string(versioned))
	require.NoError(t, err)
	require.NoError(t, e.repo.FinishIndependent(bound, e.user, versioned, docsbot.IndependentResult{Locator: locator, Reason: docsbot.BackupReasonIndependent, Version: 1, Pages: 3}))
	edited, err := e.repo.DocumentByID(ctx, e.user, versioned)
	require.NoError(t, err)
	require.Equal(t, 9, edited.PageCount)
	require.Equal(t, docsbot.BackupReasonIndependent, edited.BackupReason)
	ok, err = e.repo.ReserveIndependent(bound, e.user, id, docsbot.IndependentReservation{Locator: locator})
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = e.repo.ReserveIndependent(bound, e.user, id, docsbot.IndependentReservation{Locator: locator})
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, e.repo.FailBackup(bound, e.user, id, docsbot.BackupReasonUnavailable))
	require.ErrorIs(t, e.repo.MarkUploading(bound, e.user, id, docsbot.BackupFailed), docsbot.ErrUploadChanged)
	_, err = e.pool.Exec(ctx, `update integrations set generation = 2, account_key = 'b' where user_id = $1::uuid`, string(e.user))
	require.NoError(t, err)
	require.ErrorIs(t, e.repo.FinishIndependent(bound, e.user, id, docsbot.IndependentResult{Locator: locator, Reason: docsbot.BackupReasonIndependent}), docsbot.ErrBindingChanged)
	doc, err := e.repo.DocumentByID(ctx, e.user, id)
	require.NoError(t, err)
	require.Equal(t, docsbot.BackupReasonManual, doc.BackupReason)
	require.Equal(t, locator, doc.RemoteID)
	require.Equal(t, docsbot.AccountKey("a"), doc.BackupAccount)
	ok, err = e.repo.RetryUpload(ctx, e.user, id, docsbot.CardMessage{})
	require.NoError(t, err)
	require.False(t, ok)
	deleted, err := e.repo.DeleteDocument(ctx, e.user, id, docsbot.Binding{Provider: docsbot.ProviderYandex, Account: "b", Active: true})
	require.NoError(t, err)
	require.True(t, deleted.RemoteKept)
}
