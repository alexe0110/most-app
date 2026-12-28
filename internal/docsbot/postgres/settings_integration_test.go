//go:build integration

package postgres_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/postgres"
	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/internal/platform/oauth"
)

// saveDoc inserts a saved document for u with the given backup_status.
func saveDoc(t *testing.T, repo *adapters, u postgres.User, uniq, backup string) postgres.Document {
	t.Helper()
	ctx := t.Context()
	d, err := repo.q.InsertDocument(ctx, postgres.InsertDocumentParams{
		UserID: u.ID, Status: "saved", Kind: "document", Category: "passport",
		Title: "t", TgFileID: "f-" + uniq, TgFileUniqueID: uniq,
	})
	require.NoError(t, err)
	require.NoError(t, repo.q.UpdateDocumentBackupStatus(ctx, postgres.UpdateDocumentBackupStatusParams{
		ID: d.ID, UserID: u.ID, BackupStatus: backup,
	}))
	return d
}

// saveDocIn inserts a saved document for u backed up to the cloud.
func saveDocIn(t *testing.T, repo *adapters, u postgres.User, uniq string, cloud docsbot.Provider) {
	t.Helper()
	d := saveDoc(t, repo, u, uniq, "none")
	_, err := repo.q.MarkDocumentBackedUpSync(t.Context(), postgres.MarkDocumentBackedUpSyncParams{
		RemoteID:       pgtype.Text{String: "r-" + uniq, Valid: true},
		BackupProvider: pgtype.Text{String: string(cloud), Valid: true},
		StartVersion:   d.MetaVersion,
		ExpectedStatus: "none",
		ID:             d.ID, UserID: u.ID,
	})
	require.NoError(t, err)
}

