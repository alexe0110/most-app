//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
)

// syncEnv is a repo over a fresh database with two users.
type syncEnv struct {
	pool            *pgxpool.Pool
	repo            *adapters
	user, otherUser docsbot.UserID
}

func newSyncEnv(t *testing.T) syncEnv {
	t.Helper()
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	a, b := makeUser(t, repo, 1), makeUser(t, repo, 2)
	return syncEnv{
		pool: pool, repo: repo,
		user: docsbot.UserID(a.ID.String()), otherUser: docsbot.UserID(b.ID.String()),
	}
}

// with is a repo over the same database whose jobs go to ji.
func (e syncEnv) with(ji postgres.JobInserter) *adapters {
	return newAdapters(e.pool, ji)
}

// seed inserts a saved document with the given states and returns its id. A
// backed-up one gets a Google file "remote-<unique>".
func (e syncEnv) seed(t *testing.T, user docsbot.UserID, unique, backup, syncStatus string) docsbot.DocumentID {
	t.Helper()
	var id string
	remote, provider := "", ""
	if backup == "backed_up" {
		remote, provider = "remote-"+unique, string(docsbot.ProviderGoogle)
	}
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`insert into documents (user_id, status, kind, category, title, tg_file_id, tg_file_unique_id, backup_status, remote_id, backup_provider, sync_status)
		 values ($1::uuid, 'saved', 'document', 'other', 'Старое', $2, $3, $4, nullif($5, ''), nullif($6, ''), $7) returning id::text`,
		string(user), "file-"+unique, unique, backup, remote, provider, syncStatus).Scan(&id))
	return docsbot.DocumentID(id)
}

type row struct {
	Title, Category, Backup, Sync, TgFile string
	Remote, Provider                      string
	Meta                                  int
	Dirty                                 bool
}

func (e syncEnv) row(t *testing.T, id docsbot.DocumentID) row {
	t.Helper()
	var r row
	var remote, provider *string
	require.NoError(t, e.pool.QueryRow(t.Context(),
		`select title, category, backup_status, sync_status, tg_file_id, remote_id, backup_provider, meta_version, content_dirty
		 from documents where id = $1::uuid`, string(id)).
		Scan(&r.Title, &r.Category, &r.Backup, &r.Sync, &r.TgFile, &remote, &provider, &r.Meta, &r.Dirty))
	if remote != nil {
		r.Remote = *remote
	}
	if provider != nil {
		r.Provider = *provider
	}
	return r
}

// moveTo puts a backed-up document's file in another cloud; "" leaves it in Google.
func (e syncEnv) moveTo(t *testing.T, id docsbot.DocumentID, provider docsbot.Provider) {
	t.Helper()
	if provider == "" {
		return
	}
	_, err := e.pool.Exec(t.Context(), `update documents set backup_provider = $2 where id = $1::uuid and remote_id is not null`, string(id), string(provider))
	require.NoError(t, err)
}

func (e syncEnv) exists(t *testing.T, id docsbot.DocumentID) bool {
	t.Helper()
	var n int
	require.NoError(t, e.pool.QueryRow(t.Context(), `select count(*) from documents where id = $1::uuid`, string(id)).Scan(&n))
	return n == 1
}

// marker is the "job insert": it writes a row through the same transaction so a
// test can tell whether it committed or rolled back with the document change.
type marker struct {
	pool     *pgxpool.Pool
	calls    int
	fail     error
	remote   string           // the file id of the last trash job
	provider docsbot.Provider // the cloud of the last trash job
}

var _ postgres.JobInserter = (*marker)(nil)

func (m *marker) insert(ctx context.Context, tx pgx.Tx) error {
	m.calls++
	if _, err := tx.Exec(ctx, `insert into users (tg_user_id) select 9000 + count(*) from users where tg_user_id between 9000 and 9999`); err != nil {
		return err
	}
	return m.fail
}

func (m *marker) InsertUpload(ctx context.Context, tx pgx.Tx, _ docsbot.UserID, _ docsbot.DocumentID) (bool, error) {
	return false, m.insert(ctx, tx)
}

func (m *marker) InsertSync(ctx context.Context, tx pgx.Tx, _ docsbot.UserID, _ docsbot.DocumentID) error {
	return m.insert(ctx, tx)
}

func (m *marker) InsertTrash(ctx context.Context, tx pgx.Tx, _ docsbot.UserID, provider docsbot.Provider, remoteID string) error {
	m.remote, m.provider = remoteID, provider
	return m.insert(ctx, tx)
}

