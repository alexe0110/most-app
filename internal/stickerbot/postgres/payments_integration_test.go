//go:build integration

package postgres_test

import (
	"context"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
)

func TestPaymentsAndPro(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u := f.user(t)
	charge := uniqueName("ch")
	p := stickerbot.Payment{
		User: u, TgUserID: 1, ChargeID: charge, Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 1, time.Now()),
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

	// Refunded before it was used, the first grant goes whole, and the
	// second moves back into its place.
	refund, err := f.repo.RefundPayment(ctx, charge, 7, at)
	require.NoError(t, err)
	require.WithinDuration(t, first.End, refund.ProUntil, 0)
	requireGrant(t, stickerbot.Grant{Start: at, End: at}, refund.Payment.Grant)
	_, err = f.repo.RefundPayment(ctx, charge, 7, at)
	require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
	moved, err := f.repo.Payment(ctx, charge+"2")
	require.NoError(t, err)
	requireGrant(t, first, moved.Grant)
	set, err = f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.WithinDuration(t, first.End, set.ProUntil, 0)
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
				User: u, TgUserID: 1, Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 1, time.Now()), Amount: 149,
				Issue: stickerbot.IssueUnknownOffer,
			},
		},
		{
			name: "amount beyond 32 bits: a case, stored as charged",
			p: stickerbot.Payment{
				User: u, TgUserID: 1, Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 1, time.Now()), Amount: math.MaxInt32 + 1,
				Issue: stickerbot.IssueUnknownOffer,
			},
		},
		{
			name: "unlinked charge",
			p: stickerbot.Payment{
				TgUserID: 1, Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 1, time.Now()), Amount: stickerbot.ProPrice,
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

	refunded := stickerbot.Payment{
		User: u, TgUserID: 1, ChargeID: uniqueName("ch"), Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 1, time.Now()), Amount: 149,
		Issue: stickerbot.IssueUnknownOffer,
	}
	_, err = f.repo.AddPayment(ctx, refunded, 0, time.Now())
	require.NoError(t, err)
	_, err = f.repo.RefundPayment(ctx, refunded.ChargeID, 1, time.Now())
	require.NoError(t, err)
	open, err := f.repo.OpenPaymentCases(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, open, "only the unrefunded support cases are open")
}

// A case is found by the payer's Telegram account, with a profile or without, and
// is over once refunded.
func TestHasOpenPaymentCase(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u := f.user(t)
	charge := func(payer int64, user stickerbot.UserID, issue stickerbot.PaymentIssue) stickerbot.Payment {
		p := stickerbot.Payment{User: user, TgUserID: payer, ChargeID: uniqueName("ch"), Amount: 1, Issue: issue}
		_, err := f.repo.AddPayment(ctx, p, 0, time.Now())
		require.NoError(t, err)
		return p
	}
	refund := func(p stickerbot.Payment) {
		_, err := f.repo.RefundPayment(ctx, p.ChargeID, p.TgUserID, time.Now())
		require.NoError(t, err)
	}
	charge(1, u, "")
	charge(2, u, stickerbot.IssueUnknownOffer)
	charge(3, "", stickerbot.IssueNoProfile)
	refund(charge(4, u, stickerbot.IssuePayerMismatch))
	refund(charge(5, "", stickerbot.IssueNoProfile))
	charge(5, "", stickerbot.IssueNoProfile)
	refund(stickerbot.Payment{ChargeID: uniqueName("ch"), TgUserID: 6}) // a marker without a purchase

	for payer, want := range map[int64]bool{1: false, 2: true, 3: true, 4: false, 5: true, 6: false, 7: false} {
		got, err := f.repo.HasOpenPaymentCase(ctx, payer)
		require.NoError(t, err)
		require.Equal(t, want, got, "payer %d", payer)
	}
}

