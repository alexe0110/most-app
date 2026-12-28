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

func (e syncEnv) exists(t *testing.T, id docsbot.DocumentID) bool {
	t.Helper()
	var n int
	require.NoError(t, e.pool.QueryRow(t.Context(), `select count(*) from documents where id = $1::uuid`, string(id)).Scan(&n))
	return n == 1
}

// active is the binding of a connected cloud p whose account is not known: it
// acts on every copy in p. "" is no cloud.
func active(p docsbot.Provider) docsbot.Binding {
	if p == "" {
		return docsbot.Binding{}
	}
	return docsbot.Binding{Provider: p, Active: true}
}

// marker is the "job insert": it writes a row through the same transaction so a
// test can tell whether it committed or rolled back with the document change.
type marker struct {
	noJobs
	pool     *pgxpool.Pool
	calls    int
	fail     error
	remote   string             // the file id of the last trash job
	provider docsbot.Provider   // the cloud of the last trash job
	account  docsbot.AccountKey // the copy's account of the last trash job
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

func (m *marker) InsertTrash(ctx context.Context, tx pgx.Tx, _ docsbot.UserID, provider docsbot.Provider, file docsbot.RemoteRef) error {
	m.remote, m.provider, m.account = file.RemoteID, provider, file.Account
	return m.insert(ctx, tx)
}

// deleteDoc deletes the document with trash wanted, the marker as the trash insert.
func (m *marker) deleteDoc(ctx context.Context, e syncEnv, user docsbot.UserID, id docsbot.DocumentID) error {
	_, err := e.with(m).DeleteDocument(ctx, user, id, active(docsbot.ProviderGoogle))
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
		wantQueued bool
		wantSync   string
	}{
		{"backed up ok", "backed_up", "ok", true, "pending"},
		{"backed up failed", "backed_up", "failed", true, "pending"},
		{"backed up already pending", "backed_up", "pending", true, "pending"},
		{"backed up missing", "backed_up", "missing", false, "missing"},
		{"uploading", "uploading", "ok", false, "ok"},
		{"pending upload", "pending", "ok", false, "ok"},
		{"not on drive", "none", "ok", false, "ok"},
		{"failed upload", "failed", "ok", false, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()

			titleDoc := e.seed(t, e.user, "t", tt.backup, tt.sync)
			m := &marker{pool: e.pool}
			queued, err := e.with(m).SetTitle(ctx, e.user, titleDoc, "Новое", active(docsbot.ProviderGoogle))
			require.NoError(t, err)
			require.Equal(t, tt.wantQueued, queued)
			r := e.row(t, titleDoc)
			require.Equal(t, "Новое", r.Title)
			require.Equal(t, tt.wantSync, r.Sync)
			require.Equal(t, 1, r.Meta)
			require.Equal(t, btoi(tt.wantQueued), m.calls, "job inserted exactly when queued")

			catDoc := e.seed(t, e.user, "c", tt.backup, tt.sync)
			m2 := &marker{pool: e.pool}
			queued, err = e.with(m2).SetCategory(ctx, e.user, catDoc, docsbot.CatPassport, active(docsbot.ProviderGoogle))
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
			queued, err = e.with(plain).SetTitle(ctx, e.user, plainTitle, "Новое", docsbot.Binding{})
			require.NoError(t, err)
			require.False(t, queued)
			plainCat := e.seed(t, e.user, "pc", tt.backup, tt.sync)
			queued, err = e.with(plain).SetCategory(ctx, e.user, plainCat, docsbot.CatPassport, docsbot.Binding{})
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
	_, err := e.with(m).SetTitle(ctx, e.user, id, "Новое", active(docsbot.ProviderGoogle))
	require.ErrorIs(t, err, boom)
	require.Equal(t, row{Title: "Старое", Category: "other", Backup: "backed_up", Sync: "ok", TgFile: "file-a", Remote: "remote-a", Provider: "google"}, e.row(t, id))
	require.Zero(t, m.committed(t))

	_, err = e.with(m).SetCategory(ctx, e.user, id, docsbot.CatPassport, active(docsbot.ProviderGoogle))
	require.ErrorIs(t, err, boom)
	require.Equal(t, "other", e.row(t, id).Category)

	require.ErrorIs(t, m.deleteDoc(ctx, e, e.user, id), boom)
	require.True(t, e.exists(t, id), "delete rolled back with the failed job insert")

	failed := e.seed(t, e.user, "f", "backed_up", "failed")
	_, err = e.with(m).RetrySync(ctx, e.user, failed)
	require.ErrorIs(t, err, boom)
	require.Equal(t, "failed", e.row(t, failed).Sync)

	in := docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "new", FileUniqueID: "new-u", FileSize: 5, MIME: "application/pdf"}
	replaced, err := e.with(m).ReplaceContent(ctx, e.user, id, in, active(docsbot.ProviderGoogle))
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
				_, err := e.with(&marker{pool: e.pool}).SetTitle(ctx, e.user, id, "Имя", active(docsbot.ProviderGoogle))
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

	_, err = e.repo.DeleteDocument(ctx, e.user, id, docsbot.Binding{})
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

	_, err := e.with(m).SetTitle(ctx, e.otherUser, id, "Чужое", active(docsbot.ProviderGoogle))
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	_, err = e.with(m).SetCategory(ctx, e.otherUser, id, docsbot.CatPassport, active(docsbot.ProviderGoogle))
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	queued, err := e.with(m).RetrySync(ctx, e.otherUser, id)
	require.NoError(t, err)
	require.False(t, queued)
	replaced, err := e.with(m).ReplaceContent(ctx, e.otherUser, id, docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "x", FileUniqueID: "xu"}, active(docsbot.ProviderGoogle))
	require.NoError(t, err)
	require.False(t, replaced)
	require.ErrorIs(t, m.deleteDoc(ctx, e, e.otherUser, id), docsbot.ErrNotFound)
	doc := backupOf(t, e.repo, e.user, id)
	ok, err := e.repo.ClaimRemoteSync(ctx, e.otherUser, doc)
	require.NoError(t, err)
	require.False(t, ok)
	_, err = e.repo.CompleteRemoteSync(ctx, e.otherUser, doc, docsbot.RemoteSyncOutcome{RemoteID: "foreign", Status: docsbot.SyncOK})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	claimed, err := e.with(m).RetryUpload(ctx, e.otherUser, id, docsbot.CardMessage{})
	require.NoError(t, err)
	require.False(t, claimed)

	require.Equal(t, before, e.row(t, id), "a foreign user changes nothing")
	require.Zero(t, m.calls, "and queues nothing")
}

