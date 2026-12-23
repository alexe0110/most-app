package stickerbot_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestCompletePaymentStacksGrants(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	now := e.clock()
	first := stickerbot.Grant{Start: now, End: now.Add(stickerbot.ProPeriod)}
	second := stickerbot.Grant{Start: first.End, End: first.End.Add(stickerbot.ProPeriod)}

	st, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)
	require.True(t, st.Added)
	require.Equal(t, first.End, st.ProUntil)
	require.Equal(t, first, st.Payment.Grant)
	require.Equal(t, stickerbot.ProProduct, st.Payment.Product)

	more, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-2"))
	require.NoError(t, err)
	require.Equal(t, second.End, more.ProUntil, "a second purchase starts where the first ends")
	require.Equal(t, second, more.Payment.Grant)

	again, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)
	require.False(t, again.Added, "a repeated delivery changes nothing")
	require.Equal(t, second.End, again.ProUntil, "and still shows when Pro ends")
	require.Equal(t, first, again.Payment.Grant)

	recorded, err := e.repo.Payment(ctx, "ch-2")
	require.NoError(t, err)
	require.Equal(t, second, recorded.Grant)
	status, err := e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.Equal(t, second.End, status.Until)
	require.Equal(t, -1, status.FreeLeft)
}

func TestCompletePaymentGrantsNothing(t *testing.T) {
	t.Parallel()
	pay := func(mod func(p *stickerbot.Payment)) stickerbot.Payment {
		p := proPayment(alice, "ch")
		mod(&p)
		return p
	}
	tests := []struct {
		name string
		// before runs ahead of the delivery, if set.
		before func(t *testing.T, e *env)
		pay    stickerbot.Payment
		added  bool
		issue  stickerbot.PaymentIssue
	}{
		{
			name:  "amount off the offer: recorded as charged",
			pay:   pay(func(p *stickerbot.Payment) { p.Amount = 149 }),
			added: true, issue: stickerbot.IssueUnknownOffer,
		},
		{
			name: "invoice of another payer",
			pay: pay(func(p *stickerbot.Payment) {
				p.Payload = stickerbot.InvoicePayload(stickerbot.ProProduct, alice.TgID+1, clockStart)
			}),
			added: true, issue: stickerbot.IssuePayerMismatch,
		},
		{
			name:  "payer without a profile",
			pay:   pay(func(p *stickerbot.Payment) { p.User = "" }),
			added: true, issue: stickerbot.IssueNoProfile,
		},
		{
			name: "delivered again after the user's data was deleted",
			before: func(t *testing.T, e *env) {
				_, err := e.svc.CompletePayment(context.Background(), proPayment(alice, "ch"))
				require.NoError(t, err)
				deletedData(t, e)
			},
			pay: proPayment(alice, "ch"),
		},
		{
			name: "delivered again after its Pro ended",
			before: func(t *testing.T, e *env) {
				_, err := e.svc.CompletePayment(context.Background(), proPayment(alice, "ch"))
				require.NoError(t, err)
				e.advance(stickerbot.ProPeriod + time.Hour)
			},
			pay: proPayment(alice, "ch"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			ctx := context.Background()
			if tt.before != nil {
				tt.before(t, e)
			}

			st, err := e.svc.CompletePayment(ctx, tt.pay)

			require.NoError(t, err)
			require.Equal(t, tt.added, st.Added)
			require.True(t, st.ProUntil.IsZero(), "no date to show")
			require.Equal(t, tt.issue, st.Payment.Issue)
			recorded, err := e.repo.Payment(ctx, "ch")
			require.NoError(t, err)
			require.Equal(t, tt.pay.Amount, recorded.Amount)
			require.Equal(t, tt.issue, recorded.Issue)
			if tt.issue != "" {
				require.True(t, recorded.Grant.IsZero(), "a case grants no period")
			}
			status, err := e.svc.Status(ctx, alice)
			require.NoError(t, err)
			require.True(t, status.Until.IsZero(), "no Pro")
		})
	}
}