// deleteDoc deletes the document with trash wanted, the marker as the trash insert.
func (m *marker) deleteDoc(ctx context.Context, e syncEnv, user docsbot.UserID, id docsbot.DocumentID) error {
	_, err := e.with(m).DeleteDocument(ctx, user, id, docsbot.ProviderGoogle)
	return err
}

func (m *marker) committed(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, m.pool.QueryRow(t.Context(), `select count(*) from users where tg_user_id between 9000 and 9999`).Scan(&n))
	return n
}

func TestSyncs_titleAndCategoryDecideSyncInSQL(t *testing.T) {
	tests := []struct {
		name       string
		backup     string
		sync       string
		provider   docsbot.Provider // the file's cloud when not Google, the active one
		wantQueued bool
		wantSync   string
	}{
		{"backed up ok", "backed_up", "ok", "", true, "pending"},
		{"backed up failed", "backed_up", "failed", "", true, "pending"},
		{"backed up already pending", "backed_up", "pending", "", true, "pending"},
		{"backed up missing", "backed_up", "missing", "", false, "missing"},
		{"backed up to another cloud", "backed_up", "ok", "yandex", false, "ok"},
		{"another cloud keeps a stale pending", "backed_up", "pending", "yandex", false, "pending"},
		{"uploading", "uploading", "ok", "", false, "ok"},
		{"pending upload", "pending", "ok", "", false, "ok"},
		{"not on drive", "none", "ok", "", false, "ok"},
		{"failed upload", "failed", "ok", "", false, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()

			titleDoc := e.seed(t, e.user, "t", tt.backup, tt.sync)
			e.moveTo(t, titleDoc, tt.provider)
			m := &marker{pool: e.pool}
			queued, err := e.with(m).SetTitle(ctx, e.user, titleDoc, "Новое", docsbot.ProviderGoogle)
			require.NoError(t, err)
			require.Equal(t, tt.wantQueued, queued)
			r := e.row(t, titleDoc)
			require.Equal(t, "Новое", r.Title)
			require.Equal(t, tt.wantSync, r.Sync)
			require.Equal(t, 1, r.Meta)
			require.Equal(t, btoi(tt.wantQueued), m.calls, "job inserted exactly when queued")

			catDoc := e.seed(t, e.user, "c", tt.backup, tt.sync)
			e.moveTo(t, catDoc, tt.provider)
			m2 := &marker{pool: e.pool}
			queued, err = e.with(m2).SetCategory(ctx, e.user, catDoc, docsbot.CatPassport, docsbot.ProviderGoogle)
			require.NoError(t, err)
			require.Equal(t, tt.wantQueued, queued)
			r = e.row(t, catDoc)
			require.Equal(t, string(docsbot.CatPassport), r.Category)
			require.Equal(t, tt.wantSync, r.Sync)
			require.Equal(t, 1, r.Meta)
			require.Equal(t, btoi(tt.wantQueued), m2.calls, "job inserted exactly when queued")

			// Without an active cloud only the row changes: no sync state, no job.
			plain := &marker{pool: e.pool}
			plainTitle := e.seed(t, e.user, "pt", tt.backup, tt.sync)
			queued, err = e.with(plain).SetTitle(ctx, e.user, plainTitle, "Новое", "")
			require.NoError(t, err)
			require.False(t, queued)
			plainCat := e.seed(t, e.user, "pc", tt.backup, tt.sync)
			queued, err = e.with(plain).SetCategory(ctx, e.user, plainCat, docsbot.CatPassport, "")
			require.NoError(t, err)
			require.False(t, queued)
			require.Zero(t, plain.calls)
			r = e.row(t, plainTitle)
			require.Equal(t, "Новое", r.Title)
			require.Equal(t, tt.sync, r.Sync)
			require.Equal(t, 1, r.Meta)
			r = e.row(t, plainCat)
			require.Equal(t, string(docsbot.CatPassport), r.Category)
			require.Equal(t, tt.sync, r.Sync)
			require.Equal(t, 1, r.Meta)
		})
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestSyncs_failedInsertRollsBackTheChange(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	boom := errors.New("queue down")

	id := e.seed(t, e.user, "a", "backed_up", "ok")
	m := &marker{pool: e.pool, fail: boom}
	_, err := e.with(m).SetTitle(ctx, e.user, id, "Новое", docsbot.ProviderGoogle)
	require.ErrorIs(t, err, boom)
	require.Equal(t, row{Title: "Старое", Category: "other", Backup: "backed_up", Sync: "ok", TgFile: "file-a", Remote: "remote-a", Provider: "google"}, e.row(t, id))
	require.Zero(t, m.committed(t))

	_, err = e.with(m).SetCategory(ctx, e.user, id, docsbot.CatPassport, docsbot.ProviderGoogle)
	require.ErrorIs(t, err, boom)
	require.Equal(t, "other", e.row(t, id).Category)

	require.ErrorIs(t, m.deleteDoc(ctx, e, e.user, id), boom)
	require.True(t, e.exists(t, id), "delete rolled back with the failed job insert")

	require.ErrorIs(t, e.with(m).EnqueueSync(ctx, e.user, id), boom)
	require.Equal(t, "ok", e.row(t, id).Sync)

	failed := e.seed(t, e.user, "f", "backed_up", "failed")
	_, err = e.with(m).RetrySync(ctx, e.user, failed)
	require.ErrorIs(t, err, boom)
	require.Equal(t, "failed", e.row(t, failed).Sync)

	in := docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "new", FileUniqueID: "new-u", FileSize: 5, MIME: "application/pdf"}
	replaced, err := e.with(m).ReplaceContent(ctx, e.user, id, in, docsbot.ProviderGoogle)
	require.ErrorIs(t, err, boom)
	require.False(t, replaced)
	require.Equal(t, "file-a", e.row(t, id).TgFile)

	_, err = e.with(m).MarkBackedUp(ctx, e.user, e.seed(t, e.user, "u", "uploading", "ok"), docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-x", StartVersion: -1})
	require.ErrorIs(t, err, boom)
}

func TestSyncs_markBackedUpComparesVersion(t *testing.T) {
	tests := []struct {
		name         string
		bump         int // renames done while "uploading"
		wantQueued   bool
		wantSyncStat string
	}{
		{"unchanged", 0, false, "ok"},
		{"renamed during upload", 1, true, "pending"},
		{"renamed twice during upload", 2, true, "pending"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()
			id := e.seed(t, e.user, "a", "uploading", "ok")
			start := e.row(t, id).Meta
			for range tt.bump {
				_, err := e.with(&marker{pool: e.pool}).SetTitle(ctx, e.user, id, "Имя", docsbot.ProviderGoogle)
				require.NoError(t, err)
			}

			m := &marker{pool: e.pool}
			queued, err := e.with(m).MarkBackedUp(ctx, e.user, id, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-1", StartVersion: start})

			require.NoError(t, err)
			require.Equal(t, tt.wantQueued, queued)
			r := e.row(t, id)
			require.Equal(t, "backed_up", r.Backup)
			require.Equal(t, "drive-1", r.Remote)
			require.Equal(t, "google", r.Provider)
			require.Equal(t, tt.wantSyncStat, r.Sync)
			require.Equal(t, btoi(tt.wantQueued), m.calls)
		})
	}
}

func TestSyncs_markBackedUpGoneAndForeign(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "a", "uploading", "ok")
	m := &marker{pool: e.pool}

	_, err := e.with(m).MarkBackedUp(ctx, e.otherUser, id, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-1"})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	require.Equal(t, "uploading", e.row(t, id).Backup)
	require.Empty(t, e.row(t, id).Remote)

	_, err = e.repo.DeleteDocument(ctx, e.user, id, "")
	require.NoError(t, err)
	_, err = e.with(m).MarkBackedUp(ctx, e.user, id, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-1"})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = e.repo.MarkBackedUp(ctx, e.user, id, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-1"})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	require.Zero(t, m.calls)
}

