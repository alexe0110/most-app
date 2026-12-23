package telegram_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

// packShown is the newest message the user sees with the link of a mosaic.
func (e *env) packShown() call {
	e.t.Helper()
	shown := e.packsShown()
	require.NotEmpty(e.t, shown, "no link to a mosaic")
	return shown[len(shown)-1]
}

// packsShown are the screens with the link of a mosaic, oldest first.
func (e *env) packsShown() []call {
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(e.api.calls), func(c call) bool { return !c.showsPack() })
}

func (c call) showsPack() bool {
	return !c.failed && strings.Contains(c.form["reply_markup"], "https://t.me/addemoji/")
}

// assembled reports whether the call sends a mosaic put together in a message.
func (c call) assembled() bool { return c.method == "sendMessage" && c.form["entities"] != "" }

func TestMosaic(t *testing.T) {
	e := defaultEnv(t)
	offer := e.mosaicOf("ph1")
	require.Contains(t, offer.form["text"], "Бесплатных мозаик осталось: 3 из 3")
	tok := strings.TrimPrefix(offer.button(t, "st:g:"), "st:g:")[:16]

	// Back to emoji and forth again: the draft is kept.
	e.press("st:b:" + tok)
	require.Contains(t, e.api.lastText(t).form["text"], "Какой эмодзи")
	e.press("st:m:" + tok)
	e.press("st:g:" + tok + ":4x3")
	e.requireNothingMade()
	e.press(e.api.lastText(t).named(t, makeIt))

	packs := e.repo.Live(userID)
	require.Len(t, packs, 1)
	require.Equal(t, stickerbot.KindMosaic, packs[0].Kind)
	require.Len(t, e.sets.Set(packs[0].Name).Stickers, 12)
	require.Equal(t, "✅ Мозаика 4×3 готова. Открой пак и добавь его себе.", e.packShown().form["text"])

	msg := e.api.last(t, "sendMessage")
	require.Equal(t, 3, strings.Count(msg.form["text"], "\n")+1, "three rows")
	var ents []models.MessageEntity
	require.NoError(t, json.Unmarshal([]byte(msg.form["entities"]), &ents))
	require.Len(t, ents, 12)
	require.Equal(t, 9, ents[4].Offset, "second row starts after 4 tiles of 2 units and a newline")

	// The grid buttons are used up with the draft.
	e.press("st:g:" + tok + ":4x3")
	require.Contains(t, e.lastToast(), "недоступно")
}

func TestMosaicFreeLimitOffersPro(t *testing.T) {
	e := defaultEnv(t)
	e.useUpFree()
	limit := e.mosaicOf("ph9")
	require.Contains(t, limit.form["text"], "Бесплатные мозаики закончились")
	require.NotContains(t, limit.labels(t), makeIt)
	e.press(limit.named(t, "3×2 · 6"))
	again := e.api.lastText(t)
	require.Contains(t, again.form["text"], "Мозаика 3×2 из 6 эмодзи.", "looking is free")
	require.Equal(t, "st:buy:pro30:limit", again.button(t, "st:buy"))
	require.Len(t, e.repo.Live(userID), stickerbot.FreeMosaics)

	// The picture waits: for the purchase or for a sticker.
	e.press(again.named(t, backIt))
	e.press(e.api.lastText(t).button(t, "st:e:"))
	e.confirm()
	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак", "stickers stay free")
}

// Pro bought on the way: the mosaic there was nothing left for is made.
func TestMosaicAfterThePurchase(t *testing.T) {
	e := defaultEnv(t)
	e.useUpFree()
	e.press(e.mosaicOf("ph1").button(t, "st:buy"))

	e.paid("ch1")
	e.press(e.api.lastText(t).button(t, "st:g:"))
	require.Contains(t, e.api.lastText(t).form["text"], "У тебя Pro")
	e.press(e.api.lastText(t).named(t, makeIt))

	require.Len(t, e.repo.Live(userID), stickerbot.FreeMosaics+1)
}

// The user deleted the preview, or it cannot be edited: the link still arrives.
func TestMosaicResult_previewMessageGone(t *testing.T) {
	e := defaultEnv(t)
	preview := e.mosaicOf("ph1")
	e.api.script("editMessageCaption", messageGone(), messageGone())

	e.press(preview.named(t, makeIt))

	require.NotEqual(t, preview.msg, e.packShown().msg, "in a new message")
	require.Contains(t, e.packShown().form["text"], "Мозаика 5×4 готова")
	require.Equal(t, 1, e.sets.Count("Create"))
}

