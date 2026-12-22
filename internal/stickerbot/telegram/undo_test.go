package telegram_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

const undoIt = "↩️ Отменить добавление"

// add sends a photo with an emoji and returns the message with the new sticker.
func (e *env) add(fileID, emoji string) call {
	e.t.Helper()
	before := len(e.api.all("sendSticker"))
	e.photo(fileID, emoji)
	require.Len(e.t, e.api.all("sendSticker"), before+1, "the sticker is shown back")
	return e.api.last(e.t, "sendSticker")
}

func TestUndo_removesItsOwnStickerNotTheLast(t *testing.T) {
	e := defaultEnv(t)
	e.sets.RenewFileIDs = true // a file id from the time of adding is of no use
	first := e.add("a", "😎")
	second := e.add("b", "🔥")

	e.pressOnSticker(e.api.msgID, first.named(t, undoIt))

	require.Contains(t, e.api.lastText(t).form["text"], "Удалил стикер из пака «Мои стикеры»")
	require.Equal(t, [][]string{{"🔥"}}, e.emoji())
	e.pressOnSticker(e.api.msgID, first.named(t, undoIt))
	require.Contains(t, e.lastToast(), "недоступно", "undone once")
	require.Equal(t, 1, e.sets.Count("DeleteSticker"))

	e.pressOnSticker(e.api.msgID, second.named(t, undoIt))
	require.Contains(t, e.api.lastText(t).form["text"], "пака «Мои стикеры» больше нет")
	require.Empty(t, e.repo.Live(userID))
	require.Empty(t, e.sets.Names())
}

func TestUndo_notOfferedWhenTheStickerIsNotCertain(t *testing.T) {
	tests := []struct {
		name  string
		setup func(e *env, p stickerbot.Pack)
	}{
		{"the same picture is in the pack", func(e *env, p stickerbot.Pack) {
			e.sets.NextUnique = e.sets.Set(p.Name).Stickers[0].UniqueID
		}},
		{"the set was not read", func(e *env, _ stickerbot.Pack) { e.sets.Fail("Get", context.DeadlineExceeded) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.add("a", "😎")
			p := e.repo.Live(userID)[0]
			tt.setup(e, p)

			e.photo("b", "🔥")

			shown := e.api.lastText(t)
			require.Contains(t, shown.form["text"], "Добавил в пак «Мои стикеры» (2 из 120)")
			require.Equal(t, []string{p.Link()}, shown.data(t))
			require.Len(t, e.api.all("sendSticker"), 1, "only the first one")
			require.Equal(t, []int{2}, e.sets.Sizes())
		})
	}
}

func TestUndo_checksTheSetFirst(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(e *env, name string)
		want    string
		labels  []string
		deletes int // DeleteSticker calls
		left    []int
	}{
		{
			name: "removed in @Stickers since", want: "Этого стикера уже нет в паке", left: []int{1},
			setup: func(e *env, name string) {
				set := e.sets.Sets[name]
				set.Stickers, set.Emoji = set.Stickers[:1], set.Emoji[:1]
			},
		},
		{
			name: "a copy was added since", want: "В паке несколько таких стикеров", labels: []string{"📦 Открыть пак"}, left: []int{3},
			setup: func(e *env, name string) {
				e.sets.NextUnique = e.sets.Set(name).Stickers[1].UniqueID
				e.sets.Fill(name, 1)
			},
		},
		{
			name: "set gone", want: "Не нашёл этот пак",
			setup: func(e *env, name string) { delete(e.sets.Sets, name) },
		},
		{
			name: "set cannot be read", want: "Что-то пошло не так", labels: []string{undoIt}, left: []int{2},
			setup: func(e *env, _ string) { e.sets.Fail("Get", context.DeadlineExceeded) },
		},
		{
			name: "answer lost, the sticker is gone", want: "Удалил стикер", labels: []string{"📦 Открыть пак"}, deletes: 1, left: []int{1},
			setup: func(e *env, _ string) { e.sets.Lose("DeleteSticker", context.DeadlineExceeded) },
		},
		{
			name: "no answer, the sticker is there", want: "Что-то пошло не так", labels: []string{undoIt}, deletes: 1, left: []int{2},
			setup: func(e *env, _ string) { e.sets.Fail("DeleteSticker", context.DeadlineExceeded) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.add("a", "😎")
			undo := e.add("b", "🔥").named(t, undoIt)
			tt.setup(e, e.repo.Live(userID)[0].Name)

			e.pressOnSticker(e.api.msgID, undo)

			shown := e.api.lastText(t)
			require.Contains(t, shown.form["text"], tt.want)
			require.Equal(t, tt.labels, shown.labels(t))
			require.Equal(t, tt.deletes, e.sets.Count("DeleteSticker"))
			require.Equal(t, tt.left, e.sets.Sizes())
			if len(tt.labels) == 0 || tt.labels[0] != undoIt {
				return
			}
			e.sets.Fail("Get", nil)
			e.sets.Fail("DeleteSticker", nil)
			e.press(shown.named(t, undoIt))
			require.Contains(t, e.api.lastText(t).form["text"], "Удалил стикер")
			require.Equal(t, [][]string{{"😎"}}, e.emoji())
		})
	}
}

func TestUndo_isTheOwnersAndForgottenOnRestart(t *testing.T) {
	e := defaultEnv(t)
	undo := e.add("a", "😎").named(t, undoIt)
	e.send(strangerPress(undo))
	require.Contains(t, e.lastToast(), "недоступно")
	e.resetDialogs()
	e.press(undo)
	require.Contains(t, e.lastToast(), "недоступно")
	require.Zero(t, e.sets.Count("DeleteSticker"))
	require.Equal(t, []int{1}, e.sets.Sizes())
}
