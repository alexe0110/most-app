package stickerbot_test

import (
	"context"
	"errors"
	"testing"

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
			name:  "invoice of another payer",
			pay:   pay(func(p *stickerbot.Payment) { p.Payload = stickerbot.InvoicePayload(alice.TgID + 1) }),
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
				require.NoError(t, e.svc.DeleteData(context.Background(), alice))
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

func TestCompletePaymentAfterFailedWrite(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name string
		// fault breaks recording the payment with err; a nil err repairs it.
		fault func(r *stickerbottest.FakeRepo, err error)
		proOn bool // the write committed before its answer was lost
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

			_, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))

			require.ErrorIs(t, err, boom)
			st, err := e.svc.Status(ctx, alice)
			require.NoError(t, err)
			if tt.proOn {
				require.Equal(t, oneTerm, st.Until)
			} else {
				require.True(t, st.Until.IsZero(), "no Pro without a recorded payment")
			}

			tt.fault(e.repo, nil)
			again, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1")) // Telegram redelivers
			require.NoError(t, err)
			require.Equal(t, oneTerm, again.ProUntil, "one period, granted once")
			st, err = e.svc.Status(ctx, alice)
			require.NoError(t, err)
			require.Equal(t, oneTerm, st.Until)
			require.Equal(t, 2, e.repo.Count("AddPayment"))
		})
	}
}

func TestRefund(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	_, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)

	p, err := e.svc.Refund(ctx, "ch-1", 0)
	require.NoError(t, err)
	require.Equal(t, alice.TgID, p.TgUserID)
	require.Equal(t, []string{"ch-1"}, e.pay.Refunded)
	st, err := e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.True(t, st.Until.IsZero(), "Pro is taken back")

	_, err = e.svc.Refund(ctx, "ch-1", 0)
	require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
	_, err = e.svc.Refund(ctx, "nope", 0)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

func TestRefundAlreadyRefundedInTelegram(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	_, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)
	e.pay.Fail("Refund", stickerbot.ErrAlreadyRefunded)
	_, err = e.svc.Refund(ctx, "ch-1", 0)
	require.NoError(t, err, "the database catches up with Telegram")
	pay, err := e.repo.Payment(ctx, "ch-1")
	require.NoError(t, err)
	require.False(t, pay.RefundedAt.IsZero())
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

func TestRefundUnrecordedCharge(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	p, err := e.svc.Refund(ctx, "lost", alice.TgID)
	require.NoError(t, err)
	require.Equal(t, alice.TgID, p.TgUserID)
	require.Equal(t, []string{"lost"}, e.pay.Refunded)

	_, err = e.svc.CompletePayment(ctx, proPayment(alice, "lost"))
	require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)

	e.pay.Fail("Refund", stickerbot.ErrAlreadyRefunded)
	_, err = e.svc.Refund(ctx, "already-returned", alice.TgID)
	require.ErrorIs(t, err, stickerbot.ErrAlreadyRefunded)
	p, err = e.repo.Payment(ctx, "already-returned")
	require.NoError(t, err)
	require.False(t, p.RefundedAt.IsZero())
	require.Empty(t, p.User)
}