// A refund says how many mosaics the purchase made and how many are unsettled, and
// repeated, how many by then. The receipt counts the same.
func TestRefundOfMosaics(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	tests := []struct {
		name                        string
		committed, reserved, failed int
	}{
		{name: "unused"},
		{name: "given back", failed: 2},
		{name: "partly used", committed: 2, reserved: 1, failed: 1},
		{name: "fully used", committed: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := f.user(t)
			for range stickerbot.FreeMosaics {
				f.reserve(t, u, time.Now())
			}
			charge := f.buy(t, u, 5)
			for range tt.failed {
				_, err := f.repo.ReleaseUse(ctx, f.reserve(t, u, time.Now()).ID)
				require.NoError(t, err)
			}
			for range tt.committed {
				p, err := f.repo.CreatePack(ctx, packOf(f.reserve(t, u, time.Now())))
				require.NoError(t, err)
				require.NoError(t, f.repo.DeletePack(ctx, u, p.ID), "a deleted one is used too")
			}
			var unsettled []stickerbot.UseID
			for range tt.reserved {
				unsettled = append(unsettled, f.reserve(t, u, time.Now()).ID)
			}
			other := f.buy(t, u, 1)

			r, err := f.repo.RefundPayment(ctx, charge, 7, time.Now())

			require.NoError(t, err)
			require.Equal(t, 5, r.Payment.Units)
			require.Equal(t, tt.committed, r.Used)
			require.Equal(t, tt.reserved, r.Pending)
			one, err := f.repo.Receipt(ctx, u, charge)
			require.NoError(t, err)
			require.Equal(t, 5, one.Units)
			require.Equal(t, tt.committed, one.Used)
			require.Equal(t, tt.reserved, one.Pending)
			require.False(t, one.RefundedAt.IsZero())
			for _, id := range unsettled {
				_, err := f.repo.ReleaseUse(ctx, id)
				require.NoError(t, err)
			}
			again, err := f.repo.RefundPayment(ctx, charge, 7, time.Now())
			require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
			require.Equal(t, r.Payment, again.Payment)
			require.Equal(t, tt.committed, again.Used)
			require.Zero(t, again.Pending)
			all, err := f.repo.Receipts(ctx, u, stickerbot.MaxReceipts)
			require.NoError(t, err)
			require.Len(t, all, 2)
			one.Pending = 0 // settled since
			require.Contains(t, all, one)
			a, err := f.repo.Allowance(ctx, u, time.Now())
			require.NoError(t, err)
			require.Equal(t, []stickerbot.Lot{{ChargeID: other, Left: 1}}, a.Lots, "another purchase stays")
		})
	}
}

// A mosaic charge delivered to two processes at once gives one purchase. It stays
// without a user once their data is deleted, and can still be refunded.
func TestMosaicPurchase_onceAndOutlivesItsUser(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	u := f.user(t)
	p := stickerbot.Payment{User: u, TgUserID: 7, ChargeID: uniqueName("ch"), Payload: "p", Amount: 49, Units: 5}
	const n = 8
	added, errs := make([]bool, n), make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			st, err := f.repo.AddPayment(ctx, p, 0, time.Now())
			added[i], errs[i] = st.Added, err
		})
	}
	close(start)
	wg.Wait()

	wins := 0
	for i := range n {
		require.NoError(t, errs[i])
		if added[i] {
			wins++
		}
	}
	require.Equal(t, 1, wins)
	a, err := f.repo.Allowance(ctx, u, time.Now())
	require.NoError(t, err)
	require.Equal(t, []stickerbot.Lot{{ChargeID: p.ChargeID, Left: 5}}, a.Lots)

	require.NoError(t, f.repo.DeleteUserData(ctx, u))
	again, err := f.repo.AddPayment(ctx, p, 0, time.Now())
	require.NoError(t, err)
	require.False(t, again.Added)
	require.Empty(t, again.Payment.User)
	r, err := f.repo.RefundPayment(ctx, p.ChargeID, 7, time.Now())
	require.NoError(t, err)
	require.Equal(t, 5, r.Payment.Units)
	require.Empty(t, r.Payment.User)
	require.Zero(t, r.Used)
}

func requireGrant(t *testing.T, want, got stickerbot.Grant) {
	t.Helper()
	require.WithinDuration(t, want.Start, got.Start, 0, "grant start")
	require.WithinDuration(t, want.End, got.End, 0, "grant end")
}

