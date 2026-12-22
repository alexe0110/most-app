package telegram_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Each undo takes back its own sticker, whichever is pressed first.
func TestUndo_twoAdditions(t *testing.T) {
	tests := []struct {
		name  string
		order []int // of the additions to undo
		left  [][]string
	}{
		{"older first", []int{0}, [][]string{{"🔥"}}},
		{"newer first", []int{1}, [][]string{{"😎"}}},
		{"both, newer first", []int{1, 0}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			undo := []string{e.add("a", "😎").named(t, undoIt), e.add("b", "🔥").named(t, undoIt)}

			for _, i := range tt.order {
				e.pressOnSticker(e.api.msgID, undo[i])
			}

			require.Equal(t, len(tt.order), e.sets.Count("DeleteSticker"))
			if tt.left == nil {
				require.Empty(t, e.sets.Names())
				require.Empty(t, e.repo.Live(userID))
				return
			}
			require.Equal(t, tt.left, e.emoji())
		})
	}
}

func TestUndo_simultaneousTaps(t *testing.T) {
	tests := []struct {
		name    string
		buttons []int // additions whose undo is pressed at once
		deletes int
		left    [][]string
	}{
		{"one button twice", []int{1, 1}, 1, [][]string{{"🙂"}, {"😎"}}},
		{"two buttons", []int{0, 1}, 2, [][]string{{"🙂"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.add("kept", "🙂")
			undo := []string{e.add("a", "😎").named(t, undoIt), e.add("b", "🔥").named(t, undoIt)}
			start := make(chan struct{})
			var wg sync.WaitGroup
			for _, i := range tt.buttons {
				wg.Go(func() {
					<-start
					e.pressOnSticker(60, undo[i])
				})
			}
			close(start)
			wg.Wait()

			require.Equal(t, tt.deletes, e.sets.Count("DeleteSticker"))
			require.Equal(t, tt.left, e.emoji())
			require.Equal(t, len(tt.left), e.repo.Live(userID)[0].Count)
		})
	}
}

// One undo reads the set, deletes and reads the count back, no more.
func TestUndo_telegramCalls(t *testing.T) {
	e := defaultEnv(t)
	e.add("a", "😎")
	before := len(e.sets.Calls())
	undo := e.add("b", "🔥").named(t, undoIt)
	require.Equal(t, []string{"Upload", "Get", "Add", "Get"}, e.sets.Calls()[before:])
	before = len(e.sets.Calls())

	e.pressOnSticker(e.api.msgID, undo)

	require.Equal(t, []string{"Get", "DeleteSticker", "Get"}, e.sets.Calls()[before:])
}

func TestUndo_afterThePackChanged(t *testing.T) {
	t.Run("renamed", func(t *testing.T) {
		e := defaultEnv(t)
		e.add("a", "😎")
		undo := e.add("b", "🔥").named(t, undoIt)
		p := e.repo.Live(userID)[0]
		e.press("st:rn:" + string(p.ID) + ":s1")
		e.text("Псы")
		e.press(e.api.lastText(t).named(t, "Сохранить"))
		require.Contains(t, e.api.lastText(t).form["text"], "Теперь пак называется «Псы")

		e.pressOnSticker(e.api.msgID, undo)

		require.Contains(t, e.api.lastText(t).form["text"], "Удалил стикер из пака «Псы»")
		require.Equal(t, [][]string{{"😎"}}, e.emoji())
	})
	t.Run("removed in the bot", func(t *testing.T) {
		e := defaultEnv(t)
		undo := e.add("a", "😎").named(t, undoIt)
		e.press("st:rmy:" + string(e.repo.Live(userID)[0].ID) + ":s1")
		require.Empty(t, e.repo.Live(userID))

		e.pressOnSticker(e.api.msgID, undo)

		require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
		require.Zero(t, e.sets.Count("DeleteSticker"))
	})
	t.Run("full, the next pack started", func(t *testing.T) {
		e := defaultEnv(t)
		first := e.add("a", "😎").named(t, undoIt)
		old := e.repo.Live(userID)[0]
		e.sets.Fill(old.Name, stickerbot.MaxPackStickers-1)
		second := e.add("b", "🔥").named(t, undoIt)
		require.Len(t, e.sets.Names(), 2)

		e.pressOnSticker(e.api.msgID, first)
		require.Equal(t, stickerbot.MaxPackStickers-1, len(e.sets.Set(old.Name).Stickers))
		e.pressOnSticker(e.api.msgID, second)

		require.Equal(t, []string{old.Name}, e.sets.Names(), "the emptied pack is gone")
		require.Len(t, e.repo.Live(userID), 1)
	})
}

// Telegram added the sticker but its answer was lost: the reads tell which one
// it is, so it can be undone.
func TestUndo_afterASettledAdd(t *testing.T) {
	e := defaultEnv(t)
	e.add("a", "😎")
	e.sets.Lose("Add", context.DeadlineExceeded)
	undo := e.add("b", "🔥").named(t, undoIt)
	e.sets.Lose("Add", nil)

	e.pressOnSticker(e.api.msgID, undo)

	require.Equal(t, [][]string{{"😎"}}, e.emoji())
}

// The update expires once Telegram has the sticker: it is counted, shown and
// can be undone all the same.
func TestUndo_afterTheUpdateExpired(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("answer lost %t", lost), func(t *testing.T) {
			e := defaultEnv(t)
			e.add("a", "😎")
			press := e.previewOf("b", "🔥").named(t, addIt)
			if lost {
				e.sets.Lose("Add", context.Canceled)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			adding := e.sets.Block("Add")
			returned := make(chan error, 1)
			go func() {
				e.sendCtx(ctx, pressUpdate(press))
				returned <- nil
			}()
			adding.RequireEntered(t)
			reading := e.sets.Block("Get")
			adding.Release()
			reading.RequireEntered(t)
			cancel()
			reading.Release()
			require.NoError(t, awaitReturn(t, returned))

			require.Equal(t, 2, e.repo.Live(userID)[0].Count)
			require.Len(t, e.api.all("sendSticker"), 2)
			e.pressOnSticker(e.api.msgID, e.api.last(t, "sendSticker").named(t, undoIt))
			require.Equal(t, [][]string{{"😎"}}, e.emoji())
		})
	}
}

// A copied sticker skips the preview and can be undone like any other.
func TestUndo_ofACopiedSticker(t *testing.T) {
	e := defaultEnv(t)
	e.sticker(models.Sticker{FileID: "foreign", Emoji: "🐱", SetName: "someone_else"})
	e.press(e.api.last(t, "sendMessage").button(t, "st:cp:"))
	require.Empty(t, e.api.all("sendPhoto"))

	e.pressOnSticker(e.api.msgID, e.api.last(t, "sendSticker").named(t, undoIt))

	require.Empty(t, e.sets.Names())
}

// The sticker message could not be sent: the pack is as confirmed, and nothing
// else is shown.
func TestUndo_stickerNotShownBack(t *testing.T) {
	e := defaultEnv(t)
	e.api.script("sendSticker", serverError())

	e.photo("a", "😎")

	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
	require.Equal(t, []int{1}, e.sets.Sizes())
}