func TestRepo_DeleteUserData(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()

	u := makeUser(t, repo, 400)
	other := makeUser(t, repo, 401)
	saveDoc(t, repo, u, "u-doc", "backed_up")
	saveDoc(t, repo, other, "o-doc", "none")
	for _, owner := range []postgres.User{u, other} {
		_, err := repo.q.UpsertIntegration(ctx, postgres.UpsertIntegrationParams{
			UserID: owner.ID, Bot: "docs", Provider: "google", RefreshTokenEnc: []byte{0x01}, Status: "active",
			AccountKey: pgtype.Text{String: "account-a", Valid: true},
		})
		require.NoError(t, err)
		_, err = repo.q.UpsertDriveFolder(ctx, postgres.UpsertDriveFolderParams{
			UserID: owner.ID, Provider: "google", Category: "passport", DriveFolderID: "folder-1", AccountKey: "account-a",
		})
		require.NoError(t, err)
		_, err = pool.Exec(ctx, "update documents set backup_account = 'account-a' where user_id = $1", owner.ID)
		require.NoError(t, err)
	}
	var err error
	require.NoError(t, repo.q.SetUserSource(ctx, postgres.SetUserSourceParams{ID: u.ID, Source: pgtype.Text{String: "ad_1", Valid: true}}))
	for _, owner := range []*postgres.User{&u, &other} {
		uid := docsbot.UserID(owner.ID.String())
		_, err = repo.Create(ctx, uid, owner.TgUserID, 11, docsbot.StatusSingle)
		require.NoError(t, err)
		require.NoError(t, repo.SetInlineEnabled(ctx, uid, false))
		_, err = pool.Exec(ctx, "update users set first_start_at = now() where id = $1", owner.ID)
		require.NoError(t, err)
	}
	for _, owner := range []pgtype.UUID{u.ID, other.ID, {}} { // the last is an anonymous event
		require.NoError(t, repo.q.InsertEvent(ctx, postgres.InsertEventParams{UserID: owner, Bot: "docs", Name: "search", Props: []byte("{}")}))
	}

	feedback := postgres.NewFeedback(pool)
	for i, owner := range []postgres.User{u, other} {
		require.NoError(t, feedback.RecordFeedback(ctx, docsbot.FeedbackRecord{
			User: docsbot.UserID(owner.ID.String()), ChatID: -100, MessageIDs: []int{2*i + 1, 2*i + 2},
		}))
	}

	require.NoError(t, repo.DeleteUserData(ctx, docsbot.UserID(u.ID.String())))

	// The user's own data is gone.
	var links int
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from feedback_messages where user_id = $1", u.ID).Scan(&links))
	require.Zero(t, links, "feedback links deleted")
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from feedback_messages where user_id = $1", other.ID).Scan(&links))
	require.Equal(t, 2, links, "other user's feedback links survive")
	var events int
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from events where user_id = $1", u.ID).Scan(&events))
	require.Zero(t, events, "events deleted")
	require.NoError(t, pool.QueryRow(ctx, "select count(*) from events").Scan(&events))
	require.Equal(t, 2, events, "other user's and anonymous events survive")
	var source *string
	var firstStart *time.Time
	require.NoError(t, pool.QueryRow(ctx, "select source, first_start_at from users where id = $1", u.ID).Scan(&source, &firstStart))
	require.Nil(t, source, "acquisition source cleared")
	require.Nil(t, firstStart, "first-start mark cleared")
	for _, table := range []string{"status_messages", "docs_settings"} {
		var n int
		require.NoError(t, pool.QueryRow(ctx, "select count(*) from "+table+" where user_id = $1", u.ID).Scan(&n))
		require.Zero(t, n, table+" deleted")
		require.NoError(t, pool.QueryRow(ctx, "select count(*) from "+table+" where user_id = $1", other.ID).Scan(&n))
		require.Equal(t, 1, n, "other user's "+table+" survive")
	}
	n, err := repo.CountSaved(ctx, docsbot.UserID(u.ID.String()))
	require.NoError(t, err)
	require.Equal(t, 0, n, "documents deleted")
	_, err = repo.q.GetIntegration(ctx, postgres.GetIntegrationParams{UserID: u.ID, Bot: "docs", Provider: "google"})
	require.ErrorIs(t, err, pgx.ErrNoRows, "integration deleted")
	_, err = repo.q.GetDriveFolder(ctx, postgres.GetDriveFolderParams{UserID: u.ID, Provider: "google", Category: "passport", AccountKey: "account-a"})
	require.ErrorIs(t, err, pgx.ErrNoRows, "drive folder deleted")
	var mappings int
	require.NoError(t, pool.QueryRow(ctx, `select (select count(*) from integrations where user_id = $1 and account_key is not null)
		+ (select count(*) from documents where user_id = $1 and backup_account is not null)
		+ (select count(*) from drive_folders where user_id = $1 and account_key is not null)`, u.ID).Scan(&mappings))
	require.Zero(t, mappings, "no account key of the user is left")
	_, err = repo.q.GetUserByTgID(ctx, 400)
	require.ErrorIs(t, err, pgx.ErrNoRows, "user is soft-deleted (hidden)")

	// A second user's data is untouched.
	n, err = repo.CountSaved(ctx, docsbot.UserID(other.ID.String()))
	require.NoError(t, err)
	require.Equal(t, 1, n, "other user's documents survive")
	_, err = repo.q.GetIntegration(ctx, postgres.GetIntegrationParams{UserID: other.ID, Bot: "docs", Provider: "google"})
	require.NoError(t, err, "other user's integration survives")
	_, err = repo.q.GetDriveFolder(ctx, postgres.GetDriveFolderParams{UserID: other.ID, Provider: "google", Category: "passport", AccountKey: "account-a"})
	require.NoError(t, err, "other user's drive folder survives")
	require.NoError(t, pool.QueryRow(ctx, `select count(*) from documents where user_id = $1 and backup_account is not null`, other.ID).Scan(&mappings))
	require.Equal(t, 1, mappings, "other user's copy keeps its account")
	_, err = repo.q.GetUserByTgID(ctx, 401)
	require.NoError(t, err, "other user is not deleted")
}

// TestRepo_EnsureUserRevivesAfterDelete covers the /start-after-deletion case:
// a soft-deleted user who starts again gets a clean account (same id, no data).
func TestRepo_EnsureUserRevivesAfterDelete(t *testing.T) {
	repo := newRepo(t)
	ctx := t.Context()

	first, err := repo.q.EnsureUser(ctx, postgres.EnsureUserParams{TgUserID: 500, Lang: "ru"})
	require.NoError(t, err)
	saveDoc(t, repo, first, "doc", "none")

	require.NoError(t, repo.DeleteUserData(ctx, docsbot.UserID(first.ID.String())))

	again, err := repo.q.EnsureUser(ctx, postgres.EnsureUserParams{TgUserID: 500, Lang: "ru"})
	require.NoError(t, err)
	require.Equal(t, first.ID, again.ID, "same account is revived")
	require.False(t, again.DeletedAt.Valid, "deleted_at is cleared")

	n, err := repo.CountSaved(ctx, docsbot.UserID(again.ID.String()))
	require.NoError(t, err)
	require.Equal(t, 0, n, "revived account has no old documents")
}