// Two purchases of one user and a refund of the first race; whichever order
// the database picks, the ledger stays consistent.
func TestConcurrentRefundAndPayment(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for range 5 {
		u := f.user(t)
		base := uniqueName("race")
		first, second := base+"1", base+"2"
		pay := func(charge string) error {
			_, err := f.repo.AddPayment(ctx, stickerbot.Payment{
				User: u, TgUserID: 7, ChargeID: charge, Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 7, time.Now()),
				Amount: stickerbot.ProPrice, Product: stickerbot.ProProduct,
			}, stickerbot.ProPeriod, time.Now())
			return err
		}
		start := make(chan struct{})
		run := func(fn func() error) <-chan error {
			out := make(chan error, 1)
			go func() {
				<-start
				out <- fn()
			}()
			return out
		}
		firstErr := run(func() error { return pay(first) })
		secondErr := run(func() error { return pay(second) })
		refundErr := run(func() error {
			_, err := f.repo.RefundPayment(ctx, first, 7, time.Now())
			return err
		})
		close(start)

		require.NoError(t, <-refundErr)
		require.NoError(t, <-secondErr)
		if err := <-firstErr; err != nil {
			require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded, "the refund came first")
		}
		requireLedger(t, f, u, first, second)
	}
}

// requireLedger checks a user's charges against their Pro: live grants do not
// overlap, Pro ends with the latest of them, and a refunded grant keeps no
// time after its refund.
func requireLedger(t *testing.T, f fixture, u stickerbot.UserID, charges ...string) {
	t.Helper()
	var live []stickerbot.Grant
	for _, charge := range charges {
		p, err := f.repo.Payment(t.Context(), charge)
		require.NoError(t, err)
		g := p.Grant
		if !p.RefundedAt.IsZero() {
			require.True(t, !g.End.After(p.RefundedAt) || g.End.Equal(g.Start), "%s keeps time after its refund", charge)
			continue
		}
		require.False(t, g.IsZero(), "%s granted Pro", charge)
		live = append(live, g)
	}
	slices.SortFunc(live, func(a, b stickerbot.Grant) int { return a.Start.Compare(b.Start) })
	for i := 1; i < len(live); i++ {
		require.False(t, live[i].Start.Before(live[i-1].End), "live grants overlap")
	}
	set, err := f.repo.Settings(t.Context(), u)
	require.NoError(t, err)
	require.NotEmpty(t, live)
	require.WithinDuration(t, live[len(live)-1].End, set.ProUntil, 0, "Pro ends with the latest live grant")
}

// A write that fails midway leaves nothing behind: a payment commits with its
// grant, a refund with its retraction, or neither does.
func TestPaymentWritesRollBack(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	u := f.user(t)
	p := stickerbot.Payment{
		User: u, TgUserID: 7, ChargeID: uniqueName("ch"), Payload: stickerbot.InvoicePayload(stickerbot.ProProduct, 7, time.Now()),
		Amount: stickerbot.ProPrice, Product: stickerbot.ProProduct,
	}
	paid, err := f.repo.AddPayment(ctx, p, stickerbot.ProPeriod, time.Now())
	require.NoError(t, err)
	failSettingsWrites(t, pool, u)

	next := p
	next.ChargeID = p.ChargeID + "2"
	_, err = f.repo.AddPayment(ctx, next, stickerbot.ProPeriod, time.Now())
	require.Error(t, err)
	_, err = f.repo.Payment(ctx, next.ChargeID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound, "no payment without its grant")

	_, err = f.repo.RefundPayment(ctx, p.ChargeID, 7, time.Now())
	require.Error(t, err)
	kept, err := f.repo.Payment(ctx, p.ChargeID)
	require.NoError(t, err)
	require.True(t, kept.RefundedAt.IsZero(), "no refund without its retraction")
	requireGrant(t, paid.Payment.Grant, kept.Grant)
	set, err := f.repo.Settings(ctx, u)
	require.NoError(t, err)
	require.WithinDuration(t, paid.ProUntil, set.ProUntil, 0)
}

// failSettingsWrites makes every write to the user's settings fail until the
// test ends.
func failSettingsWrites(t *testing.T, pool *pgxpool.Pool, u stickerbot.UserID) {
	t.Helper()
	// DDL takes no parameters; u is a UUID the database made, cast back to one.
	_, err := pool.Exec(t.Context(), `create function stickers.test_fail_settings() returns trigger
language plpgsql as $$
begin
    if new.user_id = '`+string(u)+`'::uuid then
        raise exception 'settings write refused';
    end if;
    return new;
end $$`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := pool.Exec(context.Background(), `drop function stickers.test_fail_settings() cascade`)
		require.NoError(t, err)
	})
	_, err = pool.Exec(t.Context(), `create trigger test_fail_settings before insert or update on stickers.settings
for each row execute function stickers.test_fail_settings()`)
	require.NoError(t, err)
}