// A charge for mosaics gives them once, on or off sale, and no Pro.
func TestCompletePaymentGivesMosaics(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	five := paymentFor(alice, "ch", fiveMosaics())
	for i, added := range []bool{true, false} { // the second time Telegram repeats it
		st, err := e.svc.CompletePayment(t.Context(), five)

		require.NoError(t, err)
		require.Equal(t, added, st.Added, i)
		require.True(t, st.Payment.HasMosaics())
		require.Equal(t, stickerbot.MosaicPackProduct, st.Payment.Product)
		require.Equal(t, 5, st.Payment.Units)
		require.True(t, st.ProUntil.IsZero())
		require.True(t, st.Payment.Grant.IsZero())
		plan, err := e.svc.Status(t.Context(), alice)
		require.NoError(t, err)
		require.Equal(t, stickerbot.ProStatus{FreeLeft: stickerbot.FreeMosaics, PaidLeft: 5}, plan)
	}

	deletedData(t, e)
	again, err := e.svc.CompletePayment(t.Context(), five)
	require.NoError(t, err)
	require.False(t, again.Payment.HasMosaics(), "they went with the profile")

	off := five
	off.ChargeID, off.Amount = "off", 15
	st, err := e.svc.CompletePayment(t.Context(), off)
	require.NoError(t, err)
	require.Equal(t, stickerbot.IssueUnknownOffer, st.Payment.Issue)
	require.Zero(t, st.Payment.Units, "a case gives nothing")
}

func TestCompletePaymentAfterFailedWrite(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name string
		// fault breaks recording the payment with err; a nil err repairs it.
		fault    func(r *stickerbottest.FakeRepo, err error)
		recorded bool // the write committed before its answer was lost
	}{
		{"write fails", func(r *stickerbottest.FakeRepo, err error) { r.Fail("AddPayment", err) }, false},
		{"answer lost after commit", func(r *stickerbottest.FakeRepo, err error) { r.Lose("AddPayment", err) }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			ctx := context.Background()
			oneTerm := e.clock().Add(stickerbot.ProPeriod)
			tt.fault(e.repo, boom)

			first, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))

			require.Equal(t, 2, e.repo.Count("AddPayment"), "tried once more")
			st, statusErr := e.svc.Status(ctx, alice)
			require.NoError(t, statusErr)
			if tt.recorded {
				require.NoError(t, err)
				require.True(t, first.Added)
				require.Equal(t, oneTerm, first.ProUntil)
				require.Equal(t, oneTerm, st.Until)
			} else {
				require.ErrorIs(t, err, boom)
				require.True(t, st.Until.IsZero(), "no Pro without a recorded payment")
			}

			tt.fault(e.repo, nil)
			again, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1")) // Telegram redelivers
			require.NoError(t, err)
			require.Equal(t, oneTerm, again.ProUntil, "one period, granted once")
			st, err = e.svc.Status(ctx, alice)
			require.NoError(t, err)
			require.Equal(t, oneTerm, st.Until)
			require.Equal(t, 3, e.repo.Count("AddPayment"))
		})
	}
}

// payStep is one event of a payment history, on a day since its start.
type payStep struct {
	day    int
	pay    string                     // alice pays for this charge, or
	refund string                     // the admin refunds this charge, or
	do     func(t *testing.T, e *env) // something else happens
	payer  int64                      // the refund's payer, for a charge never recorded
	err    error                      // the step's error, if any
}

