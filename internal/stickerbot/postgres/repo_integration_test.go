//go:build integration

package postgres_test

import (
	"context"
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
	p := stickerbot.Payment{
		User: u, TgUserID: 1, ChargeID: charge, Payload: stickerbot.InvoicePayload(1),
		Amount: stickerbot.ProPrice, Product: stickerbot.ProProduct,
	}
	at := time.Now().Truncate(time.Microsecond) // what Postgres keeps
	first := stickerbot.Grant{Start: at, End: at.Add(stickerbot.ProPeriod)}
	second := stickerbot.Grant{Start: first.End, End: first.End.Add(stickerbot.ProPeriod)}

	st, err := f.repo.AddPayment(ctx, p, stickerbot.ProPeriod, at)
	require.NoError(t, err)
	require.True(t, st.Added)
	require.WithinDuration(t, first.End, st.ProUntil, 0)
	requireGrant(t, first, st.Payment.Grant)

	again, err := f.repo.AddPayment(ctx, p, stickerbot.ProPeriod, at.Add(time.Hour))
	require.NoError(t, err)
	require.False(t, again.Added)
	require.WithinDuration(t, first.End, again.ProUntil, 0, "a repeat shows when Pro ends")
	requireGrant(t, first, again.Payment.Grant)

	p.ChargeID = charge + "2"
	st, err = f.repo.AddPayment(ctx, p, stickerbot.ProPeriod, at)
	require.NoError(t, err)
	require.True(t, st.Added)
	require.WithinDuration(t, second.End, st.ProUntil, 0, "a second purchase starts where the first ends")

	for id, want := range map[string]stickerbot.Grant{charge: first, charge + "2": second} {
		got, err := f.repo.Payment(ctx, id)
		require.NoError(t, err)
		require.Equal(t, u, got.User)
		require.Equal(t, stickerbot.ProPrice, got.Amount)
		require.Equal(t, stickerbot.ProProduct, got.Product)
		require.Empty(t, got.Issue)
		requireGrant(t, want, got.Grant)
	}

	require.NoError(t, f.repo.SetNextTitle(ctx, u, "Т"))
	set, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.WithinDuration(t, second.End, set.ProUntil, 0, "a title change keeps Pro")
	require.Equal(t, "Т", set.NextTitle)

	_, err = f.repo.RefundPayment(ctx, charge, 7, stickerbot.ProPeriod)
	require.NoError(t, err)
	_, err = f.repo.RefundPayment(ctx, charge, 7, stickerbot.ProPeriod)
	require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
	set, err = f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.WithinDuration(t, first.End, set.ProUntil, time.Second)
	_, err = f.repo.Payment(ctx, "missing")
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	empty, err := f.repo.Settings(ctx, f.user(t))
	require.NoError(t, err)
	require.Equal(t, stickerbot.Settings{}, empty)
}

func TestPaymentWithoutGrant(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u := f.user(t)
	tests := []struct {
		name   string
		p      stickerbot.Payment
		period time.Duration
	}{
		{
			name: "support case, recorded as charged",
			p: stickerbot.Payment{
				User: u, TgUserID: 1, Payload: stickerbot.InvoicePayload(1), Amount: 149,
				Issue: stickerbot.IssueUnknownOffer,
			},
		},
		{
			name: "unlinked charge",
			p: stickerbot.Payment{
				TgUserID: 1, Payload: stickerbot.InvoicePayload(1), Amount: stickerbot.ProPrice,
				Product: stickerbot.ProProduct,
			},
			period: stickerbot.ProPeriod,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.p
			p.ChargeID = uniqueName("ch")

			st, err := f.repo.AddPayment(ctx, p, tt.period, time.Now())

			require.NoError(t, err)
			require.True(t, st.Added)
			require.True(t, st.ProUntil.IsZero())
			got, err := f.repo.Payment(ctx, p.ChargeID)
			require.NoError(t, err)
			require.Equal(t, p.User, got.User)
			require.Equal(t, p.Amount, got.Amount)
			require.Equal(t, p.Product, got.Product)
			require.Equal(t, p.Issue, got.Issue)
			require.True(t, got.Grant.IsZero())

			again, err := f.repo.AddPayment(ctx, p, tt.period, time.Now())
			require.NoError(t, err)
			require.False(t, again.Added)
			require.True(t, again.ProUntil.IsZero(), "no date to show")
			require.Equal(t, p.Issue, again.Payment.Issue)
		})
	}
	set, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.True(t, set.ProUntil.IsZero(), "no Pro")
}

func requireGrant(t *testing.T, want, got stickerbot.Grant) {
	t.Helper()
	require.WithinDuration(t, want.Start, got.Start, 0, "grant start")
	require.WithinDuration(t, want.End, got.End, 0, "grant end")
}

func packIDs(ps []stickerbot.Pack) []stickerbot.PackID {
	out := make([]stickerbot.PackID, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

func TestConcurrentRefundAndPayment(t *testing.T) {
	f := newFixture(t)
	u := f.user(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const charge = "refund-race"
	p := stickerbot.Payment{
		User: u, TgUserID: 7, ChargeID: charge, Payload: stickerbot.InvoicePayload(7),
		Amount: stickerbot.ProPrice, Product: stickerbot.ProProduct,
	}
	start := make(chan struct{})
	payErr := make(chan error, 1)
	refundErr := make(chan error, 1)
	go func() {
		<-start
		_, err := f.repo.AddPayment(ctx, p, stickerbot.ProPeriod, time.Now())
		payErr <- err
	}()
	go func() {
		<-start
		_, err := f.repo.RefundPayment(ctx, charge, p.TgUserID, stickerbot.ProPeriod)
		refundErr <- err
	}()
	close(start)
	require.NoError(t, <-refundErr)
	if err := <-payErr; err != nil {
		require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
	}
	recorded, err := f.repo.Payment(ctx, charge)
	require.NoError(t, err)
	require.False(t, recorded.RefundedAt.IsZero())
	settings, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.False(t, settings.ProUntil.After(time.Now().Add(time.Second)))

	_, err = f.repo.AddPayment(ctx, p, stickerbot.ProPeriod, time.Now())
	require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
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
		User: u, TgUserID: 7, ChargeID: uniqueName("ch"), Payload: stickerbot.InvoicePayload(7),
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
	_, err = f.repo.RefundPayment(ctx, paid.ChargeID, 7, stickerbot.ProPeriod)
	require.NoError(t, err)

	theirs, err := f.repo.Packs(ctx, other, 10)
	require.NoError(t, err)
	require.Len(t, theirs, 2, "another user keeps theirs")

	again, err := f.users.Ensure(ctx, tgID, "")
	require.NoError(t, err)
	require.NotEqual(t, id, again, "a returning user gets a fresh id")
	ps, err := f.repo.Packs(ctx, stickerbot.UserID(again), 10)
	require.NoError(t, err)
	require.Empty(t, ps)
	n, err := f.repo.MosaicsSince(ctx, stickerbot.UserID(again), time.Now().Add(-time.Hour))
	require.NoError(t, err)
	require.Zero(t, n, "the free mosaic count starts over")
	set, err := f.repo.Settings(ctx, stickerbot.UserID(again))
	require.NoError(t, err)
	require.Equal(t, stickerbot.Settings{}, set, "no Pro")
}