func TestSyncs_scopedByUser(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "a", "backed_up", "failed")
	before := e.row(t, id)
	m := &marker{pool: e.pool}

	_, err := e.with(m).SetTitle(ctx, e.otherUser, id, "Чужое", docsbot.ProviderGoogle)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = e.with(m).SetCategory(ctx, e.otherUser, id, docsbot.CatPassport, docsbot.ProviderGoogle)
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	require.NoError(t, e.with(m).EnqueueSync(ctx, e.otherUser, id))
	queued, err := e.with(m).RetrySync(ctx, e.otherUser, id)
	require.NoError(t, err)
	require.False(t, queued)
	replaced, err := e.with(m).ReplaceContent(ctx, e.otherUser, id, docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "x", FileUniqueID: "xu"}, docsbot.ProviderGoogle)
	require.NoError(t, err)
	require.False(t, replaced)
	require.ErrorIs(t, m.deleteDoc(ctx, e, e.otherUser, id), docsbot.ErrNotFound)
	ok, err := e.repo.MarkSynced(ctx, e.otherUser, id, before.Meta, "foreign")
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, e.repo.SetRemoteID(ctx, e.otherUser, id, docsbot.ProviderGoogle, "foreign"))
	require.NoError(t, e.repo.SetSyncStatus(ctx, e.otherUser, id, docsbot.SyncOK, ""))
	claimed, err := e.repo.ClaimFailed(ctx, e.otherUser, id)
	require.NoError(t, err)
	require.False(t, claimed)

	require.Equal(t, before, e.row(t, id), "a foreign user changes nothing")
	require.Zero(t, m.calls, "and queues nothing")
}