func TestRefundRetractsUnusedRest(t *testing.T) {
	t.Parallel()
	again := stickerbot.User{ID: "user-1-again", TgID: alice.TgID} // alice's account after a data deletion
	type pro = map[stickerbot.UserID]int
	tests := []struct {
		name  string
		steps []payStep
		// grants are the charges' grants and pro each user's Pro end, in days.
		grants map[string][2]int
		pro    pro
		shown  int // the end of Pro the last refund showed, in days; 0: none
	}{
		{
			name:   "January grant refunded during March's",
			steps:  []payStep{{day: 0, pay: "jan"}, {day: 59, pay: "mar"}, {day: 65, refund: "jan"}},
			grants: map[string][2]int{"jan": {0, 30}, "mar": {59, 89}},
			pro:    pro{alice.ID: 89}, shown: 89,
		},
		{
			name:   "running grant: the next one moves back and keeps its period",
			steps:  []payStep{{day: 0, pay: "a"}, {day: 1, pay: "b"}, {day: 10, refund: "a"}},
			grants: map[string][2]int{"a": {0, 10}, "b": {10, 40}},
			pro:    pro{alice.ID: 40}, shown: 40,
		},
		{
			name:   "grant not started yet",
			steps:  []payStep{{day: 0, pay: "a"}, {day: 1, pay: "b"}, {day: 10, refund: "b"}},
			grants: map[string][2]int{"a": {0, 30}, "b": {30, 30}},
			pro:    pro{alice.ID: 30}, shown: 30,
		},
		{
			name: "middle grant, then the first",
			steps: []payStep{
				{day: 0, pay: "a"}, {day: 1, pay: "b"}, {day: 2, pay: "c"}, {day: 10, refund: "b"}, {day: 20, refund: "a"},
			},
			grants: map[string][2]int{"a": {0, 20}, "b": {30, 30}, "c": {20, 50}},
			pro:    pro{alice.ID: 50}, shown: 50,
		},
		{
			name:   "partly used single grant: Pro ends now",
			steps:  []payStep{{day: 0, pay: "a"}, {day: 10, refund: "a"}},
			grants: map[string][2]int{"a": {0, 10}},
			pro:    pro{alice.ID: 10},
		},
		{
			name:  "legacy charge without a grant: access kept",
			steps: []payStep{{day: 0, do: legacyPaid("old", 30*day)}, {day: 10, refund: "old"}},
			pro:   pro{alice.ID: 30}, shown: 30,
		},
		{
			name:   "support case: closed, Pro kept",
			steps:  []payStep{{day: 0, pay: "a"}, {day: 1, do: paidAmount("case", 149)}, {day: 5, refund: "case"}},
			grants: map[string][2]int{"a": {0, 30}},
			pro:    pro{alice.ID: 30}, shown: 30,
		},
		{
			name: "charge unlinked by a data deletion: the new account keeps its Pro",
			steps: []payStep{
				{day: 0, pay: "a"}, {day: 1, do: deletedData}, {day: 2, do: paidBy(again, "b")}, {day: 5, refund: "a"},
			},
			grants: map[string][2]int{"a": {0, 5}, "b": {2, 32}},
			pro:    pro{again.ID: 32},
		},
		{
			name: "refund before the payment arrives",
			steps: []payStep{
				{day: 0, refund: "lost", payer: alice.TgID}, {day: 1, pay: "lost", err: stickerbot.ErrAlreadyRefunded},
			},
		},
		{
			name:   "refund twice",
			steps:  []payStep{{day: 0, pay: "a"}, {day: 10, refund: "a"}, {day: 11, refund: "a", err: stickerbot.ErrAlreadyRefunded}},
			grants: map[string][2]int{"a": {0, 10}},
			pro:    pro{alice.ID: 10},
		},
		{
			name:  "unknown charge",
			steps: []payStep{{day: 0, refund: "nope", err: stickerbot.ErrNotFound}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			start := e.clock()
			var last stickerbot.Refund
			var returned []string
			for _, s := range tt.steps {
				e.advance(start.Add(time.Duration(s.day) * day).Sub(e.clock()))
				var err error
				switch {
				case s.pay != "":
					_, err = e.svc.CompletePayment(context.Background(), proPayment(alice, s.pay))
				case s.refund != "":
					var r stickerbot.Refund
					r, err = e.svc.Refund(context.Background(), s.refund, s.payer)
					if err == nil {
						last, returned = r, append(returned, s.refund)
						require.Equal(t, e.clock(), r.Payment.RefundedAt)
					}
				default:
					s.do(t, e)
				}
				if s.err != nil {
					require.ErrorIs(t, err, s.err)
				} else {
					require.NoError(t, err)
				}
			}
			require.Equal(t, tt.grants, grantDays(e.repo, start), "grants")
			require.Equal(t, tt.pro, proDays(e.repo, start), "Pro ends")
			require.Equal(t, tt.shown, daysSince(start, last.ProUntil), "the end of Pro shown")
			require.Equal(t, returned, e.pay.Refunded, "Stars returned once per refund")
		})
	}
}

