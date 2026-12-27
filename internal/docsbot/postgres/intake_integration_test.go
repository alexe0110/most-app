//go:build integration

package postgres_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

func albumDoc(t *testing.T, repo *adapters, user docsbot.UserID, group, unique string) docsbot.Document {
	t.Helper()
	doc, err := createDoc(t.Context(), repo, docsbot.IncomingFile{
		UserID: user, Kind: docsbot.KindPhoto, FileID: "f-" + unique, FileUniqueID: unique, MediaGroupID: group,
	})
	require.NoError(t, err)
	return doc
}

func TestDocuments_mediaGroupListsOnlyOwnPendingOfAlbum(t *testing.T) {
	repo, a, b := twoUsers(t)
	ctx := t.Context()
	p1 := albumDoc(t, repo, a, "g1", "p1")
	p2 := albumDoc(t, repo, a, "g1", "p2")
	saved := albumDoc(t, repo, a, "g1", "p3")
	mustSave(t, repo, a, saved.ID, docsbot.CatOther)
	albumDoc(t, repo, a, "g2", "q1")
	albumDoc(t, repo, b, "g1", "foreign")
	single, err := createDoc(ctx, repo, docsbot.IncomingFile{UserID: a, Kind: docsbot.KindPhoto, FileID: "s", FileUniqueID: "s"})
	require.NoError(t, err)
	require.Empty(t, single.MediaGroupID)
	require.Equal(t, "g1", backupOf(t, repo, a, p1.ID).MediaGroupID)

	got, err := repo.PendingByMediaGroup(ctx, a, "g1")
	require.NoError(t, err)
	require.Equal(t, []docsbot.DocumentID{p1.ID, p2.ID}, []docsbot.DocumentID{got[0].ID, got[1].ID}, "arrival order, pending only")
	require.Len(t, got, 2)

	for _, d := range got {
		mustSave(t, repo, a, d.ID, docsbot.CatReceipts)
	}
	rest, err := repo.PendingByMediaGroup(ctx, a, "g1")
	require.NoError(t, err)
	require.Empty(t, rest)
	other, err := repo.PendingByMediaGroup(ctx, a, "g2")
	require.NoError(t, err)
	require.Len(t, other, 1, "another album is untouched")
	foreign, err := repo.PendingByMediaGroup(ctx, b, "g1")
	require.NoError(t, err)
	require.Len(t, foreign, 1, "another user's album is untouched")
}

func TestDocuments_numberPendingAlbum(t *testing.T) {
	repo, a, b := twoUsers(t)
	ctx := t.Context()
	p1 := albumDoc(t, repo, a, "g1", "p1")
	p2 := albumDoc(t, repo, a, "g1", "p2")
	saved := albumDoc(t, repo, a, "g1", "p3")
	mustSave(t, repo, a, saved.ID, docsbot.CatOther)
	p4 := albumDoc(t, repo, a, "g1", "p4")
	unlisted := albumDoc(t, repo, a, "g1", "p5")
	other := albumDoc(t, repo, a, "g2", "q1")
	foreign := albumDoc(t, repo, b, "g1", "foreign")
	titleOf := func(user docsbot.UserID, id docsbot.DocumentID) string {
		t.Helper()
		doc, err := repo.DocumentByID(ctx, user, id)
		require.NoError(t, err)
		return doc.Title
	}
	savedTitle := titleOf(a, saved.ID)

	ordered := []docsbot.AlbumPart{{ID: p4.ID}, {ID: other.ID, Ext: ".gz"}, {ID: saved.ID}, {ID: p1.ID, Ext: ".p7s"}, {ID: foreign.ID}, {ID: p2.ID}}
	require.NoError(t, repo.NumberPendingAlbum(ctx, a, "g1", "Отпуск", ordered))

	require.Equal(t, "Отпуск (1)", titleOf(a, p4.ID), "the given order, not the arrival one")
	require.Equal(t, "Отпуск (2).p7s", titleOf(a, p1.ID), "numbers skip what is not pending in this album")
	require.Equal(t, "Отпуск (3)", titleOf(a, p2.ID))
	require.Empty(t, titleOf(a, unlisted.ID), "a document of the album that is not listed keeps its title")
	require.Equal(t, savedTitle, titleOf(a, saved.ID), "a saved document is untouched")
	require.Empty(t, titleOf(a, other.ID), "another album is untouched")
	require.Empty(t, titleOf(b, foreign.ID), "another user's album is untouched")
}

