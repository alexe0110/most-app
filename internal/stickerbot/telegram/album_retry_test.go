package telegram_test

import (
	"errors"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// screen is a message as the user sees it after all the calls about it.
type screen struct {
	text string
	data []string // of its buttons
}

// chat is what the user's chat shows, oldest message first. Ids are those the
// fake Bot API gave the messages: the number of the call that sent them.
func (e *env) chat() []screen {
	e.t.Helper()
	var ids []string
	byID := map[string]screen{}
	for _, c := range e.api.shown() {
		id := c.form["message_id"]
		s := byID[id]
		switch c.method {
		case "sendMessage":
			ids = append(ids, id)
			s.text = c.form["text"]
		case "editMessageText":
			s.text = c.form["text"]
		}
		s.data = c.data(e.t)
		byID[id] = s
	}
	out := make([]screen, len(ids))
	for i, id := range ids {
		out[i] = byID[id]
	}
	return out
}

// shown are the calls Telegram accepted that send or change a text message; a
// sent one has the id it got.
func (a *api) shown() []call {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []call
	for i, c := range a.calls {
		switch {
		case c.failed || c.held:
			continue
		case c.method == "sendMessage":
			c.form = maps.Clone(c.form)
			c.form["message_id"] = strconv.Itoa(i + 1)
		case c.method != "editMessageText" && c.method != "editMessageReplyMarkup":
			continue
		}
		out = append(out, c)
	}
	return out
}

func (s screen) button(t *testing.T, prefix string) string {
	t.Helper()
	for _, d := range s.data {
		if strings.HasPrefix(d, prefix) {
			return d
		}
	}
	require.Failf(t, "no button", "prefix %q in %v", prefix, s.data)
	return ""
}

// Each retry reports below the results before it, which lose their button and
// nothing else, and its numbers are about what it tried.
func TestAlbumRetryKeepsTheResults(t *testing.T) {
	e := newAlbumEnv(t)
	boom := func() error { return errors.New("boom") }
	e.conv.On("f2", func() error { return stickerbot.ErrUnsupportedImage })
	e.conv.On("f3", boom)
	e.conv.On("f5", boom)
	e.tap(e.ready(5))
	link := "https://t.me/addstickers/" + e.repo.Live(userID)[0].Name
	first := e.chat()[0]
	require.Equal(t, "Добавил 2 из 5 в пак «Мои стикеры».\nПак «Мои стикеры» новый: открой его и добавь себе.\n\n"+
		"• Не смог прочитать: 1. Нужны JPG, PNG или WEBP.\n• Не добавил из-за сбоя: 2.\n\n«Повторить» попробует ещё раз: 2\u00a0картинки.", first.text)

	e.tap(first.button(t, "st:ar:")) // fails for both
	chat := e.chat()
	require.Len(t, chat, 2)
	require.Equal(t, screen{first.text, []string{link}}, chat[0])
	second := chat[1]
	require.Equal(t, "Оставшиеся картинки: 2.\n\nНа этот раз не добавил ни одной.\n\n"+
		"• Не добавил из-за сбоя: 2.\n\n«Повторить» попробует ещё раз: 2\u00a0картинки.", second.text)

	e.conv.On("f3", nil)
	e.tap(second.button(t, "st:ar:"))
	third := e.chat()[2]
	require.Contains(t, third.text, "Оставшиеся картинки: 2.\n\nДобавил 1 из 2 в пак «Мои стикеры».")

	e.conv.On("f5", nil)
	e.tap(third.button(t, "st:ar:"))
	chat = e.chat()
	require.Len(t, chat, 4)
	require.Equal(t, []screen{
		{first.text, []string{link}}, {second.text, nil}, {third.text, []string{link}},
		{"Оставшиеся картинки: 1.\n\n✅ Добавил 1\u00a0стикер в пак «Мои стикеры».", []string{link}},
	}, chat)
}

// The only word about an image without a clear answer outlives the retry.
func TestAlbumRetryKeepsTheUncertainOne(t *testing.T) {
	e := newAlbumEnv(t)
	emoji := e.ready(4)
	e.conv.On("f2", func() error { e.sets.Fail("Add", errors.New("timeout")); return nil })
	e.tap(emoji)
	first := e.chat()[0]
	require.Contains(t, first.text, "она могла добавиться")

	e.sets.Fail("Add", nil)
	e.tap(first.button(t, "st:ar:"))
	chat := e.chat()
	require.Len(t, chat, 2)
	require.Equal(t, first.text, chat[0].text)
	require.Contains(t, chat[1].text, "Оставшиеся картинки: 2.\n\n✅ Добавил 2\u00a0стикера")
}

// The question about another emoji has the result above it in the same message,
// so the batch it starts goes below too.
func TestAlbumOtherEmojiKeepsTheResult(t *testing.T) {
	e := newAlbumEnv(t)
	emoji := e.ready(3)
	e.conv.On("f2", func() error { e.sets.Fail("Add", stickerbot.ErrBadEmoji); return nil })
	e.tap(emoji)
	ask := e.chat()[0]
	require.Contains(t, ask.text, "Добавил 1 из 3")

	e.conv.On("f2", nil)
	e.sets.Fail("Add", nil)
	e.tap(ask.button(t, "st:ae:"))
	chat := e.chat()
	require.Len(t, chat, 2)
	require.Equal(t, screen{ask.text, []string{ask.button(t, "https://")}}, chat[0])
	require.Contains(t, chat[1].text, "Оставшиеся картинки: 2.\n\n✅ Добавил 2\u00a0стикера")
}

// The result went to a new message, since the status is gone: the retry takes
// the button off that one.
func TestAlbumRetryAfterTheStatusWasDeleted(t *testing.T) {
	e := newAlbumEnv(t)
	emoji := e.ready(2)
	e.conv.On("f1", func() error { return errors.New("boom") })
	e.conv.On("f2", func() error { return errors.New("boom") })
	gone := answer{code: http.StatusBadRequest, desc: "Bad Request: message to edit not found"}
	e.api.script("editMessageText", gone, gone, gone)
	e.tap(emoji)
	chat := e.chat()
	res := chat[len(chat)-1]
	require.Contains(t, res.text, "Не добавил ни одной картинки.")

	e.tap(res.button(t, "st:ar:"))
	require.Equal(t, screen{res.text, nil}, e.chat()[len(chat)-1])
}

// A batch that panicked leaves no buttons that seem to work, and does not hold
// up the next album.
func TestAlbumBatchPanics(t *testing.T) {
	e := newAlbumEnv(t)
	emoji := e.ready(3)
	e.conv.On("f2", func() error { panic("decoder") })
	require.Panics(t, func() { e.tap(emoji) })

	stop := e.api.all("editMessageText")[0].button(t, "st:as:")
	e.tap(stop)
	require.Contains(t, e.lastToast(), "недоступно")

	sent := len(e.chat())
	e.arrive("h", photoPart(11, "🔥"), photoPart(12, ""))
	e.timer.fire()
	for _, c := range e.api.all("sendMessage") {
		require.NotContains(t, c.form["text"], "Сначала закончу другой альбом")
	}
	require.Len(t, e.chat(), sent+1)
	require.Equal(t, []int{3}, e.sets.Sizes(), "one before the panic, two of the next album")
}
