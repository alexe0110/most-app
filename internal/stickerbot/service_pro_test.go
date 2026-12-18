package stickerbot_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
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