func TestSyncs_enqueueSyncGuards(t *testing.T) {
	tests := []struct {
		name, backup, sync string
		wantCalls          int
		wantSync           string
	}{
		{"backed up ok", "backed_up", "ok", 1, "pending"},
		{"backed up failed", "backed_up", "failed", 1, "pending"},
		{"missing file", "backed_up", "missing", 0, "missing"},
		{"not backed up", "pending", "ok", 0, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", tt.backup, tt.sync)
			m := &marker{pool: e.pool}

			require.NoError(t, e.with(m).EnqueueSync(t.Context(), e.user, id))

			require.Equal(t, tt.wantCalls, m.calls)
			require.Equal(t, tt.wantSync, e.row(t, id).Sync)
		})
	}
	t.Run("gone document", func(t *testing.T) {
		e := newSyncEnv(t)
		m := &marker{pool: e.pool}
		require.NoError(t, e.with(m).EnqueueSync(t.Context(), e.user, "00000000-0000-0000-0000-000000000001"))
		require.Zero(t, m.calls)
	})
}

func TestSyncs_retrySyncClaimsOnce(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "a", "backed_up", "failed")
	m := &marker{pool: e.pool}

	queued, err := e.with(m).RetrySync(t.Context(), e.user, id)
	require.NoError(t, err)
	require.True(t, queued)
	queued, err = e.with(m).RetrySync(t.Context(), e.user, id)
	require.NoError(t, err)
	require.False(t, queued, "second tap")
	require.Equal(t, 1, m.calls)
	require.Equal(t, "pending", e.row(t, id).Sync)
}

func TestSyncs_deleteAndInsert(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "a", "backed_up", "ok")
	m := &marker{pool: e.pool}

	require.NoError(t, m.deleteDoc(t.Context(), e, e.user, id))
	require.False(t, e.exists(t, id))
	require.Equal(t, 1, m.committed(t), "delete and job commit together")

	require.ErrorIs(t, m.deleteDoc(t.Context(), e, e.user, id), docsbot.ErrNotFound)
	require.Equal(t, 1, m.calls, "second delete queues nothing")
}

func TestSyncs_replaceContentGuards(t *testing.T) {
	in := docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "new", FileUniqueID: "new-u", FileSize: 77, MIME: "application/pdf"}
	tests := []struct {
		name, backup, sync string
		wantReplaced       bool
		wantCalls          int
		wantDirty          bool
		wantSync           string
	}{
		{"backed up", "backed_up", "ok", true, 1, true, "pending"},
		{"backed up after failed sync", "backed_up", "failed", true, 1, true, "pending"},
		{"sync in flight", "backed_up", "pending", false, 0, false, "pending"},
		{"drive file missing", "backed_up", "missing", false, 0, false, "missing"},
		{"uploading", "uploading", "ok", false, 0, false, "ok"},
		{"upload queued", "pending", "ok", false, 0, false, "ok"},
		{"not on drive", "none", "ok", true, 0, false, "ok"},
		{"failed upload", "failed", "ok", true, 0, false, "ok"},
		{"too large", "too_large", "ok", true, 0, false, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", tt.backup, tt.sync)
			m := &marker{pool: e.pool}

			replaced, err := e.with(m).ReplaceContent(t.Context(), e.user, id, in, docsbot.ProviderGoogle)

			require.NoError(t, err)
			require.Equal(t, tt.wantReplaced, replaced)
			require.Equal(t, tt.wantCalls, m.calls)
			r := e.row(t, id)
			require.Equal(t, tt.wantDirty, r.Dirty)
			require.Equal(t, tt.wantSync, r.Sync)
			require.Equal(t, "Старое", r.Title)
			require.Equal(t, "other", r.Category)
			if tt.wantReplaced {
				require.Equal(t, "new", r.TgFile)
				require.Equal(t, 1, r.Meta)
			} else {
				require.Equal(t, "file-a", r.TgFile)
				require.Zero(t, r.Meta)
			}
		})
	}
}

