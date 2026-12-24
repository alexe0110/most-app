package stickerbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestDeleteSticker(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	a, err := e.svc.AddSticker(ctx, alice, pic("a"), smile)
	require.NoError(t, err)
	b, err := e.svc.AddSticker(ctx, alice, pic("b"), smile)
	require.NoError(t, err)

	stranger := stickerbot.User{ID: "user-2", TgID: 202}
	_, err = e.svc.DeleteSticker(ctx, stranger, a.Pack.Name, a.Sticker.UniqueID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	p, err := e.svc.DeleteSticker(ctx, alice, a.Pack.Name, b.Sticker.UniqueID)
	require.NoError(t, err)
	require.Equal(t, 1, p.Count)

	_, err = e.svc.DeleteSticker(ctx, alice, a.Pack.Name, b.Sticker.UniqueID)
	require.ErrorIs(t, err, stickerbot.ErrStickerGone)

	p, err = e.svc.DeleteSticker(ctx, alice, a.Pack.Name, a.Sticker.UniqueID)
	require.NoError(t, err)
	require.Zero(t, p.Count)
	require.Empty(t, e.repo.Live(alice.ID), "an emptied set is gone in Telegram")
}

func TestDeleteStickerSettlesTelegram(t *testing.T) {
	t.Parallel()
	down := errors.New("telegram is down")
	tests := []struct {
		name  string
		setup func(e *env, b stickerbot.Added)
		undo  bool // by UndoAdd instead of DeleteSticker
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
		{
			name: "file ids changed since", setup: func(e *env, _ stickerbot.Added) { e.sets.RenewFileIDs = true },
			count: 1, after: outcome{sets: []int{1}, live: []int{1}},
		},
		{
			name:  "answer lost: the set does not have it any more",
			setup: func(e *env, _ stickerbot.Added) { e.sets.Lose("DeleteSticker", context.DeadlineExceeded) },
			count: 1, after: outcome{sets: []int{1}, live: []int{1}, calls: map[string]int{"DeleteSticker": 1}},
		},
		{
			name:  "no answer and the set still has it",
			setup: func(e *env, _ stickerbot.Added) { e.sets.Fail("DeleteSticker", context.DeadlineExceeded) },
			want:  context.DeadlineExceeded, after: outcome{sets: []int{2}, live: []int{2}, calls: map[string]int{"DeleteSticker": 1}},
		},
		{
			name: "refused: nothing to settle", setup: func(e *env, _ stickerbot.Added) { e.sets.Fail("DeleteSticker", stickerbot.ErrRejected) },
			want: stickerbot.ErrRejected, after: outcome{sets: []int{2}, live: []int{2}, calls: map[string]int{"DeleteSticker": 1}},
		},
		{
			name: "set cannot be read", setup: func(e *env, _ stickerbot.Added) { e.sets.Fail("Get", down) },
			want: down, after: outcome{sets: []int{2}, live: []int{2}, calls: map[string]int{"DeleteSticker": 0}},
		},
		{
			name: "a copy was added since: one of them is deleted", setup: copyOf,
			count: 2, after: outcome{sets: []int{2}, live: []int{2}},
		},
		{
			name: "a copy was added since and the answer is lost",
			setup: func(e *env, b stickerbot.Added) {
				copyOf(e, b)
				e.sets.Lose("DeleteSticker", context.DeadlineExceeded)
			},
			count: 2, after: outcome{sets: []int{2}, live: []int{2}, calls: map[string]int{"DeleteSticker": 1}},
		},
		{
			name: "a copy was added since and no answer: a repeat could take both",
			setup: func(e *env, b stickerbot.Added) {
				copyOf(e, b)
				e.sets.Fail("DeleteSticker", context.DeadlineExceeded)
			},
			want: stickerbot.ErrDeleteUnconfirmed, after: outcome{sets: []int{3}, live: []int{2}, calls: map[string]int{"DeleteSticker": 1}},
		},
		{
			name: "a copy was added since and refused: nothing to settle",
			setup: func(e *env, b stickerbot.Added) {
				copyOf(e, b)
				e.sets.Fail("DeleteSticker", stickerbot.ErrRejected)
			},
			want: stickerbot.ErrRejected, after: outcome{sets: []int{3}, live: []int{2}, calls: map[string]int{"DeleteSticker": 1}},
		},
		{
			name: "undo", undo: true, setup: func(*env, stickerbot.Added) {},
			count: 1, after: outcome{sets: []int{1}, live: []int{1}},
		},
		{
			name: "undo with a copy added since: which one is not known", undo: true, setup: copyOf,
			want: stickerbot.ErrStickerCopies, after: outcome{sets: []int{3}, live: []int{2}, calls: map[string]int{"DeleteSticker": 0}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			ctx := context.Background()
			e.addStickers(t, 1)
			b, err := e.svc.AddSticker(ctx, alice, pic("b"), smile)
			require.NoError(t, err)
			tt.setup(e, b)

			remove := e.svc.DeleteSticker
			if tt.undo {
				remove = e.svc.UndoAdd
			}
			p, err := remove(ctx, alice, b.Pack.Name, b.Sticker.UniqueID)

			require.ErrorIs(t, err, tt.want)
			require.Equal(t, tt.count, p.Count)
			requireOutcome(t, e, tt.after)
		})
	}
}

// copyOf adds b's picture to its set again, past the bot.
func copyOf(e *env, b stickerbot.Added) {
	e.sets.NextUnique = b.Sticker.UniqueID
	e.sets.Fill(b.Pack.Name, 1)
}

// Telegram deleted the pack's only sticker, the answer was lost and the request
// expires while the set is read back: the pack is forgotten all the same.
func TestDeleteLastStickerSettlesAnExpiredRequest(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	a, err := e.svc.AddSticker(t.Context(), alice, pic("a"), smile)
	require.NoError(t, err)
	e.sets.Lose("DeleteSticker", context.Canceled)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deleting := e.sets.Block("DeleteSticker")
	var p stickerbot.Pack
	errs := make(chan error, 1)
	go func() {
		var err error
		p, err = e.svc.UndoAdd(ctx, alice, a.Pack.Name, a.Sticker.UniqueID)
		errs <- err
	}()
	deleting.RequireEntered(t)
	reading := e.sets.Block("Get")
	deleting.Release()
	reading.RequireEntered(t)
	cancel()
	reading.Release()

	require.NoError(t, stickerbottest.RequireReturn(t, errs))
	require.Zero(t, p.Count)
	requireOutcome(t, e, outcome{calls: map[string]int{"DeleteSticker": 1}})
}
