//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// makeUser is a fixture: it inserts a user and returns it, failing the test on
// any error. Each test gets a fresh database, so no cleanup is needed.
func makeUser(t *testing.T, repo *adapters, tgID int64) postgres.User {
	t.Helper()
	u, err := repo.q.EnsureUser(t.Context(), postgres.EnsureUserParams{TgUserID: tgID, Lang: "ru"})
	require.NoError(t, err)
	return u
}

// adapters bundles every postgres adapter over one database, so a test reaches
// any port through one value; q is the sqlc layer for fixtures.
type adapters struct {
	*postgres.Documents
	*postgres.StatusMessages
	*postgres.Users
	*postgres.OAuthStore
	*postgres.FolderCache
	q *postgres.Queries
}

func newAdapters(pool *pgxpool.Pool, jobs postgres.JobInserter) *adapters {
	return &adapters{
		Documents:      postgres.NewDocuments(pool, jobs),
		StatusMessages: postgres.NewStatusMessages(pool),
		Users:          postgres.NewUsers(pool),
		OAuthStore:     postgres.NewOAuthStore(pool, noJobs{}),
		FolderCache:    postgres.NewFolderCache(pool),
		q:              postgres.New(pool),
	}
}

func newRepo(t *testing.T) *adapters {
	t.Helper()
	return newAdapters(dbtest.New(t), noJobs{}) // boots Postgres + applies migrations
}

// twoUsers returns a repo with users A and B.
func twoUsers(t *testing.T) (repo *adapters, a, b docsbot.UserID) {
	t.Helper()
	repo = newRepo(t)
	return repo, docsbot.UserID(makeUser(t, repo, 900).ID.String()), docsbot.UserID(makeUser(t, repo, 901).ID.String())
}

func titled(t *testing.T, repo *adapters, user docsbot.UserID, unique, title string) docsbot.Document {
	t.Helper()
	doc, err := createDoc(t.Context(), repo, docsbot.IncomingFile{
		UserID: user, Kind: docsbot.KindDocument, Title: title, FileID: "f-" + unique, FileUniqueID: unique,
	})
	require.NoError(t, err)
	mustSave(t, repo, user, doc.ID, docsbot.CatOther)
	return doc
}

// openLimits admits every file: fixtures that only need documents stay clear of the caps.
func openLimits() docsbot.IntakeLimits {
	return docsbot.IntakeLimits{MaxTotal: math.MaxInt32, MaxRecent: math.MaxInt32, MaxPending: math.MaxInt32}
}

// createDoc stores a pending document through Admit, as Receive does; a file
// the user already has is ErrDuplicateFile.
func createDoc(ctx context.Context, repo *adapters, in docsbot.IncomingFile) (docsbot.Document, error) {
	adm, err := repo.Admit(ctx, in, openLimits())
	if err != nil {
		return docsbot.Document{}, err
	}
	if adm.Outcome != docsbot.AdmissionCreated {
		return adm.Doc, docsbot.ErrDuplicateFile
	}
	return adm.Doc, nil
}

// sent is a received file of the user.
func sent(user docsbot.UserID, unique string) docsbot.IncomingFile {
	return docsbot.IncomingFile{UserID: user, Kind: docsbot.KindDocument, FileID: "f-" + unique, FileUniqueID: unique}
}

// waitBlockedBy waits until some session of the test database waits for a lock
// held by the session with pid.
func waitBlockedBy(t *testing.T, pool *pgxpool.Pool, pid uint32) {
	t.Helper()
	require.Eventually(t, func() bool {
		var blocked bool
		err := pool.QueryRow(t.Context(), `
			select exists (
				select from pg_stat_activity
				where datname = current_database() and $1::int = any(pg_blocking_pids(pid))
			)`, int64(pid)).Scan(&blocked)
		return err == nil && blocked
	}, 5*time.Second, 10*time.Millisecond, "the second session must wait for the first")
}

func backupOf(t *testing.T, repo *adapters, user docsbot.UserID, id docsbot.DocumentID) docsbot.Document {
	t.Helper()
	d, err := repo.DocumentByID(t.Context(), user, id)
	require.NoError(t, err)
	return d
}

func TestRepo_statusCheck(t *testing.T) {
	repo := newRepo(t)
	u := makeUser(t, repo, 250)

	_, err := repo.q.InsertDocument(t.Context(), postgres.InsertDocumentParams{
		UserID: u.ID, Status: "bogus", Kind: "document", Category: "x",
		Title: "t", TgFileID: "f", TgFileUniqueID: "uq",
	})
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23514", pgErr.Code, "check_violation on status")
}