func TestSyncs_retrySyncGuards(t *testing.T) {
	tests := []struct {
		name, backup, sync, reason string
		wantQueued                 bool
		wantSync                   string
	}{
		{"backed up failed", "backed_up", "failed", "", true, "pending"},
		{"backed up ok", "backed_up", "ok", "", false, "ok"},
		{"missing file", "backed_up", "missing", "", false, "missing"},
		{"not backed up", "pending", "failed", "", false, "failed"},
		{"left to the user", "backed_up", "failed", "manual", false, "failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", tt.backup, tt.sync)
			_, err := e.pool.Exec(t.Context(), `update documents set sync_reason = nullif($2, '') where id = $1::uuid`, string(id), tt.reason)
			require.NoError(t, err)
			m := &marker{pool: e.pool}

			queued, err := e.with(m).RetrySync(t.Context(), e.user, id)

			require.NoError(t, err)
			require.Equal(t, tt.wantQueued, queued)
			require.Equal(t, btoi(tt.wantQueued), m.calls, "job inserted exactly when queued")
			require.Equal(t, tt.wantSync, e.row(t, id).Sync)
		})
	}
	t.Run("gone document", func(t *testing.T) {
		e := newSyncEnv(t)
		m := &marker{pool: e.pool}
		queued, err := e.with(m).RetrySync(t.Context(), e.user, "00000000-0000-0000-0000-000000000001")
		require.NoError(t, err)
		require.False(t, queued)
		require.Zero(t, m.calls)
	})
}

