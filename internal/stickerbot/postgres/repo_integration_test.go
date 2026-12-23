//go:build integration

package postgres_test

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
)

// tgSeq keeps Telegram ids unique across tests that may share a database.
var tgSeq atomic.Int64

// newTgID returns a Telegram id no earlier run has used, so the tests also pass on a
// database that outlives one run.
func newTgID() int64 { return time.Now().UnixNano() + tgSeq.Add(1) }

type fixture struct {
	repo  *postgres.Repo
	users *postgres.Users
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	pool := newPool(t)
	return fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
}

func (f fixture) user(t *testing.T) stickerbot.UserID {
	t.Helper()
	id, err := f.users.Ensure(t.Context(), newTgID(), "")
	require.NoError(t, err)
	return stickerbot.UserID(id)
}

func uniqueName(prefix string) string {
	return prefix + time.Now().Format("150405.000000000") + "_by_bot"
}

func TestRepoReady(t *testing.T) {
	pool := newPool(t)
	repo := postgres.NewRepo(pool)
	require.NoError(t, repo.Ready(t.Context()))
	pool.Close() // closing twice is safe, the fixture closes it again
	require.Error(t, repo.Ready(t.Context()), "a closed pool takes no queries")
}

func TestUsersEnsureLookup(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	tgID := newTgID()
	_, found, err := f.users.Lookup(ctx, tgID)
	require.NoError(t, err)
	require.False(t, found)
	id, err := f.users.Ensure(ctx, tgID, "en")
	require.NoError(t, err)
	again, err := f.users.Ensure(ctx, tgID, "ru")
	require.NoError(t, err)
	require.Equal(t, id, again)
	got, found, err := f.users.Lookup(ctx, tgID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, id, got)

	var shared int
	require.NoError(t, pool.QueryRow(ctx, `select count(*) from public.users where tg_user_id = $1`, tgID).Scan(&shared))
	require.Zero(t, shared, "the bot keeps its users in its own schema")
}

func TestCancelNewPackClearsStoredTitle(t *testing.T) {
	f := newFixture(t)
	u := stickerbot.User{ID: f.user(t)}
	svc := stickerbot.NewService(stickerbot.Ports{Repo: f.repo}, "bot", stickerbot.Titles{})
	_, err := svc.StartNewPack(t.Context(), u, "Коты")
	require.NoError(t, err)
	require.NoError(t, svc.CancelNewPack(t.Context(), u))
	settings, err := f.repo.Settings(t.Context(), u.ID)
	require.NoError(t, err)
	require.Empty(t, settings.NextTitle)
}

func TestPacksLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u := f.user(t)
	other := f.user(t)

	_, err := f.repo.CurrentPack(ctx, u)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	require.NoError(t, f.repo.SetNextTitle(ctx, u, "Коты"))
	a, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: u, Kind: stickerbot.KindStickers, Name: uniqueName("a"), Title: "A", Count: 1})
	require.NoError(t, err)
	require.True(t, a.Current)
	set, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.Empty(t, set.NextTitle, "a new sticker pack uses up the pending title")

	b, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: u, Kind: stickerbot.KindStickers, Name: uniqueName("b"), Title: "B", Count: 1})
	require.NoError(t, err)
	m, err := f.repo.CreatePack(ctx, stickerbot.NewPack{
		User: u, Kind: stickerbot.KindMosaic, Name: uniqueName("m"), Title: "M", Count: 6,
		Grid: stickerbot.Grid{Cols: 3, Rows: 2},
	})
	require.NoError(t, err)
	require.False(t, m.Current)
	require.Equal(t, stickerbot.Grid{Cols: 3, Rows: 2}, m.Grid)

	cur, err := f.repo.CurrentPack(ctx, u)
	require.NoError(t, err)
	require.Equal(t, b.ID, cur.ID)

	_, err = f.repo.CreatePack(ctx, stickerbot.NewPack{User: other, Kind: stickerbot.KindStickers, Name: b.Name, Title: "x", Count: 1})
	require.Error(t, err, "set names are unique")

	require.NoError(t, f.repo.SetPackCount(ctx, u, b.ID, 42))
	got, err := f.repo.PackByName(ctx, u, b.Name)
	require.NoError(t, err)
	require.Equal(t, 42, got.Count)
	_, err = f.repo.PackByName(ctx, other, b.Name)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
	_, err = f.repo.Pack(ctx, u, "not-a-uuid")
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	require.ErrorIs(t, f.repo.SetCurrentPack(ctx, u, m.ID), stickerbot.ErrNotFound)
	cur, err = f.repo.CurrentPack(ctx, u)
	require.NoError(t, err)
	require.Equal(t, b.ID, cur.ID, "a failed switch keeps the current pack")
	require.NoError(t, f.repo.SetNextTitle(ctx, u, "Коты"))
	require.ErrorIs(t, f.repo.SetCurrentPack(ctx, u, m.ID), stickerbot.ErrNotFound)
	set, err = f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.Equal(t, "Коты", set.NextTitle, "a failed switch keeps the pending title")
	require.NoError(t, f.repo.SetCurrentPack(ctx, u, a.ID))
	cur, err = f.repo.CurrentPack(ctx, u)
	require.NoError(t, err)
	require.Equal(t, a.ID, cur.ID)
	set, err = f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.Empty(t, set.NextTitle, "choosing a pack drops the pending title")

	require.Equal(t, []stickerbot.PackID{b.ID}, f.listed(t, u, stickerbot.KindStickers), "without the current pack")
	require.Equal(t, []stickerbot.PackID{m.ID}, f.listed(t, u, stickerbot.KindMosaic))

	require.NoError(t, f.repo.DeletePack(ctx, u, a.ID))
	_, err = f.repo.CurrentPack(ctx, u)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
	require.NoError(t, f.repo.DeletePack(ctx, u, m.ID))
	require.Equal(t, []stickerbot.PackID{b.ID}, f.listed(t, u, stickerbot.KindStickers))
	require.Empty(t, f.listed(t, u, stickerbot.KindMosaic))

	left, err := f.repo.Allowance(ctx, u, time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, left.FreeUsed, "a deleted mosaic without an attempt still counts")
	left, err = f.repo.Allowance(ctx, u, time.Now().Add(stickerbot.FreeWindow+time.Hour))
	require.NoError(t, err)
	require.Zero(t, left.FreeUsed, "until it leaves the window")
}

// A pack whose set is gone is forgotten in the transaction that stores its
// successor, so a failed store keeps it current.
func TestCreatePackReplaces(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u := f.user(t)
	gone, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: u, Kind: stickerbot.KindStickers, Name: uniqueName("g"), Title: "Коты", Count: 3})
	require.NoError(t, err)

	_, err = f.repo.CreatePack(ctx, stickerbot.NewPack{
		User: u, Kind: stickerbot.KindStickers, Name: gone.Name, Title: "Коты", Count: 1, Replaces: gone.ID,
	})
	require.Error(t, err, "the name is taken: the insert fails")
	cur, err := f.repo.CurrentPack(ctx, u)
	require.NoError(t, err)
	require.Equal(t, gone.ID, cur.ID, "a failed store keeps the pack it would replace")

	next, err := f.repo.CreatePack(ctx, stickerbot.NewPack{
		User: u, Kind: stickerbot.KindStickers, Name: uniqueName("n"), Title: "Коты", Count: 1, Replaces: gone.ID,
	})
	require.NoError(t, err)
	cur, err = f.repo.CurrentPack(ctx, u)
	require.NoError(t, err)
	require.Equal(t, next.ID, cur.ID)
	require.Empty(t, f.listed(t, u, stickerbot.KindStickers), "the replaced pack is forgotten")
	_, err = f.repo.PackByName(ctx, u, gone.Name)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