// From /start to the link: the pack is given first and always. Only the assembled picture depends on
// what Telegram allows the bot: without it the pack comes with how to use it.
func TestMosaicResult(t *testing.T) {
	const byHand = "✅ Мозаика 5×4 готова. Открой пак и добавь его себе.\n\n" +
		"Чтобы собрать картинку, отправь эмодзи из пака одним сообщением, по порядку. " +
		"Рядов: 4, эмодзи в каждом: 5, новый ряд — с новой строки. Нужен Telegram Premium."
	const done = "✅ Мозаика 5×4 готова. Открой пак и добавь его себе."
	tests := []struct {
		name    string
		off     bool     // STICKER_MOSAIC_MESSAGE=false
		link    answer   // to the edit with the link
		ans     answer   // to the assembled picture
		lostIDs bool     // the set exists, but its emoji are not known
		undone  bool     // deleting the message fails
		packs   []string // texts of the pack's message, in order
		sent    int      // attempts to send the picture
		deleted int      // attempts to delete it
		moved   bool     // the link is in a new message, in place of the preview
	}{
		{name: "assembled", packs: []string{done}, sent: 1},
		{name: "the message is off", off: true, packs: []string{byHand}},
		{name: "emoji ids unknown", lostIDs: true, packs: []string{byHand}},
		{name: "refused", ans: answer{code: http.StatusBadRequest, desc: "Bad Request: DOCUMENT_INVALID"}, packs: []string{done, byHand}, sent: 1},
		{name: "flood limit", ans: tooManyRequests(30), packs: []string{done, byHand}, sent: 1},
		{name: "answer lost", ans: lostAnswer(), packs: []string{done, byHand}, sent: 1},
		{name: "bot blocked", ans: answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"}, packs: []string{done, byHand}, sent: 1},
		{name: "emoji dropped", ans: answer{plain: true}, packs: []string{done, byHand}, sent: 1, deleted: 1},
		{name: "emoji dropped, not deleted", ans: answer{plain: true}, undone: true, packs: []string{done, byHand}, sent: 1, deleted: 1},
		{name: "link not edited in", link: serverError(), packs: []string{done}, sent: 1, moved: true},
		{name: "link not edited in, the message is off", off: true, link: serverError(), packs: []string{byHand}, moved: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnvWith(t, fakeConverter(800, 600), func(d *telegram.Deps) { d.MosaicMessage = !tt.off })
			e.text("/start")
			preview := e.mosaicOf("ph1")
			deleted := len(e.api.all("deleteMessage"))
			e.api.script("editMessageCaption", answer{}, tt.link) // the status comes first
			e.api.script("sendMessage", tt.ans)
			if tt.undone {
				e.api.script("deleteMessage", serverError())
			}
			if tt.lostIDs {
				e.sets.Fail("Get", errors.New("telegram is down"))
			}

			e.press(preview.named(t, makeIt))

			var packs []string
			for _, c := range e.packsShown() {
				require.Equal(t, tt.moved, c.msg != preview.msg)
				require.Len(t, c.labels(t), 1)
				packs = append(packs, c.form["text"])
			}
			require.Equal(t, tt.packs, packs)
			pictures := slices.DeleteFunc(e.api.all("sendMessage"), func(c call) bool { return !c.assembled() })
			require.Len(t, pictures, tt.sent, "one attempt")
			if tt.sent > 0 {
				require.Less(t, e.api.index(call.showsPack), e.api.index(call.assembled), "the link comes first")
			}
			var gone []int
			for _, c := range e.api.all("deleteMessage")[deleted:] {
				gone = append(gone, c.msg)
			}
			switch {
			case tt.moved:
				require.Equal(t, []int{preview.msg}, gone)
			case tt.deleted > 0:
				require.Equal(t, []int{pictures[0].msg}, gone)
			default:
				require.Empty(t, gone)
			}
			require.Equal(t, 1, e.sets.Count("Create"), "never another set")
			require.Len(t, e.repo.Live(userID), 1)
			require.Contains(t, e.mosaicOf("ph2").form["text"], "Бесплатных мозаик осталось: 2 из 3", "spent once")
		})
	}
}

func TestMosaicWithoutGrid(t *testing.T) {
	e := newEnv(t, fakeConverter(0, 0))
	thin := e.mosaicOf("ph1")
	require.Contains(t, thin.form["text"], "слишком вытянутая")
	require.NotEmpty(t, thin.button(t, "st:b:"), "a sticker is still possible")
}

