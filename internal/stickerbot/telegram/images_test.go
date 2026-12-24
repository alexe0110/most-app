package telegram_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestCaptionEmojiRetryKeepsEmoji(t *testing.T) {
	e := defaultEnv(t)
	e.sets.Fail("Create", errRejected)
	e.photo("ph1", "😎🔥")
	failed := e.api.last(t, "editMessageText")
	retry := failed.button(t, "st:re:")
	e.sets.Fail("Create", nil)
	e.press(retry)
	p := e.repo.Live(userID)[0]
	require.Equal(t, [][]string{{"😎", "🔥"}}, e.sets.Set(p.Name).Emoji)
	e.press(retry)
	require.Contains(t, e.lastToast(), "недоступно")
	require.Len(t, e.sets.Set(p.Name).Stickers, 1)
}

func TestSecondPhotoWinsOverLateFailure(t *testing.T) {
	conv := recordingConverter{FakeConverter: stickerbottest.FakeConverter{W: 800, H: 600}, files: make(chan string, 4)}
	e := newEnv(t, conv)
	e.photo("ph1", "")
	e.press(e.api.last(t, "sendMessage").button(t, "st:e:"))
	first := e.api.lastText(t).named(t, addIt)
	gate := e.sets.Block("Upload")
	defer gate.Release()
	returned := make(chan error, 1)
	go func() {
		e.press(first)
		returned <- nil
	}()
	gate.RequireEntered(t)
	e.photo("ph2", "")
	e.sets.Fail("Upload", errRejected)
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, returned))
	failed := e.api.last(t, "editMessageCaption")
	require.Contains(t, failed.form["text"], "Что-то пошло не так")
	require.Empty(t, failed.data(t), "old failure cannot restore its buttons")
	e.sets.Fail("Upload", nil)
	e.text("🔥")
	e.confirm()
	p := e.repo.Live(userID)[0]
	require.Equal(t, [][]string{{"🔥"}}, e.sets.Set(p.Name).Emoji)
	for _, want := range []string{"ph1", "ph1", "ph2", "ph2"} { // the preview and the sticker
		require.Equal(t, want, <-conv.files)
	}
}

type recordingConverter struct {
	stickerbottest.FakeConverter
	files chan string
}

func (c recordingConverter) Sticker(ctx context.Context, data []byte, style stickerbot.Style) ([]byte, error) {
	c.files <- string(data)
	return c.FakeConverter.Sticker(ctx, data, style)
}