func TestRepo_integrationsAndFolders(t *testing.T) {
	repo := newRepo(t)
	ctx := t.Context()
	u := makeUser(t, repo, 300)

	ig, err := repo.q.UpsertIntegration(ctx, postgres.UpsertIntegrationParams{
		UserID: u.ID, Bot: "docs", Provider: "google",
		RefreshTokenEnc: []byte{0x01, 0x02}, Status: "active",
	})
	require.NoError(t, err)

	// Upsert on the same key updates in place, not inserts.
	ig2, err := repo.q.UpsertIntegration(ctx, postgres.UpsertIntegrationParams{
		UserID: u.ID, Bot: "docs", Provider: "google",
		RefreshTokenEnc: []byte{0x03}, Status: "revoked",
	})
	require.NoError(t, err)
	require.Equal(t, ig.ID, ig2.ID)
	require.Equal(t, "revoked", ig2.Status)

	fold, err := repo.q.UpsertDriveFolder(ctx, postgres.UpsertDriveFolderParams{
		UserID: u.ID, Provider: "google", Category: "passport", DriveFolderID: "folder-1",
	})
	require.NoError(t, err)
	require.Equal(t, "folder-1", fold.DriveFolderID)

	fold2, err := repo.q.UpsertDriveFolder(ctx, postgres.UpsertDriveFolderParams{
		UserID: u.ID, Provider: "google", Category: "passport", DriveFolderID: "folder-2",
	})
	require.NoError(t, err)
	require.Equal(t, "folder-2", fold2.DriveFolderID)

	// Each cloud keeps its own folder for the same category.
	_, err = repo.q.UpsertDriveFolder(ctx, postgres.UpsertDriveFolderParams{
		UserID: u.ID, Provider: "yandex", Category: "passport", DriveFolderID: "folder-y",
	})
	require.NoError(t, err)

	require.NoError(t, repo.q.DeleteDriveFolder(ctx, postgres.DeleteDriveFolderParams{UserID: u.ID, Provider: "google", Category: "passport"}))
	_, err = repo.q.GetDriveFolder(ctx, postgres.GetDriveFolderParams{UserID: u.ID, Provider: "google", Category: "passport"})
	require.ErrorIs(t, err, pgx.ErrNoRows)
	yandex, err := repo.q.GetDriveFolder(ctx, postgres.GetDriveFolderParams{UserID: u.ID, Provider: "yandex", Category: "passport"})
	require.NoError(t, err)
	require.Equal(t, "folder-y", yandex.DriveFolderID)
}

// mustSave saves a pending document and requires that this call did the saving.
func mustSave(t *testing.T, repo *adapters, user docsbot.UserID, id docsbot.DocumentID, cat docsbot.Category) {
	t.Helper()
	_, saved, err := repo.SaveChosen(t.Context(), docsbot.SaveChoice{User: user, ID: id, Category: cat, Backup: docsbot.BackupNone})
	require.NoError(t, err)
	require.True(t, saved)
}

func TestSaveChosen_parallelTapsSaveOnce(t *testing.T) {
	repo, user := domainRepo(t)
	ctx := t.Context()
	doc, err := createDoc(ctx, repo, docsbot.IncomingFile{
		UserID: user, Kind: docsbot.KindDocument, FileID: "f-par", FileUniqueID: "u-par",
	})
	require.NoError(t, err)

	const taps = 8
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		wins  int
		start = make(chan struct{})
	)
	for range taps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, saved, err := repo.SaveChosen(ctx, docsbot.SaveChoice{User: user, ID: doc.ID, Category: docsbot.CatOther, Backup: docsbot.BackupNone})
			assert.NoError(t, err)
			if saved {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	require.Equal(t, 1, wins)

	// A second call on the saved document and one on a missing id save nothing.
	_, saved, err := repo.SaveChosen(ctx, docsbot.SaveChoice{User: user, ID: doc.ID, Category: docsbot.CatOther, Backup: docsbot.BackupNone})
	require.NoError(t, err)
	require.False(t, saved)
}

// Parallel saves of one user's untitled documents in one category pick their
// automatic titles one at a time under the owner lock: all distinct. Only saved
// documents of that category count as taken.
func TestSaveChosen_autoTitlesAreDistinct(t *testing.T) {
	repo, user := domainRepo(t)
	ctx := t.Context()
	const base = "Чеки — 02.01.2026"
	titled(t, repo, user, "taken", base) // saved under CatOther
	pending, err := createDoc(ctx, repo, docsbot.IncomingFile{UserID: user, Kind: docsbot.KindDocument, Title: base + " (2)", FileID: "f", FileUniqueID: "pending"})
	require.NoError(t, err)
	elsewhere := titled(t, repo, user, "elsewhere", base+" (3)")
	_, err = repo.SetCategory(ctx, user, elsewhere.ID, docsbot.CatReceipts, docsbot.Binding{})
	require.NoError(t, err)

	const saves = 6
	docs := make([]docsbot.DocumentID, saves)
	for i := range docs {
		docs[i] = albumDoc(t, repo, user, "", fmt.Sprintf("auto-%d", i)).ID
	}
	titles := make([]string, saves)
	errs := make([]error, saves)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, id := range docs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			titles[i], _, errs[i] = repo.SaveChosen(ctx, docsbot.SaveChoice{User: user, ID: id, Category: docsbot.CatOther, TitleBase: base, Backup: docsbot.BackupNone})
		}()
	}
	close(start)
	wg.Wait()

	want := make([]string, 0, saves)
	for n := 2; n < 2+saves; n++ {
		want = append(want, fmt.Sprintf("%s (%d)", base, n))
	}
	for i, id := range docs {
		require.NoError(t, errs[i])
		require.Equal(t, titles[i], backupOf(t, repo, user, id).Title, "the returned title is the stored one")
	}
	require.ElementsMatch(t, want, titles, "base is taken; the pending and the other category's titles are not")
	require.Equal(t, docsbot.StatusPending, backupOf(t, repo, user, pending.ID).Status)
}