func TestPacks(t *testing.T) {
	e := defaultEnv(t)
	e.text("/packs")
	require.Contains(t, e.api.lastText(t).form["text"], "Паков пока нет")

	e.photo("ph1", "😎")
	e.text("/newpack   Коты  и  собаки ")
	require.Contains(t, e.api.lastText(t).form["text"], "Следующий стикер начнёт пак «Коты и собаки @"+botName+"»")
	e.photo("ph2", "🐱")
	packs := e.repo.Live(userID)
	require.Len(t, packs, 2)
	cats := packs[1]
	require.True(t, cats.Current)

	e.text("/packs")
	list := e.api.last(t, "sendMessage")
	require.Equal(t, []string{"st:p:" + string(cats.ID) + ":s1", "st:p:" + string(packs[0].ID) + ":s1"}, list.data(t))
	require.Equal(t, "✅ Коты и собаки", list.markup(t).InlineKeyboard[0][0].Text)

	e.press("st:p:" + string(packs[0].ID))
	card := e.api.last(t, "editMessageText")
	require.Contains(t, card.form["text"], "📦 «Мои стикеры»\nСтикеров: 1 из 120.")
	e.press(card.button(t, "st:cur:"))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Теперь новые стикеры попадают в «Мои стикеры»")
	require.True(t, e.repo.Live(userID)[0].Current)

	e.press("st:rm:" + string(cats.ID))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Удалить пак «Коты и собаки»?")
	e.press("st:rmy:" + string(cats.ID))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Удалил пак «Коты и собаки»")
	require.Nil(t, e.sets.Set(cats.Name))
	require.Len(t, e.repo.Live(userID), 1)

	e.press("st:rmy:" + string(cats.ID))
	require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Не нашёл этот пак")
}

func TestNewPackAsksTitle(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack")
	require.Contains(t, e.api.lastText(t).form["text"], "Как назвать")
	e.text(strings.Repeat("я", 65))
	require.Contains(t, e.api.lastText(t).form["text"], "от 1 до 45\u00a0символов")
	e.text("Мемы")
	require.Contains(t, e.api.lastText(t).form["text"], "«Мемы @"+botName+"»")

	e.text("/newpack")
	e.press(e.api.last(t, "sendMessage").button(t, "st:tc"))
	require.Contains(t, e.api.lastText(t).form["text"], "не начинаю")
	e.text("Другое")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку", "the title wait is over")

	e.photo("ph1", "😎")
	require.Equal(t, "Мои стикеры @most_stickers_bot", e.repo.Live(userID)[0].Title)
}

// The title told before the picture is the one the pack gets, and the room for it
// is what the plan leaves of Telegram's limit.
func TestNewPack_title(t *testing.T) {
	const suffix = " @" + botName
	const ends = "\n\nБез Pro название заканчивается на @" + botName + "."
	chars := stickerbot.MaxTitleLen - len(suffix)
	free, pro := fmt.Sprintf("%d\u00a0символов", chars), fmt.Sprintf("%d\u00a0символов", stickerbot.MaxTitleLen)
	tests := []struct {
		name  string
		pro   bool
		typed string
		want  string
		room  string
	}{
		{name: "free", typed: "Коты", want: "Коты" + suffix, room: free},
		{name: "pro", pro: true, typed: "Коты", want: "Коты", room: pro},
		{name: "free, cut to its room", typed: "К" + strings.Repeat("😀", chars), want: "К" + strings.Repeat("😀", chars-1) + suffix, room: free},
		{name: "free, with the bot's name", typed: "Коты @" + botName, want: "Коты" + suffix, room: free},
		{name: "pro, the longest", pro: true, typed: strings.Repeat("я", stickerbot.MaxTitleLen), want: strings.Repeat("я", stickerbot.MaxTitleLen), room: pro},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			end := ends
			if tt.pro {
				e.paid("ch1")
				end = ""
			}

			e.text("/newpack")
			prompt := "Как назвать новый пак? Пришли название — до " + tt.room + ". Готовый пак можно переименовать в /packs." + end
			require.Equal(t, prompt, e.api.lastText(t).form["text"])
			e.text("🔥")
			require.Equal(t, prompt, e.api.lastText(t).form["text"], "emoji repeat the prompt")
			e.text(strings.Repeat("я", stickerbot.MaxTitleLen+1))
			require.Equal(t, "Название должно быть от 1 до "+tt.room+". Пришли другое.", e.api.lastText(t).form["text"])
			e.text("🔥")
			require.Equal(t, prompt, e.api.lastText(t).form["text"], "after a bad title too")
			e.text(tt.typed)
			require.Equal(t, "Следующий стикер начнёт пак «"+tt.want+"». Пришли картинку."+end, e.api.lastText(t).form["text"])

			e.photo("ph1", "🔥")
			require.Contains(t, e.api.lastText(t).form["text"], "Создал пак «"+tt.want+"»")
			require.Equal(t, tt.want, e.repo.Live(userID)[0].Title)
			require.Equal(t, tt.want, e.sets.Set(e.repo.Live(userID)[0].Name).Title)
		})
	}
}