func TestSyncs_replaceContentDuplicateFile(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "a", "backed_up", "ok")
	e.seed(t, e.user, "taken", "none", "ok")
	m := &marker{pool: e.pool}

	replaced, err := e.with(m).ReplaceContent(t.Context(), e.user, id,
		docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "x", FileUniqueID: "taken"}, docsbot.ProviderGoogle)

	require.ErrorIs(t, err, docsbot.ErrDuplicateFile)
	require.False(t, replaced)
	require.Zero(t, m.calls)
	require.Equal(t, row{Title: "Старое", Category: "other", Backup: "backed_up", Sync: "ok", TgFile: "file-a", Remote: "remote-a", Provider: "google"}, e.row(t, id))

	// The same file id under another user is not a duplicate.
	e.seed(t, e.otherUser, "other-user-file", "none", "ok")
	replaced, err = e.with(m).ReplaceContent(t.Context(), e.user, id,
		docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "y", FileUniqueID: "other-user-file"}, docsbot.ProviderGoogle)
	require.NoError(t, err)
	require.True(t, replaced)
}

func TestSyncs_markSyncedChecksVersionAndState(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "a", "backed_up", "ok")
	_, err := e.with(&marker{pool: e.pool}).SetTitle(ctx, e.user, id, "Новое", docsbot.ProviderGoogle)
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `update documents set content_dirty = true where id = $1::uuid`, string(id))
	require.NoError(t, err)

	stale, err := e.repo.MarkSynced(ctx, e.user, id, 0, "stale")
	require.NoError(t, err)
	require.False(t, stale, "meta_version moved on")
	r := e.row(t, id)
	require.Equal(t, "pending", r.Sync)
	require.Equal(t, "remote-a", r.Remote, "a lost MarkSynced keeps the remote id")

	won, err := e.repo.MarkSynced(ctx, e.user, id, 1, "remote-moved")
	require.NoError(t, err)
	require.True(t, won)
	r = e.row(t, id)
	require.Equal(t, "ok", r.Sync)
	require.False(t, r.Dirty)
	require.Equal(t, "remote-moved", r.Remote, "the current remote id is stored")
	require.Equal(t, string(docsbot.ProviderGoogle), r.Provider)

	again, err := e.repo.MarkSynced(ctx, e.user, id, 1, "again")
	require.NoError(t, err)
	require.False(t, again, "no longer pending")
	require.Equal(t, "remote-moved", e.row(t, id).Remote)
}

func TestSyncs_setRemoteIDOnlyOnTheSameProvider(t *testing.T) {
	tests := []struct {
		name         string
		backup       string
		provider     string // overrides the seeded backup_provider when set
		wantRemote   string
		wantProvider string
	}{
		{name: "same provider is updated", backup: "backed_up", wantRemote: "remote-new", wantProvider: "google"},
		{name: "another provider is left", backup: "backed_up", provider: "yandex", wantRemote: "remote-a", wantProvider: "yandex"},
		{name: "no provider is left", backup: "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()
			id := e.seed(t, e.user, "a", tt.backup, "ok")
			if tt.provider != "" {
				_, err := e.pool.Exec(ctx, `update documents set backup_provider = $2 where id = $1::uuid`, string(id), tt.provider)
				require.NoError(t, err)
			}
			_, err := e.with(&marker{pool: e.pool}).SetTitle(ctx, e.user, id, "Новое", docsbot.ProviderGoogle)
			require.NoError(t, err)
			before := e.row(t, id)

			require.NoError(t, e.repo.SetRemoteID(ctx, e.user, id, docsbot.ProviderGoogle, "remote-new"))

			r := e.row(t, id)
			require.Equal(t, tt.wantRemote, r.Remote)
			require.Equal(t, tt.wantProvider, r.Provider)
			require.Equal(t, before.Meta, r.Meta, "meta_version is not checked nor bumped")
			require.Equal(t, before.Sync, r.Sync)
		})
	}
}

func TestSyncs_claimFailedTakesBackedUpMissing(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()

	missing := e.seed(t, e.user, "m", "backed_up", "missing")
	okDoc := e.seed(t, e.user, "o", "backed_up", "ok")
	failed := e.seed(t, e.user, "f", "failed", "ok")
	uploading := e.seed(t, e.user, "u", "uploading", "ok")

	got, err := e.repo.ClaimFailed(ctx, e.user, missing)
	require.NoError(t, err)
	require.True(t, got)
	r := e.row(t, missing)
	require.Equal(t, "pending", r.Backup)
	require.Equal(t, "ok", r.Sync)
	require.Empty(t, r.Remote, "stale file id dropped")
	require.Empty(t, r.Provider, "the re-upload may go to another cloud")

	again, err := e.repo.ClaimFailed(ctx, e.user, missing)
	require.NoError(t, err)
	require.False(t, again, "second tap")

	for _, id := range []docsbot.DocumentID{okDoc, uploading} {
		got, err = e.repo.ClaimFailed(ctx, e.user, id)
		require.NoError(t, err)
		require.False(t, got)
	}
	got, err = e.repo.ClaimFailed(ctx, e.user, failed)
	require.NoError(t, err)
	require.True(t, got)
	require.Equal(t, row{Title: "Старое", Category: "other", Backup: "backed_up", Sync: "ok", TgFile: "file-o", Remote: "remote-o", Provider: "google"},
		e.row(t, okDoc), "a healthy file keeps its id and cloud")
}