// A change without a confirmed result may be made again only where a repeat is
// harmless. Every query that decides it agrees with Document.PlaceRepeatable.
func TestSyncs_unconfirmedChange(t *testing.T) {
	tests := []struct {
		name     string
		provider docsbot.Provider
		dirty    bool
		want     bool
	}{
		{"google", docsbot.ProviderGoogle, false, true},
		{"google, new content", docsbot.ProviderGoogle, true, false},
		{"yandex", docsbot.ProviderYandex, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			ctx := t.Context()
			seed := func(uniq string, sync docsbot.SyncStatus, reason string) docsbot.DocumentID {
				id := e.seed(t, e.user, uniq, "backed_up", string(sync))
				_, err := e.pool.Exec(ctx, `update documents set sync_reason = $2, backup_provider = $3, content_dirty = $4 where id = $1::uuid`,
					string(id), reason, string(tt.provider), tt.dirty)
				require.NoError(t, err)
				return id
			}
			require.Equal(t, tt.want, backupOf(t, e.repo, e.user, seed("rule", docsbot.SyncFailed, docsbot.SyncReasonUncertain)).PlaceRepeatable())

			actions := map[string]func(postgres.JobInserter, docsbot.DocumentID) (bool, error){
				"rename": func(m postgres.JobInserter, id docsbot.DocumentID) (bool, error) {
					return e.with(m).SetTitle(ctx, e.user, id, "Новое", active(tt.provider))
				},
				"category": func(m postgres.JobInserter, id docsbot.DocumentID) (bool, error) {
					return e.with(m).SetCategory(ctx, e.user, id, docsbot.CatPassport, active(tt.provider))
				},
				"retry": func(m postgres.JobInserter, id docsbot.DocumentID) (bool, error) {
					return e.with(m).RetrySync(ctx, e.user, id)
				},
			}
			for name, act := range actions {
				id := seed(name, docsbot.SyncFailed, docsbot.SyncReasonUncertain)
				m := &marker{pool: e.pool}
				queued, err := act(m, id)
				require.NoError(t, err)
				require.Equal(t, tt.want, queued, name)
				require.Equal(t, btoi(tt.want), m.calls, name)
				got := backupOf(t, e.repo, e.user, id)
				if tt.want {
					require.Equal(t, docsbot.SyncPending, got.SyncStatus, name)
					require.Empty(t, got.SyncReason, name)
				} else {
					require.Equal(t, docsbot.SyncFailed, got.SyncStatus, name)
					require.Equal(t, docsbot.SyncReasonUncertain, got.SyncReason, name)
				}
			}

			dead := seed("dead", docsbot.SyncPending, docsbot.SyncReasonInFlight)
			won, err := e.repo.ClaimRemoteSync(ctx, e.user, backupOf(t, e.repo, e.user, dead))
			require.NoError(t, err)
			require.Equal(t, tt.want, won, "taking over a dead worker's change")
			require.Equal(t, docsbot.SyncReasonInFlight, backupOf(t, e.repo, e.user, dead).SyncReason)
		})
	}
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

			replaced, err := e.with(m).ReplaceContent(t.Context(), e.user, id, in, active(docsbot.ProviderGoogle))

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
		docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "x", FileUniqueID: "taken"}, active(docsbot.ProviderGoogle))

	require.ErrorIs(t, err, docsbot.ErrDuplicateFile)
	require.False(t, replaced)
	require.Zero(t, m.calls)
	require.Equal(t, row{Title: "Старое", Category: "other", Backup: "backed_up", Sync: "ok", TgFile: "file-a", Remote: "remote-a", Provider: "google"}, e.row(t, id))

	// The same file id under another user is not a duplicate.
	e.seed(t, e.otherUser, "other-user-file", "none", "ok")
	replaced, err = e.with(m).ReplaceContent(t.Context(), e.user, id,
		docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "y", FileUniqueID: "other-user-file"}, active(docsbot.ProviderGoogle))
	require.NoError(t, err)
	require.True(t, replaced)
}

func TestSyncs_claimAndCompleteChecksVersionAndState(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "a", "backed_up", "pending")
	stale := backupOf(t, e.repo, e.user, id)
	_, err := e.with(&marker{pool: e.pool}).SetTitle(ctx, e.user, id, "Новое", active(docsbot.ProviderGoogle))
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `update documents set content_dirty = true where id = $1::uuid`, string(id))
	require.NoError(t, err)
	won, err := e.repo.ClaimRemoteSync(ctx, e.user, stale)
	require.NoError(t, err)
	require.False(t, won)
	doc := backupOf(t, e.repo, e.user, id)
	won, err = e.repo.ClaimRemoteSync(ctx, e.user, doc)
	require.NoError(t, err)
	require.True(t, won)
	got, err := e.repo.CompleteRemoteSync(ctx, e.user, doc, docsbot.RemoteSyncOutcome{RemoteID: "remote-moved", Status: docsbot.SyncOK})
	require.NoError(t, err)
	require.Equal(t, docsbot.SyncOK, got.SyncStatus)
	require.False(t, got.ContentDirty)
	require.Equal(t, "remote-moved", got.RemoteID)
	_, err = e.repo.CompleteRemoteSync(ctx, e.user, doc, docsbot.RemoteSyncOutcome{RemoteID: "again", Status: docsbot.SyncOK})
	require.ErrorIs(t, err, docsbot.ErrNotFound)
	require.Equal(t, "remote-moved", e.row(t, id).Remote)
}