func TestDocuments_purgeStalePending(t *testing.T) {
	pool := dbtest.New(t)
	jobs := &marker{pool: pool}
	repo := newAdapters(pool, jobs)
	a := docsbot.UserID(makeUser(t, repo, 920).ID.String())
	b := docsbot.UserID(makeUser(t, repo, 921).ID.String())
	ctx := t.Context()

	stale := albumDoc(t, repo, a, "", "stale")
	staleOther := albumDoc(t, repo, b, "", "stale-b")
	fresh := albumDoc(t, repo, a, "", "fresh")
	oldSaved := albumDoc(t, repo, a, "", "old-saved")
	mustSave(t, repo, a, oldSaved.ID, docsbot.CatOther)
	inbox := albumDoc(t, repo, a, "", "old-inbox")
	_, saved, err := repo.SaveChosen(ctx, docsbot.SaveChoice{User: a, ID: inbox.ID, Category: docsbot.CatInbox, Backup: docsbot.BackupPending})
	require.NoError(t, err)
	require.True(t, saved)
	_, err = pool.Exec(ctx, `update documents set created_at = now() - interval '25 hours' where id in ($1::uuid, $2::uuid, $3::uuid, $4::uuid)`,
		string(stale.ID), string(staleOther.ID), string(oldSaved.ID), string(inbox.ID))
	require.NoError(t, err)

	n, err := repo.PurgeStalePending(ctx, time.Now().Add(-24*time.Hour))
	require.NoError(t, err)
	require.Equal(t, 2, n, "stale pending of every user")

	_, err = repo.DocumentByID(ctx, a, stale.ID)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = repo.DocumentByID(ctx, b, staleOther.ID)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	backupOf(t, repo, a, fresh.ID)
	backupOf(t, repo, a, oldSaved.ID)
	kept := backupOf(t, repo, a, inbox.ID)
	require.Equal(t, docsbot.StatusSaved, kept.Status, "a document saved to Inbox is not pending")
	require.Equal(t, docsbot.CatInbox, kept.Category)

	// A late tap on the old picker neither resaves nor queues a second upload.
	_, again, err := repo.SaveChosen(ctx, docsbot.SaveChoice{User: a, ID: inbox.ID, Category: docsbot.CatPassport, Backup: docsbot.BackupPending})
	require.NoError(t, err)
	require.False(t, again)
	require.Equal(t, 1, jobs.calls, "one upload job for the Inbox document")
	require.Equal(t, docsbot.CatInbox, backupOf(t, repo, a, inbox.ID).Category)
}

func TestDocuments_transferExcludesTooLarge(t *testing.T) {
	repo, user, _ := claimUsers(t)
	ctx := t.Context()
	plain := titled(t, repo, user, "plain", "plain")
	big := titled(t, repo, user, "big", "big")
	require.NoError(t, repo.SetBackupStatus(ctx, user, big.ID, docsbot.BackupTooLarge))

	require.Equal(t, []docsbot.DocumentID{plain.ID}, mustStartGrouped(t, repo, user, docsbot.ClaimNotBackedUp), "a too_large document is never claimed for transfer")
}

func TestDocuments_duplicateAfterDeleteCreatesNewDocument(t *testing.T) {
	repo, user, _ := twoUsers(t)
	ctx := t.Context()
	in := docsbot.IncomingFile{UserID: user, Kind: docsbot.KindDocument, FileID: "f", FileUniqueID: "same"}

	first, err := createDoc(ctx, repo, in)
	require.NoError(t, err)
	dup, err := repo.Admit(ctx, in, openLimits())
	require.NoError(t, err)
	require.Equal(t, docsbot.AdmissionDuplicate, dup.Outcome)
	require.Equal(t, first.ID, dup.Doc.ID, "a live duplicate answers by its document")

	_, err = repo.DeleteDocument(ctx, user, first.ID, docsbot.Binding{})
	require.NoError(t, err)
	again, err := createDoc(ctx, repo, in)
	require.NoError(t, err, "deletion is hard, so the same file can be stored again")
	require.NotEqual(t, first.ID, again.ID)
}