func TestRepo_BackupStatusCounts(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 600)
	saveDocIn(t, repo, u, "a", docsbot.ProviderGoogle)
	saveDocIn(t, repo, u, "b", docsbot.ProviderGoogle)
	saveDocIn(t, repo, u, "f", docsbot.ProviderGoogle)
	saveDocIn(t, repo, u, "e", docsbot.ProviderYandex)
	saveDoc(t, repo, u, "c", "failed")
	saveDoc(t, repo, u, "d", "none")
	saveDocIn(t, repo, u, "g", docsbot.ProviderGoogle)
	saveDocIn(t, repo, u, "h", docsbot.ProviderGoogle)
	// Two copies of one account; a failed upload keeps an account an old binary
	// left behind without its copy, which counts as none.
	_, err := pool.Exec(ctx, `update documents set backup_account = 'k' where tg_file_unique_id in ('a', 'f', 'c')`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `update documents set sync_status = case tg_file_unique_id when 'g' then 'missing' else 'failed' end,
		sync_reason = case tg_file_unique_id when 'h' then 'uncertain' end where tg_file_unique_id in ('g', 'h')`)
	require.NoError(t, err)

	counts, err := repo.BackupStatusCounts(ctx, docsbot.UserID(u.ID.String()))
	require.NoError(t, err)
	require.ElementsMatch(t, []docsbot.BackupStatusCount{
		{Status: docsbot.BackupBackedUp, Provider: docsbot.ProviderGoogle, Account: "k", Sync: docsbot.SyncOK, Count: 2},
		{Status: docsbot.BackupBackedUp, Provider: docsbot.ProviderGoogle, Sync: docsbot.SyncOK, Count: 1},
		{Status: docsbot.BackupBackedUp, Provider: docsbot.ProviderGoogle, Sync: docsbot.SyncMissing, Count: 1},
		{Status: docsbot.BackupBackedUp, Provider: docsbot.ProviderGoogle, Sync: docsbot.SyncFailed, SyncReason: docsbot.SyncReasonUncertain, Count: 1},
		{Status: docsbot.BackupBackedUp, Provider: docsbot.ProviderYandex, Sync: docsbot.SyncOK, Count: 1},
		{Status: docsbot.BackupFailed, Sync: docsbot.SyncOK, Count: 1},
		{Status: docsbot.BackupNone, Sync: docsbot.SyncOK, Count: 1},
	}, counts)
}