// A document whose file was replaced and then went missing is re-uploaded from
// the new Telegram file, so the stale content_dirty flag must not survive the
// claim (otherwise the next sync re-sends the content that was just uploaded).
func TestSyncs_claimFailedClearsContentDirty(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "m", "backed_up", "missing")
	_, err := e.pool.Exec(t.Context(), `update documents set content_dirty = true where id = $1::uuid`, string(id))
	require.NoError(t, err)

	got, err := e.repo.ClaimFailed(t.Context(), e.user, id)

	require.NoError(t, err)
	require.True(t, got)
	require.False(t, e.row(t, id).Dirty)
}

func TestSyncs_replaceContentChangesKind(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "a", "backed_up", "ok")
	_, err := e.pool.Exec(t.Context(), `update documents set kind = 'photo' where id = $1::uuid`, string(id))
	require.NoError(t, err)
	m := &marker{pool: e.pool}

	replaced, err := e.with(m).ReplaceContent(t.Context(), e.user, id,
		docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "pdf", FileUniqueID: "pdf-u", MIME: "application/pdf"}, docsbot.ProviderGoogle)

	require.NoError(t, err)
	require.True(t, replaced)
	var kind string
	require.NoError(t, e.pool.QueryRow(t.Context(), `select kind from documents where id = $1::uuid`, string(id)).Scan(&kind))
	require.Equal(t, "document", kind, "a photo replaced by a PDF must be sent as a document")
}

func TestSyncs_replaceContentOutsideTheActiveCloudChangesOnlyTheRow(t *testing.T) {
	tests := []struct {
		name     string
		cloud    docsbot.Provider
		provider docsbot.Provider // the file's cloud when not Google
	}{
		{"no active cloud", "", ""},
		{"file in another cloud", docsbot.ProviderGoogle, "yandex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", "backed_up", "ok")
			e.moveTo(t, id, tt.provider)
			m := &marker{pool: e.pool}

			replaced, err := e.with(m).ReplaceContent(t.Context(), e.user, id,
				docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "n", FileUniqueID: "n-u"}, tt.cloud)

			require.NoError(t, err)
			require.True(t, replaced)
			got := e.row(t, id)
			require.Equal(t, "n", got.TgFile)
			require.Equal(t, "ok", got.Sync)
			require.False(t, got.Dirty)
			require.Zero(t, m.calls)
		})
	}
}

func TestSyncs_deleteDecidesOnTheDeletedRow(t *testing.T) {
	tests := []struct {
		name       string
		backup     string
		sync       string
		cloud      docsbot.Provider // the active cloud
		provider   docsbot.Provider // overrides the seeded cloud
		wantKept   bool
		wantInsert int
		wantCloud  docsbot.Provider
	}{
		{"backed up to the active cloud: trash queued", "backed_up", "ok", docsbot.ProviderGoogle, "", false, 1, docsbot.ProviderGoogle},
		{"backed up to yandex, yandex active: trashed there", "backed_up", "ok", "yandex", "yandex", false, 1, "yandex"},
		{"backed up to yandex, google active: file kept", "backed_up", "ok", docsbot.ProviderGoogle, "yandex", true, 0, ""},
		{"backed up, no active cloud: file kept", "backed_up", "ok", "", "", true, 0, ""},
		{"remote file missing: nothing to trash or keep", "backed_up", "missing", docsbot.ProviderGoogle, "", false, 0, ""},
		{"not on drive: plain delete", "none", "ok", docsbot.ProviderGoogle, "", false, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", tt.backup, tt.sync)
			e.moveTo(t, id, tt.provider)
			m := &marker{pool: e.pool}

			kept, err := e.with(m).DeleteDocument(t.Context(), e.user, id, tt.cloud)

			require.NoError(t, err)
			require.Equal(t, tt.wantKept, kept)
			require.False(t, e.exists(t, id))
			if tt.wantInsert == 1 {
				require.Equal(t, "remote-a", m.remote)
				require.Equal(t, tt.wantCloud, m.provider, "the cloud comes from the row")
			} else {
				require.Empty(t, m.remote)
			}
		})
	}
}

