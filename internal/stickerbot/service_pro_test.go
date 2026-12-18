package stickerbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestCompletePaymentExtendsAndIsIdempotent(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	until, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)
	require.Equal(t, e.clock().Add(stickerbot.ProPeriod), until)

	again, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
	require.NoError(t, err)
	require.Equal(t, until, again, "a repeated delivery changes nothing")

	more, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-2"))
	require.NoError(t, err)
	require.Equal(t, until.Add(stickerbot.ProPeriod), more, "a second purchase extends")

	st, err := e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.Equal(t, more, st.Until)
	require.Equal(t, -1, st.FreeLeft)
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
			until, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1")) // Telegram redelivers
			require.NoError(t, err)
			require.Equal(t, oneTerm, until, "one period, granted once")
			st, err = e.svc.Status(ctx, alice)
			require.NoError(t, err)
			require.Equal(t, oneTerm, st.Until)
			require.Equal(t, 2, e.repo.Count("AddPayment"))
		})
	}
}

func TestCheckOrder(t *testing.T) {
	t.Parallel()
	require.NoError(t, stickerbot.CheckOrder(stickerbot.ProPayload, "XTR", stickerbot.ProPrice))
	require.ErrorIs(t, stickerbot.CheckOrder("other", "XTR", stickerbot.ProPrice), stickerbot.ErrBadOrder)
	require.ErrorIs(t, stickerbot.CheckOrder(stickerbot.ProPayload, "USD", stickerbot.ProPrice), stickerbot.ErrBadOrder)
	require.ErrorIs(t, stickerbot.CheckOrder(stickerbot.ProPayload, "XTR", 1), stickerbot.ErrBadOrder)

	e := defaultEnv()
	p := proPayment(alice, "ch")
	p.Amount = 1
	_, err := e.svc.CompletePayment(context.Background(), p)
	require.ErrorIs(t, err, stickerbot.ErrBadOrder)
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
	until, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch-1"))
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
	require.Equal(t, until, st.Until, "Pro is still on")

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