func TestSyncs_retryUploadTakesBackedUpMissing(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	jobs := e.with(uploadJobs{})

	missing := e.seed(t, e.user, "m", "backed_up", "missing")
	okDoc := e.seed(t, e.user, "o", "backed_up", "ok")
	failed := e.seed(t, e.user, "f", "failed", "ok")
	uploading := e.seed(t, e.user, "u", "uploading", "ok")

	got, err := jobs.RetryUpload(ctx, e.user, missing, docsbot.CardMessage{})
	require.NoError(t, err)
	require.True(t, got)
	r := e.row(t, missing)
	require.Equal(t, "pending", r.Backup)
	require.Equal(t, "ok", r.Sync)
	require.Empty(t, r.Remote, "stale file id dropped")
	require.Empty(t, r.Provider, "the re-upload may go to another cloud")

	again, err := jobs.RetryUpload(ctx, e.user, missing, docsbot.CardMessage{})
	require.NoError(t, err)
	require.False(t, again, "second tap")

	for _, id := range []docsbot.DocumentID{okDoc, uploading} {
		got, err = jobs.RetryUpload(ctx, e.user, id, docsbot.CardMessage{})
		require.NoError(t, err)
		require.False(t, got)
	}
	got, err = jobs.RetryUpload(ctx, e.user, failed, docsbot.CardMessage{})
	require.NoError(t, err)
	require.True(t, got)
	require.Equal(t, row{Title: "Старое", Category: "other", Backup: "backed_up", Sync: "ok", TgFile: "file-o", Remote: "remote-o", Provider: "google"},
		e.row(t, okDoc), "a healthy file keeps its id and cloud")
}

// A document whose file was replaced and then went missing is re-uploaded from
// the new Telegram file, so the stale content_dirty flag must not survive the
// claim (otherwise the next sync re-sends the content that was just uploaded).
func TestSyncs_retryUploadClearsContentDirty(t *testing.T) {
	e := newSyncEnv(t)
	id := e.seed(t, e.user, "m", "backed_up", "missing")
	_, err := e.pool.Exec(t.Context(), `update documents set content_dirty = true where id = $1::uuid`, string(id))
	require.NoError(t, err)

	got, err := e.with(uploadJobs{}).RetryUpload(t.Context(), e.user, id, docsbot.CardMessage{})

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
		docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "pdf", FileUniqueID: "pdf-u", MIME: "application/pdf"}, active(docsbot.ProviderGoogle))

	require.NoError(t, err)
	require.True(t, replaced)
	var kind string
	require.NoError(t, e.pool.QueryRow(t.Context(), `select kind from documents where id = $1::uuid`, string(id)).Scan(&kind))
	require.Equal(t, "document", kind, "a photo replaced by a PDF must be sent as a document")
}

func TestSyncs_deleteDecidesOnTheDeletedRow(t *testing.T) {
	tests := []struct {
		name       string
		backup     string
		sync       string
		cloud      docsbot.Provider // the active cloud
		want       docsbot.Deleted
		wantInsert int
	}{
		{"backed up to the active cloud: trash queued", "backed_up", "ok", docsbot.ProviderGoogle, docsbot.Deleted{}, 1},
		{"backed up, no active cloud: file kept", "backed_up", "ok", "", docsbot.Deleted{RemoteKept: true, Provider: docsbot.ProviderGoogle}, 0},
		{"remote file missing: nothing to trash or keep", "backed_up", "missing", docsbot.ProviderGoogle, docsbot.Deleted{}, 0},
		{"not on drive: plain delete", "none", "ok", docsbot.ProviderGoogle, docsbot.Deleted{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", tt.backup, tt.sync)
			m := &marker{pool: e.pool}

			deleted, err := e.with(m).DeleteDocument(t.Context(), e.user, id, active(tt.cloud))

			require.NoError(t, err)
			require.Equal(t, tt.want, deleted)
			require.False(t, e.exists(t, id))
			if tt.wantInsert == 1 {
				require.Equal(t, "remote-a", m.remote)
				require.Equal(t, docsbot.ProviderGoogle, m.provider, "the cloud comes from the row")
			} else {
				require.Empty(t, m.remote)
			}
		})
	}
}