// The failed state keeps its reason (the card picks the button by it) until the
// next status change clears it.
func TestSyncs_setSyncStatusStoresAndClearsReason(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "a", "backed_up", "pending")

	require.NoError(t, e.repo.SetSyncStatus(ctx, e.user, id, docsbot.SyncFailed, docsbot.SyncReasonRevoked))
	got := backupOf(t, e.repo, e.user, id)
	require.Equal(t, docsbot.SyncFailed, got.SyncStatus)
	require.Equal(t, docsbot.SyncReasonRevoked, got.SyncReason)

	require.NoError(t, e.repo.SetSyncStatus(ctx, e.user, id, docsbot.SyncPending, ""))
	got = backupOf(t, e.repo, e.user, id)
	require.Equal(t, docsbot.SyncPending, got.SyncStatus)
	require.Empty(t, got.SyncReason)
}

func TestSyncs_enqueueSyncBumpsVersionAndClock(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "a", "backed_up", "ok")
	_, err := e.pool.Exec(t.Context(), `update documents set updated_at = now() - interval '2 days' where id = $1::uuid`, string(id))
	require.NoError(t, err)
	before := e.row(t, id)

	require.NoError(t, e.with(&marker{pool: e.pool}).EnqueueSync(t.Context(), e.user, id))

	after := e.row(t, id)
	require.Equal(t, before.Meta+1, after.Meta, "a stale parallel MarkSynced must lose")
	var fresh bool
	require.NoError(t, e.pool.QueryRow(t.Context(), `select updated_at > now() - interval '1 minute' from documents where id = $1::uuid`, string(id)).Scan(&fresh))
	require.True(t, fresh, "the stuck clock starts at enqueue")
}

func TestSyncs_stuckSyncsListsOnlyOldPendingBackedUp(t *testing.T) {
	e := newSyncEnv(t)
	// Both users have an active Google integration; only e.user chose Google.
	for _, u := range []docsbot.UserID{e.user, e.otherUser} {
		_, err := e.pool.Exec(t.Context(), `insert into integrations (user_id, bot, provider, status) values ($1::uuid, 'docs', 'google', 'active')`, string(u))
		require.NoError(t, err)
	}
	_, err := e.pool.Exec(t.Context(), `insert into docs_settings (user_id, storage_provider) values ($1::uuid, 'google')`, string(e.user))
	require.NoError(t, err)
	stuck := e.seed(t, e.user, "stuck", "backed_up", "pending")
	fresh := e.seed(t, e.user, "fresh", "backed_up", "pending")
	okDoc := e.seed(t, e.user, "ok", "backed_up", "ok")
	notBacked := e.seed(t, e.user, "nb", "uploading", "pending")
	notChosen := e.seed(t, e.otherUser, "nc", "backed_up", "pending")
	for _, id := range []docsbot.DocumentID{stuck, okDoc, notBacked, notChosen} {
		_, err := e.pool.Exec(t.Context(), `update documents set updated_at = now() - interval '2 hours' where id = $1::uuid`, string(id))
		require.NoError(t, err)
	}
	_ = fresh

	got, err := e.repo.StuckSyncs(t.Context(), time.Now().Add(-time.Hour), 10)

	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, stuck, got[0].ID)
}

func TestSyncs_claimFailedRetryKeepsClockFresh(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "a", "backed_up", "failed")
	_, err := e.pool.Exec(t.Context(), `update documents set updated_at = now() - interval '2 days' where id = $1::uuid`, string(id))
	require.NoError(t, err)

	queued, err := e.with(&marker{pool: e.pool}).RetrySync(t.Context(), e.user, id)

	require.NoError(t, err)
	require.True(t, queued)
	var fresh bool
	require.NoError(t, e.pool.QueryRow(t.Context(), `select updated_at > now() - interval '1 minute' from documents where id = $1::uuid`, string(id)).Scan(&fresh))
	require.True(t, fresh)
}