func TestRefundAlreadyRefundedInTelegram(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		charge string
		payer  int64
		err    error
		user   stickerbot.UserID // the refunded row's link
	}{
		{"recorded charge: the database catches up", "ch-1", 0, nil, alice.ID},
		{"charge never recorded: a marker, and the admin is told", "lost", alice.TgID, stickerbot.ErrAlreadyRefunded, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			ctx := context.Background()
			_, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
			require.NoError(t, err)
			e.pay.Fail("Refund", stickerbot.ErrAlreadyRefunded)

			_, err = e.svc.Refund(ctx, tt.charge, tt.payer)

			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			p, err := e.repo.Payment(ctx, tt.charge)
			require.NoError(t, err)
			require.False(t, p.RefundedAt.IsZero())
			require.Equal(t, tt.user, p.User)
		})
	}
}

func TestRefundCatchesUpAfterFailedWrite(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	paid, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)
	boom := errors.New("boom")
	e.repo.Fail("RefundPayment", boom)

	_, err = e.svc.Refund(ctx, "ch-1", 0)

	require.ErrorIs(t, err, boom)
	require.Equal(t, []string{"ch-1"}, e.pay.Refunded, "Telegram returned the Stars")
	p, err := e.repo.Payment(ctx, "ch-1")
	require.NoError(t, err)
	require.True(t, p.RefundedAt.IsZero(), "the database missed the refund")
	st, err := e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.Equal(t, paid.ProUntil, st.Until, "Pro is still on")

	e.repo.Fail("RefundPayment", nil)
	_, err = e.svc.Refund(ctx, "ch-1", 0)
	require.NoError(t, err, "Telegram answers already refunded, the database catches up")
	p, err = e.repo.Payment(ctx, "ch-1")
	require.NoError(t, err)
	require.False(t, p.RefundedAt.IsZero())
	st, err = e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.True(t, st.Until.IsZero(), "Pro is taken back")
	require.Equal(t, 2, e.pay.Count("Refund"))
	require.Equal(t, []string{"ch-1"}, e.pay.Refunded, "the Stars are returned once")
}

// A refund leaves the mosaics the purchase paid for, unsettled ones too, and
// takes the rest. Reported again, it says how things stand by then.
func TestRefundTakesUnusedMosaics(t *testing.T) {
	t.Parallel()
	const free = stickerbot.FreeMosaics
	tests := []struct {
		name  string
		setup func(*testing.T, *env) // after the free ones and the purchase
		used  int
		taken int
		plan  stickerbot.ProStatus // after the refund
	}{
		{name: "unused", taken: 5},
		{name: "partly used", setup: mosaics(2), used: 2, taken: 3},
		{name: "fully used", setup: mosaics(5), used: 5},
		{name: "deleted ones are used too", setup: steps(mosaics(1), deletedMosaics), used: 1, taken: 4},
		{name: "a refused one is not", setup: failed(stickerbot.ErrRejected), taken: 5},
		{
			name:  "an unsettled one is left to finish",
			setup: failed(context.DeadlineExceeded), taken: 4, plan: stickerbot.ProStatus{Pending: 1},
		},
		{name: "another purchase stays", setup: steps(mosaics(2), bought("b", 3)), used: 2, taken: 3, plan: stickerbot.ProStatus{PaidLeft: 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			steps(mosaics(free), paidFive("a"))(t, e)
			if tt.setup != nil {
				tt.setup(t, e)
			}

			r, err := e.svc.Refund(t.Context(), "a", 0)

			require.NoError(t, err)
			require.Equal(t, 5, r.Payment.Units)
			require.Equal(t, tt.used, r.Used)
			require.Equal(t, tt.plan.Pending, r.Pending)
			require.Equal(t, tt.taken, r.TakenBack())
			plan, err := e.svc.Status(t.Context(), alice)
			require.NoError(t, err)
			require.Equal(t, tt.plan, plan)
			again, err := e.svc.RecordRefund(t.Context(), "a", alice.TgID)
			require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
			require.Equal(t, r, again, "nothing has been settled since")
			require.Equal(t, []string{"a"}, e.pay.Refunded, "the whole charge, once")
		})
	}
}