// The failed state keeps its reason (the card picks the button by it) until the
// next status change clears it.
func TestSyncs_transitionSyncStatusStoresAndClearsReason(t *testing.T) {
	e := newSyncEnv(t)
	ctx := t.Context()
	id := e.seed(t, e.user, "a", "backed_up", "pending")
	won, err := e.repo.TransitionSyncStatus(ctx, e.user, id, docsbot.SyncTransition{RemoteID: "remote-a", From: docsbot.SyncPending, To: docsbot.SyncFailed, Reason: docsbot.SyncReasonRevoked})
	require.NoError(t, err)
	require.True(t, won)
	got := backupOf(t, e.repo, e.user, id)
	require.Equal(t, docsbot.SyncFailed, got.SyncStatus)
	require.Equal(t, docsbot.SyncReasonRevoked, got.SyncReason)
	won, err = e.repo.TransitionSyncStatus(ctx, e.user, id, docsbot.SyncTransition{RemoteID: "remote-a", From: docsbot.SyncFailed, FromReason: docsbot.SyncReasonRevoked, To: docsbot.SyncPending})
	require.NoError(t, err)
	require.True(t, won)
	got = backupOf(t, e.repo, e.user, id)
	require.Equal(t, docsbot.SyncPending, got.SyncStatus)
	require.Empty(t, got.SyncReason)
}

// An edit also moves meta_version on, so a remote completion that started before
// it cannot settle it; a retry sends the same version again.
func TestSyncs_queuedSyncRestartsTheStuckClock(t *testing.T) {
	google := active(docsbot.ProviderGoogle)
	tests := []struct {
		name, sync string
		wantMeta   int
		run        func(ctx context.Context, repo *adapters, user docsbot.UserID, id docsbot.DocumentID) (bool, error)
	}{
		{"set title", "ok", 1, func(ctx context.Context, repo *adapters, user docsbot.UserID, id docsbot.DocumentID) (bool, error) {
			return repo.SetTitle(ctx, user, id, "Новое", google)
		}},
		{"set category", "ok", 1, func(ctx context.Context, repo *adapters, user docsbot.UserID, id docsbot.DocumentID) (bool, error) {
			return repo.SetCategory(ctx, user, id, docsbot.CatPassport, google)
		}},
		{"replace content", "ok", 1, func(ctx context.Context, repo *adapters, user docsbot.UserID, id docsbot.DocumentID) (bool, error) {
			return repo.ReplaceContent(ctx, user, id, docsbot.IncomingFile{Kind: docsbot.KindDocument, FileID: "new", FileUniqueID: "new-u"}, google)
		}},
		{"retry sync", "failed", 0, func(ctx context.Context, repo *adapters, user docsbot.UserID, id docsbot.DocumentID) (bool, error) {
			return repo.RetrySync(ctx, user, id)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEnv(t)
			id := e.seed(t, e.user, "a", "backed_up", tt.sync)
			_, err := e.pool.Exec(t.Context(), `update documents set updated_at = now() - interval '2 days' where id = $1::uuid`, string(id))
			require.NoError(t, err)
			m := &marker{pool: e.pool}

			changed, err := tt.run(t.Context(), e.with(m), e.user, id)

			require.NoError(t, err)
			require.True(t, changed)
			require.Equal(t, 1, m.calls)
			r := e.row(t, id)
			require.Equal(t, "pending", r.Sync)
			require.Equal(t, tt.wantMeta, r.Meta)
			var fresh bool
			require.NoError(t, e.pool.QueryRow(t.Context(), `select updated_at > now() - interval '1 minute' from documents where id = $1::uuid`, string(id)).Scan(&fresh))
			require.True(t, fresh, "the stuck clock starts when the sync is queued")
		})
	}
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

			moved, err := e.repo.TransitionSyncStatus(ctx, e.user, id, docsbot.SyncTransition{RemoteID: remote, From: tt.from, To: tt.to})

			require.NoError(t, err)
			require.Equal(t, tt.wantMoved, moved)
			got := e.row(t, id)
			require.Equal(t, tt.wantStatus, got.Sync)
			require.Equal(t, before.Meta, got.Meta, "meta_version is not bumped")

			// A foreign user never moves it.
			moved, err = e.repo.TransitionSyncStatus(ctx, e.otherUser, id, docsbot.SyncTransition{RemoteID: remote, From: docsbot.SyncOK, To: docsbot.SyncMissing})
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
	replaced, err := e.repo.ReplaceContent(ctx, e.user, id4, in, docsbot.Binding{})
	require.NoError(t, err)
	require.True(t, replaced)
	require.Equal(t, 2, e.pages(t, id4))
	_, err = e.pool.Exec(ctx, `update documents set image_width = 800, image_height = 600 where id = $1::uuid`, string(id4))
	require.NoError(t, err)
	in = docsbot.IncomingFile{Kind: docsbot.KindPhoto, FileID: "n2", FileUniqueID: "n2u"}
	replaced, err = e.repo.ReplaceContent(ctx, e.user, id4, in, docsbot.Binding{})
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
