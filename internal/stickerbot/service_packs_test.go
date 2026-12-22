package stickerbot_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestPacksCurrentAndDelete(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	first, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	_, err = e.svc.StartNewPack(ctx, alice, "Второй")
	require.NoError(t, err)
	second, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)
	m, err := e.svc.MakeMosaic(ctx, alice, "c", stickerbot.Grid{Cols: 2, Rows: 1})
	require.NoError(t, err)

	ps, err := e.svc.Packs(ctx, alice)
	require.NoError(t, err)
	require.Equal(t, []stickerbot.PackID{m.Pack.ID, second.Pack.ID, first.Pack.ID}, ids(ps))

	_, err = e.svc.MakeCurrent(ctx, alice, m.Pack.ID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound, "a mosaic can't take stickers")

	// Picking a pack cancels a pending /newpack.
	_, err = e.svc.StartNewPack(ctx, alice, "Третий")
	require.NoError(t, err)
	cur, err := e.svc.MakeCurrent(ctx, alice, first.Pack.ID)
	require.NoError(t, err)
	require.True(t, cur.Current)
	got, err := e.svc.AddSticker(ctx, alice, "d", smile)
	require.NoError(t, err)
	require.Equal(t, first.Pack.ID, got.Pack.ID)

	stranger := stickerbot.User{ID: "user-2", TgID: 202}
	_, err = e.svc.DeletePack(ctx, stranger, first.Pack.ID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	_, err = e.svc.DeletePack(ctx, alice, first.Pack.ID)
	require.NoError(t, err)
	require.Nil(t, e.sets.Set(first.Pack.Name))
	// With the current pack gone, the next sticker starts a new one.
	got, err = e.svc.AddSticker(ctx, alice, "e", smile)
	require.NoError(t, err)
	require.True(t, got.NewPack)
}

func TestDeletePackAlreadyGoneInTelegram(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	a, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	require.NoError(t, e.sets.DeleteSet(ctx, a.Pack.Name))
	_, err = e.svc.DeletePack(ctx, alice, a.Pack.ID)
	require.NoError(t, err)
	require.Empty(t, e.repo.Live(alice.ID))
}

func TestStartNewPackBadTitle(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	_, err := e.svc.StartNewPack(context.Background(), alice, "   ")
	require.ErrorIs(t, err, stickerbot.ErrBadTitle)
}

func TestPendingTitleWaitsForPackCreation(t *testing.T) {
	e := defaultEnv()
	ctx := t.Context()
	gate := e.repo.Block("CreatePack")
	defer gate.Release()
	returned := make(chan error, 1)
	go func() {
		_, err := e.svc.AddSticker(ctx, alice, "a", smile)
		returned <- err
	}()
	gate.RequireEntered(t)
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	_, err := e.svc.StartNewPack(waitCtx, alice, "Коты")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Zero(t, e.repo.Count("SetNextTitle"))
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, returned))
	_, err = e.svc.StartNewPack(ctx, alice, "Коты")
	require.NoError(t, err)
	next, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)
	require.Equal(t, "Коты @"+bot, next.Pack.Title)
}

func ids(ps []stickerbot.Pack) []stickerbot.PackID {
	out := make([]stickerbot.PackID, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

func TestDeleteData(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	bob := stickerbot.User{ID: "user-2", TgID: 202}
	a, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	_, err = e.svc.MakeMosaic(ctx, alice, "b", stickerbot.Grid{Cols: 2, Rows: 1})
	require.NoError(t, err)
	_, err = e.svc.AddSticker(ctx, bob, "c", smile)
	require.NoError(t, err)
	_, err = e.svc.CompletePayment(ctx, proPayment(alice, "ch1"))
	require.NoError(t, err)

	require.NoError(t, e.svc.DeleteData(ctx, alice))

	ps, err := e.svc.Packs(ctx, alice)
	require.NoError(t, err)
	require.Empty(t, ps)
	st, err := e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.True(t, st.Until.IsZero(), "Pro is gone")
	require.NotNil(t, e.sets.Set(a.Pack.Name), "the pack stays in Telegram")
	require.Len(t, e.repo.Live(bob.ID), 1, "another user keeps theirs")

	// The payment stays for a refund, without the user: a refund then changes no one's Pro.
	_, err = e.svc.CompletePayment(ctx, proPayment(bob, "ch2"))
	require.NoError(t, err)
	_, err = e.svc.Refund(ctx, "ch1", 0)
	require.NoError(t, err)
	require.Equal(t, []string{"ch1"}, e.pay.Refunded)
	bobSt, err := e.svc.Status(ctx, bob)
	require.NoError(t, err)
	require.False(t, bobSt.Until.IsZero())

	// The bot works for the user again from scratch.
	got, err := e.svc.AddSticker(ctx, alice, "d", smile)
	require.NoError(t, err)
	require.True(t, got.NewPack)
}