// Pro may begin or end between the prompt, the title and the picture: each step
// speaks of the plan as it is then, and the new pack is named in full.
func TestNewPack_planChanges(t *testing.T) {
	const suffix = " @" + botName
	long := strings.Repeat("я", stickerbot.MaxTitleLen)
	cut := strings.Repeat("я", stickerbot.MaxTitleLen-len(suffix))
	tests := []struct {
		name          string
		before, after bool // Pro when asked, then when answered and at the picture
		atPicture     bool
		told, saved   string
	}{
		{name: "bought after the prompt", after: true, atPicture: true, told: long, saved: long},
		{name: "ended after the prompt", before: true, told: cut + suffix, saved: cut + suffix},
		{name: "bought before the picture", atPicture: true, told: cut + suffix, saved: long},
		{name: "ended before the picture", before: true, after: true, told: long, saved: cut + suffix},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			pro := func(on bool) {
				st := e.repo.SettingsByUser[userID]
				st.ProUntil = time.Time{}
				if on {
					st.ProUntil = e.now.Add(time.Hour)
				}
				e.repo.SettingsByUser[userID] = st
			}
			pro(tt.before)
			e.text("/newpack")
			pro(tt.after)
			e.text(long)
			require.Contains(t, e.api.lastText(t).form["text"], "начнёт пак «"+tt.told+"»")
			pro(tt.atPicture)

			e.photo("ph1", "🔥")

			require.Contains(t, e.api.lastText(t).form["text"], "Создал пак «"+tt.saved+"»")
			require.Equal(t, tt.saved, e.repo.Live(userID)[0].Title)
		})
	}
}

// Without the plan the room is not known, and the bot names none.
func TestNewPack_planNotRead(t *testing.T) {
	e := defaultEnv(t)
	e.repo.Fail("Settings", errors.New("db down"))
	for _, cmd := range []string{"/newpack", "/newpack Коты"} {
		e.text(cmd)
		require.Equal(t, "Что-то пошло не так. Попробуй ещё раз чуть позже.", e.api.lastText(t).form["text"])
	}
	e.repo.Fail("Settings", nil)
	require.Empty(t, e.repo.SettingsByUser[userID].NextTitle)
	e.text("Коты")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку", "no title is waited for")
}

func TestImageEndsTitleWait(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack")
	e.text(strings.Repeat("🔥", stickerbot.MaxEmoji+1))
	require.Contains(t, e.api.lastText(t).form["text"], "Как назвать")
	e.text("🔥")
	require.Contains(t, e.api.lastText(t).form["text"], "Как назвать")
	require.Empty(t, e.repo.SettingsByUser[userID].NextTitle)
	e.photo("ph1", "")
	e.text("🔥")
	e.confirm()
	require.Len(t, e.repo.Live(userID), 1)
	require.Equal(t, "Мои стикеры @most_stickers_bot", e.repo.Live(userID)[0].Title)
}

func TestOldTitleCancelDoesNotClearNewTitle(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack")
	oldCancel := e.api.last(t, "sendMessage").button(t, "st:tc")
	e.text("/newpack Коты")
	e.press(oldCancel)
	require.Contains(t, e.lastToast(), "недоступно")
	e.photo("ph1", "🔥")
	require.Equal(t, "Коты @"+botName, e.repo.Live(userID)[0].Title)
}

func TestTitleCancelFailureCanBeRetried(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack Коты")
	e.text("/newpack")
	cancel := e.api.last(t, "sendMessage").button(t, "st:tc")
	e.repo.Fail("SetNextTitle", errors.New("database unavailable"))
	e.press(cancel)
	require.Equal(t, "Коты", e.repo.SettingsByUser[userID].NextTitle)
	require.Contains(t, e.api.last(t, "editMessageText").data(t), cancel)
	e.repo.Fail("SetNextTitle", nil)
	e.press(cancel)
	e.resetDialogs()
	e.photo("ph1", "🔥")
	require.Equal(t, "Мои стикеры @"+botName, e.repo.Live(userID)[0].Title)
}

func TestLateMosaicPreviewDoesNotOverwriteSticker(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	ask := e.api.last(t, "sendMessage")
	mosaic, emoji := ask.button(t, "st:m:"), ask.button(t, "st:e:")
	gate := e.repo.Block("Allowance")
	defer gate.Release()
	returned := make(chan error, 1)
	go func() {
		e.press(mosaic)
		returned <- nil
	}()
	gate.RequireEntered(t)
	e.press(emoji)
	e.confirm()
	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, returned))
	require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
}

func TestImageInvalidatesTitleCancel(t *testing.T) {
	e := defaultEnv(t)
	e.text("/newpack Коты")
	e.text("/newpack")
	cancel := e.api.last(t, "sendMessage").button(t, "st:tc")
	e.photo("ph1", "")
	e.press(cancel)
	require.Contains(t, e.lastToast(), "недоступно")
	e.text("🔥")
	e.confirm()
	require.Equal(t, "Коты @"+botName, e.repo.Live(userID)[0].Title)
}
