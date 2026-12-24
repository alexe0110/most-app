package stickerbot_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// The request may expire while Telegram renames: the outcome is still read and
// stored.
func TestRenameSurvivesExpiredRequest(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	p := e.namedPack(t, "Коты")
	pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, "Псы")
	require.NoError(t, err)
	gate := e.sets.Block("SetTitle")
	defer gate.Release()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.Rename(ctx, alice, pr.Rename)
		done <- err
	}()
	gate.RequireEntered(t)
	e.sets.Sets[p.Name].Title = pr.Title // Telegram acted, its answer never came

	cancel()

	require.NoError(t, <-done)
	require.Equal(t, []string{pr.Title}, titles(e.repo.Live(alice.ID)))
}

func TestRenameCancelledBeforeTelegram(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	p := e.namedPack(t, "Коты")
	pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, "Псы")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = e.svc.Rename(ctx, alice, pr.Rename)

	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, e.sets.Count("SetTitle"))
	require.Equal(t, []string{p.Title}, titles(e.repo.Live(alice.ID)))
}

func TestParallelRenamesAgree(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	p := e.namedPack(t, "Коты")
	want := make([]stickerbot.Rename, 2)
	for i, typed := range []string{"Псы", "Ежи"} {
		pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, typed)
		require.NoError(t, err)
		want[i] = pr.Rename
	}
	errs := make([]error, len(want))
	parallel(len(want), func(i int) { _, errs[i] = e.svc.Rename(context.Background(), alice, want[i]) })

	require.Equal(t, []error{nil, nil}, errs)
	require.Equal(t, []string{e.sets.Set(p.Name).Title}, titles(e.repo.Live(alice.ID)), "Telegram and the database agree")
}

// Whichever of the two runs second sees what the first did: a save never renames
// a deleted pack, and undoes neither a new current pack nor an added sticker.
func TestRenameAlongsideAnotherChange(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		other func(e *env, p stickerbot.Pack) error
		check func(t *testing.T, e *env, p stickerbot.Pack)
	}{
		{
			name: "delete",
			other: func(e *env, p stickerbot.Pack) error {
				_, err := e.svc.DeletePack(context.Background(), alice, p.ID)
				return err
			},
			check: func(t *testing.T, e *env, p stickerbot.Pack) {
				require.Nil(t, e.sets.Set(p.Name))
				require.NotContains(t, titles(e.repo.Live(alice.ID)), "Псы"+attribution)
			},
		},
		{
			name: "make current",
			other: func(e *env, p stickerbot.Pack) error {
				_, err := e.svc.MakeCurrent(context.Background(), alice, p.ID)
				return err
			},
			check: func(t *testing.T, e *env, p stickerbot.Pack) {
				got := e.current(t)
				require.Equal(t, p.ID, got.ID)
				require.Equal(t, "Псы"+attribution, got.Title)
			},
		},
		{
			name: "add a sticker",
			other: func(e *env, _ stickerbot.Pack) error {
				_, err := e.svc.AddSticker(context.Background(), alice, pic("b"), smile)
				return err
			},
			check: func(t *testing.T, e *env, _ stickerbot.Pack) {
				got := e.repo.Live(alice.ID)
				require.Equal(t, []string{"Псы" + attribution}, titles(got))
				require.Equal(t, 2, got[0].Count)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			p := e.namedPack(t, "Коты")
			pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, p.Title, "Псы")
			require.NoError(t, err)
			gate := e.sets.Block("SetTitle")
			defer gate.Release()
			renamed, changed := make(chan error, 1), make(chan error, 1)
			go func() {
				_, err := e.svc.Rename(context.Background(), alice, pr.Rename)
				renamed <- err
			}()
			gate.RequireEntered(t)
			go func() { changed <- tt.other(e, p) }()
			gate.Release()

			require.NoError(t, stickerbottest.RequireReturn(t, renamed))
			require.NoError(t, stickerbottest.RequireReturn(t, changed))
			tt.check(t, e, p)
		})
	}
}

// The user's dialogue waits for the read, so a Telegram that hangs is soon given
// up on and the known title is used.
func TestRenameDoesNotWaitForTheTitle(t *testing.T) {
	t.Parallel()
	const bound = 5 * time.Second
	synctest.Test(t, func(t *testing.T) {
		e := defaultEnv()
		p := e.namedPack(t, "Коты")
		gate := e.sets.Block("Get")
		defer gate.Release()

		start := time.Now()
		got, err := e.svc.StartRename(t.Context(), alice, p.ID)
		require.NoError(t, err)
		require.Equal(t, p.Title, got.Title)
		require.LessOrEqual(t, time.Since(start), bound)

		start = time.Now()
		pr, err := e.svc.PreviewRename(t.Context(), alice, p.ID, got.Title, "Коты")
		require.NoError(t, err, "unread, the rename is offered")
		require.Equal(t, p.Title, pr.Old)
		require.LessOrEqual(t, time.Since(start), bound)
	})
}
