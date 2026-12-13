//go:build integration

package postgres_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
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

func TestUsersEnsureLookup(t *testing.T) {
	f := newFixture(t)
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

	list, err := f.repo.Packs(ctx, u, 10)
	require.NoError(t, err)
	require.Equal(t, []stickerbot.PackID{m.ID, b.ID, a.ID}, packIDs(list))

	require.NoError(t, f.repo.DeletePack(ctx, u, a.ID))
	_, err = f.repo.CurrentPack(ctx, u)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
	require.NoError(t, f.repo.DeletePack(ctx, u, m.ID))
	list, err = f.repo.Packs(ctx, u, 10)
	require.NoError(t, err)
	require.Equal(t, []stickerbot.PackID{b.ID}, packIDs(list))

	n, err := f.repo.MosaicsSince(ctx, u, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	require.Equal(t, 1, n, "deleted mosaics still count")
	n, err = f.repo.MosaicsSince(ctx, u, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestPaymentsAndPro(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u := f.user(t)
	charge := uniqueName("ch")
	p := stickerbot.Payment{User: u, TgUserID: 1, ChargeID: charge, Payload: stickerbot.ProPayload, Amount: stickerbot.ProPrice}

	until, added, err := f.repo.AddPayment(ctx, p, stickerbot.ProPeriod)
	require.NoError(t, err)
	require.True(t, added)
	require.WithinDuration(t, time.Now().Add(stickerbot.ProPeriod), until, time.Minute)

	again, added, err := f.repo.AddPayment(ctx, p, stickerbot.ProPeriod)
	require.NoError(t, err)
	require.False(t, added)
	require.True(t, until.Equal(again))

	p.ChargeID = charge + "2"
	longer, added, err := f.repo.AddPayment(ctx, p, stickerbot.ProPeriod)
	require.NoError(t, err)
	require.True(t, added)
	require.WithinDuration(t, until.Add(stickerbot.ProPeriod), longer, time.Second)

	require.NoError(t, f.repo.SetNextTitle(ctx, u, "Т"))
	set, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.True(t, longer.Equal(set.ProUntil), "a title change keeps Pro")
	require.Equal(t, "Т", set.NextTitle)

	got, err := f.repo.Payment(ctx, charge)
	require.NoError(t, err)
	require.Equal(t, u, got.User)
	require.Equal(t, stickerbot.ProPrice, got.Amount)

	require.NoError(t, f.repo.RefundPayment(ctx, charge, stickerbot.ProPeriod))
	require.ErrorIs(t, f.repo.RefundPayment(ctx, charge, stickerbot.ProPeriod), stickerbot.ErrAlreadyRefunded)
	set, err = f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.WithinDuration(t, until, set.ProUntil, time.Second)
	_, err = f.repo.Payment(ctx, "missing")
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	empty, err := f.repo.Settings(ctx, f.user(t))
	require.NoError(t, err)
	require.Equal(t, stickerbot.Settings{}, empty)
}

func packIDs(ps []stickerbot.Pack) []stickerbot.PackID {
	out := make([]stickerbot.PackID, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

// TestOtherBotCannotPurgeStickers covers: deleting data is per bot, so the shared
// users row cannot be purged while the user has packs or settings here.
func TestOtherBotCannotPurgeStickers(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	for _, hold := range []func(u stickerbot.UserID) error{
		func(u stickerbot.UserID) error {
			_, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: u, Kind: stickerbot.KindStickers, Name: uniqueName("p"), Title: "P", Count: 1})
			return err
		},
		func(u stickerbot.UserID) error { return f.repo.SetNextTitle(ctx, u, "T") },
	} {
		u := f.user(t)
		require.NoError(t, hold(u))
		_, err := pool.Exec(ctx, `delete from users where id = $1::uuid`, string(u))
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr)
		require.Equal(t, "23503", pgErr.Code, "foreign key violation")
	}
}

func TestDeleteUserData(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	u, other := f.user(t), f.user(t)
	for _, owner := range []stickerbot.UserID{u, other} {
		_, err := f.repo.CreatePack(ctx, stickerbot.NewPack{User: owner, Kind: stickerbot.KindStickers, Name: uniqueName("p"), Title: "P", Count: 1})
		require.NoError(t, err)
		_, err = f.repo.CreatePack(ctx, stickerbot.NewPack{User: owner, Kind: stickerbot.KindMosaic, Name: uniqueName("m"), Title: "M", Count: 2})
		require.NoError(t, err)
	}
	charge := uniqueName("ch")
	_, _, err := f.repo.AddPayment(ctx, stickerbot.Payment{User: u, TgUserID: 7, ChargeID: charge, Payload: stickerbot.ProPayload, Amount: stickerbot.ProPrice}, stickerbot.ProPeriod)
	require.NoError(t, err)
	require.NoError(t, f.repo.SetNextTitle(ctx, u, "T"))

	require.NoError(t, f.repo.DeleteUserData(ctx, u))
	require.NoError(t, f.repo.DeleteUserData(ctx, u), "twice is fine")

	ps, err := f.repo.Packs(ctx, u, 10)
	require.NoError(t, err)
	require.Empty(t, ps)
	n, err := f.repo.MosaicsSince(ctx, u, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	require.Zero(t, n, "deleted, not hidden")
	set, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.Equal(t, stickerbot.Settings{}, set)
	p, err := f.repo.Payment(ctx, charge)
	require.NoError(t, err)
	require.Empty(t, p.User, "unlinked")
	require.Equal(t, int64(7), p.TgUserID, "the payer stays for a refund")
	require.NoError(t, f.repo.RefundPayment(ctx, charge, stickerbot.ProPeriod))

	theirs, err := f.repo.Packs(ctx, other, 10)
	require.NoError(t, err)
	require.Len(t, theirs, 2, "another user keeps theirs")
	var alive bool
	require.NoError(t, pool.QueryRow(ctx, `select deleted_at is null from users where id = $1::uuid`, string(u)).Scan(&alive))
	require.True(t, alive, "the shared user row stays")
}