// Parallel sends of one file (a double tap, a forwarded album echo) race on the
// insert: exactly one document may result and every call must answer by it.
func TestReceive_parallelSendsOfOneFileCreateOneDocument(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	user := docsbot.UserID(makeUser(t, repo, 930).ID.String())
	svc := docsbot.NewService(docsbot.Ports{Repo: repo.Documents, Events: docsbottest.NoEvents{}})
	ctx := t.Context()

	const senders = 8
	sendAll := func(unique string) []docsbot.Reply {
		replies := make([]docsbot.Reply, senders)
		errs := make([]error, senders)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range senders {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				replies[i], errs[i] = svc.Receive(ctx, docsbot.IncomingFile{
					UserID: user, Kind: docsbot.KindDocument, FileID: "f-" + unique, FileUniqueID: unique,
				})
			}()
		}
		close(start)
		wg.Wait()
		for _, err := range errs {
			require.NoError(t, err)
		}
		return replies
	}
	count := func(unique string) (n int) {
		require.NoError(t, pool.QueryRow(ctx,
			`select count(*) from documents where user_id = $1::uuid and tg_file_unique_id = $2`, string(user), unique).Scan(&n))
		return n
	}

	for _, unique := range []string{"par-1", "par-2", "par-3", "par-4", "par-5"} {
		replies := sendAll(unique)
		require.Equal(t, 1, count(unique))
		var id docsbot.DocumentID
		for _, rep := range replies {
			need, ok := rep.(docsbot.NeedCategory)
			require.True(t, ok, "every sender is asked for the category")
			if id == "" {
				id = need.Doc.ID
			}
			require.Equal(t, id, need.Doc.ID, "all replies refer to the one document")
		}

		mustSave(t, repo, user, id, docsbot.CatOther)
		for _, rep := range sendAll(unique) {
			already, ok := rep.(docsbot.AlreadySaved)
			require.True(t, ok, "a saved file answers AlreadySaved")
			require.Equal(t, id, already.Doc.ID)
		}
		require.Equal(t, 1, count(unique))
	}
}

// Discarding an album after merging it must remove pending photos only and need
// no job: a pending document has no Drive copy.
func TestService_discardAlbumDeletesPendingOnly(t *testing.T) {
	repo, a, b := twoUsers(t)
	svc := docsbot.NewService(docsbot.Ports{Repo: repo.Documents, Syncs: repo.Documents, Events: docsbottest.NoEvents{}})
	ctx := t.Context()
	p1 := albumDoc(t, repo, a, "g1", "p1")
	p2 := albumDoc(t, repo, a, "g1", "p2")
	saved := albumDoc(t, repo, a, "g1", "p3")
	mustSave(t, repo, a, saved.ID, docsbot.CatOther)
	late := albumDoc(t, repo, a, "g1", "late")
	otherAlbum := albumDoc(t, repo, a, "g2", "q1")
	foreign := albumDoc(t, repo, b, "g1", "foreign")
	offered := []docsbot.DocumentID{p1.ID, p2.ID, saved.ID, otherAlbum.ID, foreign.ID}

	n, err := svc.DiscardAlbum(ctx, a, "g1", offered)

	require.NoError(t, err, "noJobs fails the test if a job was requested")
	require.Equal(t, 2, n)
	for _, id := range []docsbot.DocumentID{p1.ID, p2.ID} {
		_, err := repo.DocumentByID(ctx, a, id)
		require.ErrorIs(t, err, docsbot.ErrNotFound)
	}
	backupOf(t, repo, a, saved.ID)
	backupOf(t, repo, a, late.ID)
	backupOf(t, repo, a, otherAlbum.ID)
	backupOf(t, repo, b, foreign.ID)

	n, err = svc.DiscardAlbum(ctx, a, "g1", offered)
	require.NoError(t, err)
	require.Zero(t, n, "second call finds nothing")
	n, err = svc.DiscardAlbum(ctx, a, "", offered)
	require.NoError(t, err)
	require.Zero(t, n, "no album id deletes nothing")
}

// Files sent one by one and then as an album are saved by one choice, however old
// the first pickers are and however often the album comes: the limits do not count
// a file the user already has.
func TestReceive_filesSentAgainAsAnAlbumAreSavedTogether(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	user := docsbot.UserID(makeUser(t, repo, 950).ID.String())
	svc := docsbot.NewService(docsbot.Ports{Repo: repo.Documents, Uploads: repo.Documents, Events: docsbottest.NoEvents{}})
	ctx := t.Context()
	const files = 10
	ids := make([]docsbot.DocumentID, files)
	send := func(i int, group string) {
		t.Helper()
		in := sent(user, string(rune('a'+i)))
		in.MediaGroupID = group
		rep, err := svc.Receive(ctx, in)
		require.NoError(t, err)
		require.IsType(t, docsbot.NeedCategory{}, rep)
		ids[i] = rep.(docsbot.NeedCategory).Doc.ID
	}
	for _, group := range []string{"", "B", "C", "D"} {
		for i := range files {
			send(i, group)
		}
	}

	got, err := svc.ChooseCategoryGroup(ctx, user, ids[0], docsbot.CatReceipts)
	require.NoError(t, err)
	require.Len(t, got.Docs, files)
	for _, id := range ids { // the pickers of the single files and of the earlier albums
		again, err := svc.ChooseCategoryGroup(ctx, user, id, docsbot.CatOther)
		require.NoError(t, err)
		require.True(t, again.Already)
		one, err := svc.ChooseCategory(ctx, user, id, docsbot.CatOther)
		require.NoError(t, err)
		require.True(t, one.Already)
		require.Equal(t, docsbot.CatReceipts, backupOf(t, repo, user, id).Category)
	}
}