func TestSyncs_transitionSyncStatusIsConditional(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	tests := []struct {
		name       string
		backup     string
		sync       string
		from, to   docsbot.SyncStatus
		wantMoved  bool
		wantStatus string
		remote     string // the Drive file id checked; "" means the row's own
	}{
		{"ok -> missing", "backed_up", "ok", docsbot.SyncOK, docsbot.SyncMissing, true, "missing", ""},
		{"missing -> ok", "backed_up", "missing", docsbot.SyncMissing, docsbot.SyncOK, true, "ok", ""},
		{"pending is not overwritten", "backed_up", "pending", docsbot.SyncOK, docsbot.SyncMissing, false, "pending", ""},
		{"failed is not overwritten", "backed_up", "failed", docsbot.SyncOK, docsbot.SyncMissing, false, "failed", ""},
		{"not backed up is untouched", "failed", "ok", docsbot.SyncOK, docsbot.SyncMissing, false, "ok", ""},
		{"re-uploaded file is not marked missing", "backed_up", "ok", docsbot.SyncOK, docsbot.SyncMissing, false, "ok", "remote-old"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unique := "tr" + string(rune('a'+i))
			id := e.seed(t, e.user, unique, tt.backup, tt.sync)
			before := e.row(t, id)
			remote := tt.remote
			if remote == "" {
				remote = "remote-" + unique
			}

			moved, err := e.repo.TransitionSyncStatus(ctx, e.user, id, remote, tt.from, tt.to)

			require.NoError(t, err)
			require.Equal(t, tt.wantMoved, moved)
			got := e.row(t, id)
			require.Equal(t, tt.wantStatus, got.Sync)
			require.Equal(t, before.Meta, got.Meta, "meta_version is not bumped")

			// A foreign user never moves it.
			moved, err = e.repo.TransitionSyncStatus(ctx, e.otherUser, id, remote, docsbot.SyncOK, docsbot.SyncMissing)
			require.NoError(t, err)
			require.False(t, moved)
		})
	}
}

func TestSyncs_pageCountOnBackedUpAndReplace(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()

	// MarkBackedUp records pages when known and keeps the stored value otherwise.
	id := e.seed(t, e.user, "pg1", "uploading", "ok")
	_, err := e.repo.MarkBackedUp(ctx, e.user, id, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-1", Pages: 5})
	require.NoError(t, err)
	require.Equal(t, 5, e.pages(t, id))

	id2 := e.seed(t, e.user, "pg2", "uploading", "ok")
	_, err = e.repo.MarkBackedUp(ctx, e.user, id2, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-2"})
	require.NoError(t, err)
	require.Zero(t, e.pages(t, id2), "unknown stays unknown")

	// coalesce: an unknown count never wipes a known one.
	id3 := e.seed(t, e.user, "pg3", "uploading", "ok")
	_, err = e.pool.Exec(ctx, `update documents set page_count = 9 where id = $1::uuid`, string(id3))
	require.NoError(t, err)
	_, err = e.repo.MarkBackedUp(ctx, e.user, id3, docsbot.BackedUp{Provider: docsbot.ProviderGoogle, RemoteID: "drive-3"})
	require.NoError(t, err)
	require.Equal(t, 9, e.pages(t, id3))

	// ReplaceContent swaps the file, so its page count follows the new file, known or not.
	id4 := e.seed(t, e.user, "pg4", "none", "ok")
	_, err = e.pool.Exec(ctx, `update documents set page_count = 9 where id = $1::uuid`, string(id4))
	require.NoError(t, err)
	in := docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "n1", FileUniqueID: "n1u", MIME: "application/pdf", PageCount: 2}
	replaced, err := e.repo.ReplaceContent(ctx, e.user, id4, in, "")
	require.NoError(t, err)
	require.True(t, replaced)
	require.Equal(t, 2, e.pages(t, id4))
	_, err = e.pool.Exec(ctx, `update documents set image_width = 800, image_height = 600 where id = $1::uuid`, string(id4))
	require.NoError(t, err)
	in = docsbot.IncomingFile{Kind: docsbot.KindPhoto, FileID: "n2", FileUniqueID: "n2u"}
	replaced, err = e.repo.ReplaceContent(ctx, e.user, id4, in, "")
	require.NoError(t, err)
	require.True(t, replaced)
	require.Zero(t, e.pages(t, id4), "a file of unknown length does not keep the old file's pages")
	var w, h *int
	require.NoError(t, e.pool.QueryRow(ctx, `select image_width, image_height from documents where id = $1::uuid`, string(id4)).Scan(&w, &h))
	require.Nil(t, w, "a replaced file never shows the old pixel size")
	require.Nil(t, h)
}

// pages reads the stored page count (0 for null).
func (e syncEnv) pages(t *testing.T, id docsbot.DocumentID) int {
	t.Helper()
	var n *int
	require.NoError(t, e.pool.QueryRow(t.Context(), `select page_count from documents where id = $1::uuid`, string(id)).Scan(&n))
	if n == nil {
		return 0
	}
	return *n
}
