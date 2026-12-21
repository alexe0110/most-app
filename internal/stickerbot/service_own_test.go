package stickerbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func TestDeleteSticker(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	a, err := e.svc.AddSticker(ctx, alice, "a", smile)
	require.NoError(t, err)
	b, err := e.svc.AddSticker(ctx, alice, "b", smile)
	require.NoError(t, err)

	stranger := stickerbot.User{ID: "user-2", TgID: 202}
	_, err = e.svc.DeleteSticker(ctx, stranger, a.Pack.Name, a.StickerFileID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	p, err := e.svc.DeleteSticker(ctx, alice, a.Pack.Name, b.StickerFileID)
	require.NoError(t, err)
	require.Equal(t, 1, p.Count)

	_, err = e.svc.DeleteSticker(ctx, alice, a.Pack.Name, b.StickerFileID)
	require.ErrorIs(t, err, stickerbot.ErrStickerGone)

	p, err = e.svc.DeleteSticker(ctx, alice, a.Pack.Name, a.StickerFileID)
	require.NoError(t, err)
	require.Zero(t, p.Count)
	require.Empty(t, e.repo.Live(alice.ID), "an emptied set is gone in Telegram")
}

func TestDeleteStickerSettlesTelegram(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(e *env, b stickerbot.Added)
		want  error
		count int     // the pack's count the user is told
		after outcome // of a pack of 2 whose second sticker is deleted
	}{
		{
			name: "deleted", setup: func(*env, stickerbot.Added) {},
			count: 1, after: outcome{sets: []int{1}, live: []int{1}},
		},
		{
			name:  "count not stored after telegram deleted",
			setup: func(e *env, _ stickerbot.Added) { e.repo.Fail("SetPackCount", errors.New("db down")) },
			count: 1, after: outcome{sets: []int{1}, live: []int{2}},
		},
		{
			name: "sticker already gone from the set",
			setup: func(e *env, b stickerbot.Added) {
				set := e.sets.Sets[b.Pack.Name]
				set.Stickers, set.Emoji = set.Stickers[:1], set.Emoji[:1] // deleted in @Stickers
			},
			want: stickerbot.ErrStickerGone, after: outcome{sets: []int{1}, live: []int{2}},
		},
		{
			name:  "set deleted in @Stickers: the pack is forgotten",
			setup: func(e *env, b stickerbot.Added) { delete(e.sets.Sets, b.Pack.Name) },
			want:  stickerbot.ErrSetGone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			ctx := context.Background()
			e.addStickers(t, 1)
			b, err := e.svc.AddSticker(ctx, alice, "b", smile)
			require.NoError(t, err)
			tt.setup(e, b)

			p, err := e.svc.DeleteSticker(ctx, alice, b.Pack.Name, b.StickerFileID)

			require.ErrorIs(t, err, tt.want)
			require.Equal(t, tt.count, p.Count)
			requireOutcome(t, e, tt.after)
		})
	}
}