// A rename touches one live pack of its owner; the titles that prove a
// continuation's number are the owner's other sticker packs, deleted ones too.
func TestPackTitles(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u, other := f.user(t), f.user(t)
	create := func(owner stickerbot.UserID, kind stickerbot.Kind, title string) stickerbot.Pack {
		p, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: owner, Kind: kind, Name: uniqueName("t"), Title: title, Count: 3})
		require.NoError(t, err)
		return p
	}
	deleted := create(u, stickerbot.KindStickers, "Коты")
	require.NoError(t, f.repo.DeletePack(ctx, u, deleted.ID))
	create(u, stickerbot.KindStickers, "Псы")
	create(u, stickerbot.KindStickers, "Псы")
	create(u, stickerbot.KindMosaic, "Мозаика")
	create(other, stickerbot.KindStickers, "Чужой")
	pack := create(u, stickerbot.KindStickers, "Коты 2")

	titles, err := f.repo.OtherStickerTitles(ctx, u, pack.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"Коты", "Псы"}, titles)

	require.NoError(t, f.repo.SetNextTitle(ctx, u, "Следующий"))
	tests := []struct {
		name string
		user stickerbot.UserID
		id   stickerbot.PackID
		want error
	}{
		{"another user", other, pack.ID, stickerbot.ErrNotFound},
		{"deleted pack", u, deleted.ID, stickerbot.ErrNotFound},
		{"not an id", u, "nope", stickerbot.ErrNotFound},
		{"the owner", u, pack.ID, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, f.repo.SetPackTitle(ctx, tt.user, tt.id, "Ежи"), tt.want)
			got, err := f.repo.Pack(ctx, u, pack.ID)
			require.NoError(t, err)
			want := pack
			if tt.want == nil {
				want.Title = "Ежи"
			}
			require.Equal(t, want, got, "nothing but the title")
		})
	}
	titles, err = f.repo.OtherStickerTitles(ctx, u, pack.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"Коты", "Псы"}, titles, "the deleted pack keeps its title")
	set, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.Equal(t, "Следующий", set.NextTitle)
}

// listed is the ids of the user's packs of a kind as /packs lists them, up to 100.
func (f fixture) listed(t *testing.T, u stickerbot.UserID, kind stickerbot.Kind) []stickerbot.PackID {
	t.Helper()
	ps, err := f.repo.Packs(t.Context(), u, kind, 100, 0)
	require.NoError(t, err)
	n, err := f.repo.CountPacks(t.Context(), u, kind)
	require.NoError(t, err)
	require.Len(t, ps, n, "the count is of the listed rows")
	return packIDs(ps)
}

func TestPacksOfKind(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	u, other := f.user(t), f.user(t)
	create := func(owner stickerbot.UserID, kind stickerbot.Kind, age time.Duration) stickerbot.PackID {
		p, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: owner, Kind: kind, Name: uniqueName("p"), Title: "P", Count: 1})
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `update stickers.packs set created_at = $1 where id = $2::uuid`,
			time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(-age), string(p.ID))
		require.NoError(t, err)
		return p.ID
	}
	oldest := create(u, stickerbot.KindStickers, 2*time.Hour)
	current := create(u, stickerbot.KindStickers, time.Hour)
	var same []stickerbot.PackID // created at one moment: ordered by id
	for range 5 {
		same = append(same, create(u, stickerbot.KindStickers, 0))
	}
	slices.Sort(same)
	slices.Reverse(same)
	mosaic := create(u, stickerbot.KindMosaic, 0)
	theirs := create(other, stickerbot.KindMosaic, 0)
	deleted := create(u, stickerbot.KindStickers, 0)
	require.NoError(t, f.repo.DeletePack(ctx, u, deleted))
	require.NoError(t, f.repo.SetCurrentPack(ctx, u, current))
	stickers := append(slices.Clone(same), oldest)

	tests := []struct {
		name          string
		user          stickerbot.UserID
		kind          stickerbot.Kind
		limit, offset int
		want          []stickerbot.PackID
		wantCount     int
	}{
		{"all stickers", u, stickerbot.KindStickers, 100, 0, stickers, 6},
		{"first page", u, stickerbot.KindStickers, 4, 0, stickers[:4], 6},
		{"last page", u, stickerbot.KindStickers, 4, 4, stickers[4:], 6},
		{"past the end", u, stickerbot.KindStickers, 4, 8, []stickerbot.PackID{}, 6},
		{"mosaics", u, stickerbot.KindMosaic, 100, 0, []stickerbot.PackID{mosaic}, 1},
		{"another user's mosaics", other, stickerbot.KindMosaic, 100, 0, []stickerbot.PackID{theirs}, 1},
		{"another user's stickers", other, stickerbot.KindStickers, 100, 0, []stickerbot.PackID{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps, err := f.repo.Packs(ctx, tt.user, tt.kind, tt.limit, tt.offset)
			require.NoError(t, err)
			require.Equal(t, tt.want, packIDs(ps))
			n, err := f.repo.CountPacks(ctx, tt.user, tt.kind)
			require.NoError(t, err)
			require.Equal(t, tt.wantCount, n)
		})
	}
}