func TestRepo_CloudBinding(t *testing.T) {
	tests := []struct {
		name    string
		setup   string // SQL run with $1 = the user
		deleted bool
		want    docsbot.Binding
	}{
		{"nothing chosen", "", false, docsbot.Binding{}},
		{"chosen without a connection row", `insert into docs_settings (user_id, storage_provider) values ($1, 'google')`, false,
			docsbot.Binding{Provider: docsbot.ProviderGoogle}},
		{"active connection", `insert into docs_settings (user_id, storage_provider) values ($1, 'google');
			insert into integrations (user_id, bot, provider, status, account_key, generation) values ($1, 'docs', 'google', 'active', 'k', 3)`, false,
			docsbot.Binding{Provider: docsbot.ProviderGoogle, Active: true, Account: "k", Generation: 3}},
		{"unknown account", `insert into docs_settings (user_id, storage_provider) values ($1, 'yandex');
			insert into integrations (user_id, bot, provider, status, generation) values ($1, 'docs', 'yandex', 'active', 1)`, false,
			docsbot.Binding{Provider: docsbot.ProviderYandex, Active: true, Generation: 1}},
		{"revoked keeps the choice, inactive", `insert into docs_settings (user_id, storage_provider) values ($1, 'google');
			insert into integrations (user_id, bot, provider, status, account_key, generation) values ($1, 'docs', 'google', 'revoked', 'k', 2)`, false,
			docsbot.Binding{Provider: docsbot.ProviderGoogle, Account: "k", Generation: 2}},
		{"another bot's connection is not the docs one", `insert into docs_settings (user_id, storage_provider) values ($1, 'google');
			insert into integrations (user_id, bot, provider, status, account_key, generation) values ($1, 'stickers', 'google', 'active', 'k', 2)`, false,
			docsbot.Binding{Provider: docsbot.ProviderGoogle}},
		{"deleted user has none", `insert into docs_settings (user_id, storage_provider) values ($1, 'google')`, true, docsbot.Binding{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := dbtest.New(t)
			repo := newAdapters(pool, noJobs{})
			ctx := t.Context()
			u := makeUser(t, repo, 610)
			for _, stmt := range strings.Split(tt.setup, ";") {
				if strings.TrimSpace(stmt) == "" {
					continue
				}
				_, err := pool.Exec(ctx, stmt, u.ID)
				require.NoError(t, err)
			}
			if tt.deleted {
				_, err := pool.Exec(ctx, `update users set deleted_at = now() where id = $1`, u.ID)
				require.NoError(t, err)
			}

			got, err := repo.CloudBinding(ctx, docsbot.UserID(u.ID.String()))

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestRepo_SavedForExport(t *testing.T) {
	pool := dbtest.New(t)
	repo := newAdapters(pool, noJobs{})
	ctx := t.Context()
	u := makeUser(t, repo, 610)
	user := docsbot.UserID(u.ID.String())
	otherUser := docsbot.UserID(makeUser(t, repo, 611).ID.String())

	// Created newest first, so the expected order differs from insertion order.
	newest := titled(t, repo, user, "new", "d")
	oldest := titled(t, repo, user, "old", "d")
	middle, err := createDoc(ctx, repo, docsbot.IncomingFile{UserID: user, Kind: docsbot.KindDocument, Title: "d", FileID: "f-mid", FileUniqueID: "mid"})
	require.NoError(t, err)
	mustSave(t, repo, user, middle.ID, docsbot.CatInbox) // Inbox is exported like any category
	for id, age := range map[docsbot.DocumentID]string{oldest.ID: "3 days", middle.ID: "2 days", newest.ID: "1 day"} {
		_, err := pool.Exec(ctx, "update documents set created_at = now() - $2::interval where id = $1::uuid", string(id), age)
		require.NoError(t, err)
	}
	foreign := titled(t, repo, otherUser, "foreign", "d")
	_, err = createDoc(ctx, repo, docsbot.IncomingFile{UserID: user, Kind: docsbot.KindDocument, Title: "t", FileID: "f-p", FileUniqueID: "pending"})
	require.NoError(t, err)
	removed := titled(t, repo, user, "removed", "d")
	_, err = repo.DeleteDocument(ctx, user, removed.ID, docsbot.Binding{})
	require.NoError(t, err)

	ids := func(after docsbot.ExportCursor, limit int) []docsbot.DocumentID {
		t.Helper()
		docs, err := repo.SavedForExport(ctx, user, after, limit)
		require.NoError(t, err)
		out := make([]docsbot.DocumentID, 0, len(docs))
		for _, d := range docs {
			out = append(out, d.ID)
		}
		return out
	}
	remaining := func(after docsbot.ExportCursor) int {
		t.Helper()
		n, err := repo.CountSavedAfter(ctx, user, after)
		require.NoError(t, err)
		return n
	}
	cursorAt := func(id docsbot.DocumentID) docsbot.ExportCursor {
		t.Helper()
		d, err := repo.DocumentByID(ctx, user, id)
		require.NoError(t, err)
		return docsbot.ExportCursor{CreatedAt: d.CreatedAt, ID: d.ID}
	}
	start := docsbot.ExportCursor{}

	require.Equal(t, []docsbot.DocumentID{oldest.ID, middle.ID, newest.ID}, ids(start, 10),
		"oldest first, only the user's own saved documents")
	require.Equal(t, []docsbot.DocumentID{oldest.ID, middle.ID}, ids(start, 2), "the limit keeps the oldest")
	require.Equal(t, 3, remaining(start))
	require.Equal(t, []docsbot.DocumentID{middle.ID, newest.ID}, ids(cursorAt(oldest.ID), 10), "the cursor skips what was sent")
	require.Equal(t, 1, remaining(cursorAt(middle.ID)))
	require.Empty(t, ids(cursorAt(newest.ID), 10), "nothing after the last document")
	require.Zero(t, remaining(cursorAt(newest.ID)))

	// Documents created in the same instant: the id breaks the tie, so a page
	// boundary between them neither repeats nor skips one.
	twinA := titled(t, repo, user, "twin a", "d")
	twinB := titled(t, repo, user, "twin b", "d")
	_, err = pool.Exec(ctx, "update documents set created_at = $3 where id in ($1::uuid, $2::uuid)",
		string(twinA.ID), string(twinB.ID), time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	first, second := twinA.ID, twinB.ID
	if string(second) < string(first) {
		first, second = second, first
	}
	require.Equal(t, []docsbot.DocumentID{first}, ids(cursorAt(newest.ID), 1))
	require.Equal(t, []docsbot.DocumentID{second}, ids(cursorAt(first), 10))
	require.Equal(t, 1, remaining(cursorAt(first)))

	// A cursor made of someone else's document id (a forged button) reveals
	// nothing of theirs: the user_id filter still applies.
	forged := docsbot.ExportCursor{CreatedAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), ID: foreign.ID}
	got := ids(forged, 100)
	require.Contains(t, got, oldest.ID)
	require.NotContains(t, got, foreign.ID)
	require.Equal(t, len(got), remaining(forged))

	_, err = repo.SavedForExport(ctx, user, docsbot.ExportCursor{CreatedAt: time.Now(), ID: "not-a-uuid"}, 10)
	require.Error(t, err, "a malformed cursor id is refused, not matched")
}

// Connecting or disconnecting a cloud never changes inline mode. A cloud-first
// user's settings row is created by the connect and starts with inline mode off,
// though the column default says otherwise; an existing choice, on or off, stays.
func TestOAuthStore_cloudKeepsInlineMode(t *testing.T) {
	scenarios := []struct {
		name  string
		steps []string
	}{
		{"connect", []string{"connect"}},
		{"connect, disconnect", []string{"connect", "disconnect"}},
		{"connect, revoke, reconnect", []string{"connect", "revoke", "connect"}},
		{"connect, revoke, yandex", []string{"connect", "revoke", "yandex-connect"}},
	}
	tests := []struct {
		name    string
		initial *bool // nil: no settings row before the connect
		want    bool
	}{
		{"new user starts off", nil, false},
		{"turned off stays off", new(false), false},
		{"turned on stays on", new(true), true},
	}
	i := 0
	for _, tt := range tests {
		for _, sc := range scenarios {
			i++
			t.Run(tt.name+"/"+sc.name, func(t *testing.T) {
				pool := dbtest.New(t)
				repo := newAdapters(pool, noJobs{})
				ctx := t.Context()
				u := makeUser(t, repo, int64(760+i))
				uid := u.ID.String()
				if tt.initial != nil {
					require.NoError(t, repo.SetInlineEnabled(ctx, docsbot.UserID(uid), *tt.initial))
				}

				for _, step := range sc.steps {
					var err error
					switch step {
					case "connect":
						err = connectGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "google"}, []byte{0x01})
					case "revoke":
						err = revokeGrant(ctx, repo, uid, docsbot.BotName, "google")
					case "disconnect":
						err = disconnectGrant(ctx, repo, uid, docsbot.BotName, "google")
					case "yandex-connect":
						err = connectGrant(t, repo, oauth.State{UserID: uid, Bot: docsbot.BotName, Provider: "yandex"}, []byte{0x02})
					}
					require.NoError(t, err, step)
				}

				var raw bool
				require.NoError(t, pool.QueryRow(ctx, `select inline_enabled from docs_settings where user_id = $1`, u.ID).Scan(&raw))
				require.Equal(t, tt.want, raw, "the stored value, not the column default")
				on, err := repo.InlineEnabled(ctx, docsbot.UserID(uid))
				require.NoError(t, err)
				require.Equal(t, tt.want, on)
			})
		}
	}
}
