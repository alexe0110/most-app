package telegram_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestRename_tapsAtOnce(t *testing.T) {
	e := defaultEnv(t)
	save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
	done := make(chan error, 2)
	for range 2 {
		go func() {
			e.press(save)
			done <- nil
		}()
	}
	for range 2 {
		require.NoError(t, stickerbottest.RequireReturn(t, done))
	}
	require.Equal(t, 1, e.sets.Count("SetTitle"))
}

// A rename that fails after the user deleted their data does not come back.
func TestRename_failsAfterDataDeleted(t *testing.T) {
	e := defaultEnv(t)
	save := e.previewed(e.ownPack(), "Псы").named(t, "Сохранить")
	gate := e.sets.Block("SetTitle")
	defer gate.Release()
	e.sets.Fail("SetTitle", stickerbot.ErrRejected)
	returned := make(chan error, 2)
	press := func(data string) {
		e.press(data)
		returned <- nil
	}
	go press(save)
	gate.RequireEntered(t)
	go press("st:wy") // waits for the rename in flight
	gate.Release()
	for range 2 {
		require.NoError(t, stickerbottest.RequireReturn(t, returned))
	}

	e.press(save)

	require.Contains(t, e.lastToast(), "недоступно")
	require.Equal(t, 1, e.sets.Count("SetTitle"))
}

// seenCtx tells when a handler looks up its user, which the preview of a
// rename does while it holds the user's dialogue lock.
type seenCtx struct {
	context.Context
	once *sync.Once
	seen chan error
}

func (c seenCtx) Value(key any) any {
	v := c.Context.Value(key)
	if v == string(userID) {
		c.once.Do(func() { c.seen <- nil })
	}
	return v
}

// Pro changes the title while the user is already previewing another: the save
// in flight neither renames nor replaces the newer preview.
func TestRename_proChangedAndNewerPreview(t *testing.T) {
	e := defaultEnv(t)
	card := e.ownPack()
	save := e.previewed(card, "Псы").named(t, "Сохранить")
	e.startRename(card)
	e.paid("ch-1")
	gate := e.repo.Block("Settings")
	defer gate.Release()
	returned := make(chan error, 2)
	go func() {
		e.press(save)
		returned <- nil
	}()
	gate.RequireEntered(t)
	ctx := seenCtx{tg.ContextWithUserID(t.Context(), string(userID)), &sync.Once{}, make(chan error, 1)}
	go func() {
		e.b.ProcessUpdate(ctx, textUpdate(userTg, "Ежи"))
		returned <- nil
	}()
	require.NoError(t, stickerbottest.RequireReturn(t, ctx.seen))

	gate.Release()

	for range 2 {
		require.NoError(t, stickerbottest.RequireReturn(t, returned))
	}
	stale := e.api.last(t, "editMessageText")
	require.Contains(t, stale.form["text"], "Название не сохранил")
	require.Len(t, stale.data(t), 1)
	require.NotEmpty(t, stale.named(t, "⬅️ К паку"))
	require.Zero(t, e.sets.Count("SetTitle"))
	newer := e.api.last(t, "sendMessage")
	require.Contains(t, newer.form["text"], "Пак будет называться «Ежи».")
	e.press(newer.named(t, "Сохранить"))
	require.Equal(t, "Ежи", e.repo.Live(userID)[0].Title)
}