func packIDs(ps []stickerbot.Pack) []stickerbot.PackID {
	out := make([]stickerbot.PackID, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

// Deleting data deletes the user: packs and settings go with them, payments
// stay unlinked for refunds, and a returning user starts afresh.
func TestDeleteUserData(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	tgID := newTgID()
	id, err := f.users.Ensure(ctx, tgID, "")
	require.NoError(t, err)
	u, other := stickerbot.UserID(id), f.user(t)
	for _, owner := range []stickerbot.UserID{u, other} {
		_, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: owner, Kind: stickerbot.KindStickers, Name: uniqueName("p"), Title: "P", Count: 1})
		require.NoError(t, err)
		_, err = f.repo.CreatePack(ctx, stickerbot.NewPack{User: owner, Kind: stickerbot.KindMosaic, Name: uniqueName("m"), Title: "M", Count: 2})
		require.NoError(t, err)
	}
	paid := stickerbot.Payment{
		User: u, TgUserID: 7, ChargeID: uniqueName("ch"), Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 7, time.Now()),
		Amount: stickerbot.ProPrice, Product: stickerbot.ProProduct,
	}
	_, err = f.repo.AddPayment(ctx, paid, stickerbot.ProPeriod, time.Now())
	require.NoError(t, err)
	require.NoError(t, f.repo.SetNextTitle(ctx, u, "T"))

	require.NoError(t, f.repo.DeleteUserData(ctx, u))
	require.NoError(t, f.repo.DeleteUserData(ctx, u), "twice is fine")

	left := []struct {
		name  string
		query string
	}{
		{"no user row", `select count(*) from stickers.users where id = $1::uuid`},
		{"no packs, mosaics included", `select count(*) from stickers.packs where user_id = $1::uuid`},
		{"no settings", `select count(*) from stickers.settings where user_id = $1::uuid`},
	}
	for _, tt := range left {
		t.Run(tt.name, func(t *testing.T) {
			var n int
			require.NoError(t, pool.QueryRow(ctx, tt.query, string(u)).Scan(&n))
			require.Zero(t, n)
		})
	}
	p, err := f.repo.Payment(ctx, paid.ChargeID)
	require.NoError(t, err)
	require.Empty(t, p.User, "unlinked")
	require.Equal(t, int64(7), p.TgUserID, "the payer stays for a refund")
	redelivered, err := f.repo.AddPayment(ctx, paid, stickerbot.ProPeriod, time.Now())
	require.NoError(t, err, "Telegram delivers the charge again")
	require.False(t, redelivered.Added)
	require.True(t, redelivered.ProUntil.IsZero(), "an unlinked charge has no Pro to show")
	_, err = f.repo.RefundPayment(ctx, paid.ChargeID, 7, time.Now())
	require.NoError(t, err)

	_, err = f.repo.CurrentPack(ctx, other)
	require.NoError(t, err, "another user keeps theirs")
	require.Len(t, f.listed(t, other, stickerbot.KindMosaic), 1, "another user keeps theirs")

	again, err := f.users.Ensure(ctx, tgID, "")
	require.NoError(t, err)
	require.NotEqual(t, id, again, "a returning user gets a fresh id")
	_, err = f.repo.CurrentPack(ctx, stickerbot.UserID(again))
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
	require.Empty(t, f.listed(t, stickerbot.UserID(again), stickerbot.KindMosaic))
	a, err := f.repo.Allowance(ctx, stickerbot.UserID(again), time.Now())
	require.NoError(t, err)
	require.Equal(t, stickerbot.Allowance{Lots: []stickerbot.Lot{}}, a, "the free mosaic count starts over")
	set, err := f.repo.Settings(ctx, stickerbot.UserID(again))
	require.NoError(t, err)
	require.Equal(t, stickerbot.Settings{}, set, "no Pro")
}
