package telegram_test

import (
	"errors"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestPhotoAsksEmojiThenAdds(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")

	ask := e.api.last(t, "sendMessage")
	require.Contains(t, ask.form["text"], "Какой эмодзи")
	btn := ask.button(t, "st:e:")
	require.Contains(t, ask.data(t), "st:m:"+btn[len("st:e:"):len("st:e:")+16], "mosaic offered")

	e.press(btn)

	packs := e.repo.Live(userID)
	require.Len(t, packs, 1)
	require.Equal(t, "Мои стикеры @most_stickers_bot", packs[0].Title)
	set := e.sets.Set(packs[0].Name)
	require.Equal(t, [][]string{{"😀"}}, set.Emoji)
	done := e.api.last(t, "editMessageText")
	require.Contains(t, done.form["text"], "Создал пак «Мои стикеры»", "user sees the short title")
	require.Contains(t, done.data(t), packs[0].Link())

	st := e.api.last(t, "sendSticker")
	require.Equal(t, set.Stickers[0].FileID, st.form["sticker"])
	require.Len(t, st.data(t), 1, "delete button under the new sticker")

	// A second tap on the same button acts once.
	e.press(btn)
	require.Contains(t, e.lastToast(), "устарела")
	require.Len(t, e.sets.Set(packs[0].Name).Stickers, 1)
}

func TestCaptionEmojiAddsAtOnce(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "😎🔥")

	require.Equal(t, "⏳ Делаю стикер…", e.api.last(t, "sendMessage").form["text"])
	p := e.repo.Live(userID)[0]
	require.Equal(t, [][]string{{"😎", "🔥"}}, e.sets.Set(p.Name).Emoji)
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Создал пак")

	e.photo("ph2", "🙂")
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Добавил в пак «Мои стикеры» (2 из 120)")
}

func TestTypedEmojiAppliesToNewestPhoto(t *testing.T) {
	e := defaultEnv(t)
	e.text("😎")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")

	e.photo("ph1", "")
	e.text("привет")
	require.Contains(t, e.api.lastText(t).form["text"], "Это не эмодзи")

	e.text("🔥")
	p := e.repo.Live(userID)[0]
	require.Equal(t, [][]string{{"🔥"}}, e.sets.Set(p.Name).Emoji)
	require.NotEmpty(t, e.api.all("editMessageReplyMarkup"), "the prompt's buttons are cleared")

	// The draft is used: its button is stale, and more emoji have no picture.
	e.text("😂")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
}

func TestDocuments(t *testing.T) {
	e := defaultEnv(t)
	doc := func(mime string, size int64) {
		e.send(&models.Update{Message: &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: private(),
			Document: &models.Document{FileID: "d1", MimeType: mime, FileSize: size}}})
	}
	doc("application/pdf", 10)
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
	doc("image/png", 21<<20)
	require.Contains(t, e.api.lastText(t).form["text"], "больше 20 МБ")
	doc("image/webp", 1000)
	require.Contains(t, e.api.lastText(t).form["text"], "Какой эмодзи")
}

func TestOtherMedia(t *testing.T) {
	e := defaultEnv(t)
	e.send(&models.Update{Message: &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: private(),
		Animation: &models.Animation{FileID: "a"}, Document: &models.Document{FileID: "a", MimeType: "video/mp4"}}})
	require.Contains(t, e.api.lastText(t).form["text"], "без анимации")
}

func TestFailureKeepsTheDraftForRetry(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	btn := e.api.last(t, "sendMessage").button(t, "st:e:")

	e.sets.Err["Create"] = errors.New("telegram is down")
	e.press(btn)
	failed := e.api.last(t, "editMessageText")
	require.Contains(t, failed.form["text"], "Что-то пошло не так")
	require.Contains(t, failed.data(t), btn, "the same buttons come back")

	delete(e.sets.Err, "Create")
	e.press(btn)
	require.Len(t, e.repo.Live(userID), 1)
}

func TestFailureWithoutRetry(t *testing.T) {
	e := newEnv(t, stickerbottestConverterErr())
	e.photo("ph1", "😎")
	failed := e.api.last(t, "editMessageText")
	require.Contains(t, failed.form["text"], "Не смог прочитать картинку")
	require.Empty(t, failed.data(t))
}

func TestForeignStickerIsCopied(t *testing.T) {
	e := defaultEnv(t)
	e.sticker(models.Sticker{FileID: "foreign", Emoji: "🐱", SetName: "someone_else"})
	offer := e.api.last(t, "sendMessage")
	require.Contains(t, offer.form["text"], "Добавить этот стикер")

	e.press(offer.button(t, "st:cp:"))
	p := e.repo.Live(userID)[0]
	require.Equal(t, [][]string{{"🐱"}}, e.sets.Set(p.Name).Emoji)
}

func TestAnimatedStickerIsRefused(t *testing.T) {
	e := defaultEnv(t)
	e.sticker(models.Sticker{FileID: "a", IsVideo: true, SetName: "x"})
	require.Contains(t, e.api.lastText(t).form["text"], "без анимации")
	require.Empty(t, e.api.last(t, "sendMessage").data(t))
}

func TestOwnStickerIsDeleted(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "😎")
	e.photo("ph2", "🔥")
	p := e.repo.Live(userID)[0]
	first := e.sets.Set(p.Name).Stickers[0].FileID

	e.sticker(models.Sticker{FileID: first, Emoji: "😎", SetName: p.Name})
	offer := e.api.last(t, "sendMessage")
	require.Contains(t, offer.form["text"], "из твоего пака «Мои стикеры»")
	e.press(offer.button(t, "st:del:"))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Удалил стикер")
	require.Len(t, e.sets.Set(p.Name).Stickers, 1)

	// The button under the bot's own sticker message: the result is a new message.
	del := e.api.last(t, "sendSticker").button(t, "st:del:")
	e.pressOnSticker(e.api.msgID, del)
	require.Contains(t, e.api.last(t, "sendMessage").form["text"], "пака «Мои стикеры» больше нет")
	require.Empty(t, e.repo.Live(userID))
}

func TestDeletedSetIsForgottenOnDelete(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "😎")
	p := e.repo.Live(userID)[0]
	del := e.api.last(t, "sendSticker").button(t, "st:del:")
	delete(e.sets.Sets, p.Name) // the user deleted the set in @Stickers

	e.press(del)
	require.Contains(t, e.api.lastText(t).form["text"], "Этого стикера уже нет")
}