// A failed upload enqueue rolls the whole save back: the document stays pending
// and untitled, and its automatic title is still free for the next save.
func TestSaveChosen_failedEnqueueKeepsTheTitleFree(t *testing.T) {
	pool := dbtest.New(t)
	failing := newAdapters(pool, uploadJobs{err: errBoom})
	repo := newAdapters(pool, noJobs{})
	user := docsbot.UserID(makeUser(t, repo, 700).ID.String())
	ctx := t.Context()
	const base = "Чеки — 02.01.2026"
	first := albumDoc(t, repo, user, "", "first")
	second := albumDoc(t, repo, user, "", "second")

	title, saved, err := failing.SaveChosen(ctx, docsbot.SaveChoice{User: user, ID: first.ID, Category: docsbot.CatReceipts, TitleBase: base, Backup: docsbot.BackupPending})

	require.ErrorIs(t, err, errBoom)
	require.False(t, saved)
	require.Empty(t, title)
	got := backupOf(t, repo, user, first.ID)
	require.Equal(t, docsbot.StatusPending, got.Status)
	require.Empty(t, got.Title)
	require.Equal(t, docsbot.BackupNone, got.BackupStatus)

	title, saved, err = repo.SaveChosen(ctx, docsbot.SaveChoice{User: user, ID: second.ID, Category: docsbot.CatReceipts, TitleBase: base, Backup: docsbot.BackupNone})
	require.NoError(t, err)
	require.True(t, saved)
	require.Equal(t, base, title, "the rolled-back save did not consume the title")
}

// numberBeforeSave numbers the album right before SaveChosen, after
// ChooseCategory has read the document with a blank title.
type numberBeforeSave struct {
	*postgres.Documents
	group, base string
}

func (n numberBeforeSave) SaveChosen(ctx context.Context, c docsbot.SaveChoice) (string, bool, error) {
	if err := n.NumberPendingAlbum(ctx, c.User, n.group, n.base, []docsbot.AlbumPart{{ID: c.ID}}); err != nil {
		return "", false, err
	}
	return n.Documents.SaveChosen(ctx, c)
}

// A title written after ChooseCategory read the document (album numbering)
// wins over the automatic one it asked for, and the reply shows that title.
func TestChooseCategory_titleWrittenBeforeTheSaveWins(t *testing.T) {
	repo, user := domainRepo(t)
	doc := albumDoc(t, repo, user, "alb", "p1")
	svc := docsbot.NewService(docsbot.Ports{
		Repo: repo.Documents, Uploads: numberBeforeSave{Documents: repo.Documents, group: "alb", base: "Отпуск"}, Events: docsbottest.NoEvents{},
	})

	got, err := svc.ChooseCategory(t.Context(), user, doc.ID, docsbot.CatOther)

	require.NoError(t, err)
	require.Equal(t, "Отпуск (1)", got.Doc.Title)
	stored := backupOf(t, repo, user, doc.ID)
	require.Equal(t, "Отпуск (1)", stored.Title, "the album title survives the save")
	require.Equal(t, docsbot.StatusSaved, stored.Status)
}

// noJobs is a JobInserter for tests where no job may be needed.
type noJobs struct{}

func (noJobs) CancelUploadsTx(context.Context, pgx.Tx, docsbot.UserID) error { return nil }

var (
	errUnexpectedJob = errors.New("unexpected job insert")
	errBoom          = errors.New("insert failed")
)

var _ postgres.JobInserter = noJobs{}

func (noJobs) InsertUpload(context.Context, pgx.Tx, docsbot.UserID, docsbot.DocumentID) (bool, error) {
	return false, errUnexpectedJob
}

func (noJobs) InsertSync(context.Context, pgx.Tx, docsbot.UserID, docsbot.DocumentID) error {
	return errUnexpectedJob
}

func (noJobs) CancelUserJobsTx(context.Context, pgx.Tx, docsbot.UserID) error { return nil }

func (noJobs) InsertTrash(context.Context, pgx.Tx, docsbot.UserID, docsbot.Provider, docsbot.RemoteRef) error {
	return errUnexpectedJob
}

// uploadJobs is a JobInserter whose upload insert returns a fixed result.
type uploadJobs struct {
	noJobs
	skipped bool
	err     error
}

func (u uploadJobs) InsertUpload(context.Context, pgx.Tx, docsbot.UserID, docsbot.DocumentID) (bool, error) {
	return u.skipped, u.err
}
