package telegram_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

const (
	makeIt   = "Сделать мозаику"
	makePaid = "Сделать за 1 купленную" // instead, when a purchase pays
	backIt   = "⬅️ Назад"
)

// mosaicOf sends a photo and opens its mosaic; it returns the preview.
func (e *env) mosaicOf(fileID string) call {
	e.t.Helper()
	e.photo(fileID, "")
	e.press(e.api.lastText(e.t).button(e.t, "st:m:"))
	return e.api.lastText(e.t)
}

// mosaic makes a mosaic of a photo, with the grid the bot offers first.
func (e *env) mosaic(fileID string) {
	e.t.Helper()
	e.press(e.mosaicOf(fileID).named(e.t, makeIt))
}

// useUpFree makes the free mosaics of the month.
func (e *env) useUpFree() {
	e.t.Helper()
	for range stickerbot.FreeMosaics {
		e.mosaic("before")
	}
}

// requireNothingMade checks that no set exists, here or in Telegram.
func (e *env) requireNothingMade() {
	e.t.Helper()
	require.Empty(e.t, e.sets.Calls())
	require.Empty(e.t, e.repo.Live(userID))
}

func TestMosaicPreview(t *testing.T) {
	e := defaultEnv(t)
	preview := e.mosaicOf("ph1")

	status := e.api.last(t, "editMessageText")
	require.Equal(t, "⏳ Готовлю превью мозаики…", status.form["text"])
	require.Empty(t, status.data(t))
	require.Equal(t, status.msg, e.api.last(t, "deleteMessage").msg, "the status goes away")
	require.Equal(t, "sendPhoto", preview.method)
	require.Equal(t, "mosaic:5x4:ph1", preview.photo)
	require.Equal(t, []string{"3×2 · 6", "7×5 · 35", "8×6 · 48", makeIt, backIt}, preview.labels(t))
	require.Equal(t, 1, e.files.Count("Download"))
	e.requireNothingMade()

	e.press(preview.named(t, makeIt))
	require.Equal(t, 2, e.files.Count("Download"))
	require.Len(t, e.repo.Live(userID), 1)
	require.Equal(t, 20, e.repo.Live(userID)[0].Count)
	for _, data := range preview.data(t) {
		e.press(data)
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	require.Equal(t, 1, e.sets.Count("Create"))
}

// The caption says what the mosaic takes, and the button does when that is a
// purchased one. With nothing left the offers take its place, whatever is on sale.
func TestMosaicPreview_caption(t *testing.T) {
	const (
		lines   = "\nЛинии — только на превью, в самих эмодзи их нет."
		ask     = "Сделать мозаику 5×4 из 20 эмодзи?" + lines
		shown   = "Мозаика 5×4 из 20 эмодзи." + lines
		crop    = "\n\nКартинка не помещается в эту сетку целиком: по краям пропадёт около 6\u00a0%."
		free    = "\n\nБесплатных мозаик осталось: 3 из 3 за 30\u00a0дней, на эту уйдёт одна."
		over    = "\n\nБесплатные мозаики закончились"
		premium = "\n\nОтправлять такие эмодзи можно только с Telegram Premium. Это подписка самого Telegram, Most Stickers Pro её не заменяет."
		one     = "🧩 1\u00a0мозаика за 15\u00a0звёзд"
		five    = "🧩 5\u00a0мозаик за 49\u00a0звёзд"
		pro     = "⭐ Pro за 99\u00a0звёзд"
	)
	steps := func(steps ...func(*env)) func(*env) {
		return func(e *env) {
			for _, step := range steps {
				step(e)
			}
		}
	}
	bought := func(e *env) { e.paidFive("ch5") }
	tests := []struct {
		name    string
		w, h    int
		sales   bool
		setup   func(*env)
		want    string
		buttons []string // but the grids and «Назад»
	}{
		{"free, cropped", 800, 600, false, nil, ask + crop + free + premium, []string{makeIt}},
		{"free, fits", 500, 400, false, nil, ask + free + premium, []string{makeIt}},
		{"free before a purchase", 500, 400, true, bought, ask + free + premium, []string{makeIt}},
		{"none left", 500, 400, false, (*env).useUpFree,
			shown + over + ": 3 за 30\u00a0дней. С Pro — без ограничений." + premium, []string{pro}},
		{"none left, mosaics on sale", 500, 400, true, (*env).useUpFree,
			shown + over + ": 3 за 30\u00a0дней. Можно купить ещё или взять Pro — с ним без ограничений." + premium, []string{one, five, pro}},
		{"a purchased one", 500, 400, true, steps((*env).useUpFree, bought),
			ask + over + ", на эту уйдёт одна купленная. Купленных осталось: 5." + premium, []string{makePaid}},
		{"a purchased one, sales have stopped", 500, 400, false, steps((*env).useUpFree, bought),
			ask + over + ", на эту уйдёт одна купленная. Купленных осталось: 5." + premium, []string{makePaid}},
		{"pro", 500, 400, true, func(e *env) { e.paid("ch1") },
			ask + "\n\nУ тебя Pro: на эту мозаику ничего не уйдёт." + premium, []string{makeIt}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnvWith(t, fakeConverter(tt.w, tt.h), func(*telegram.Deps) {}, stickerbot.WithMosaicSales(tt.sales))
			if tt.setup != nil {
				tt.setup(e)
			}

			preview := e.mosaicOf("ph1")

			require.Equal(t, tt.want, preview.form["text"])
			labels := preview.labels(t)
			require.Equal(t, append(tt.buttons, backIt), labels[len(labels)-len(tt.buttons)-1:])
			require.NotContains(t, labels[:len(labels)-len(tt.buttons)-1], makeIt)
		})
	}
}

// Another grid changes the picture in place and never makes a mosaic; the
// button of the earlier picture no longer does either.
func TestMosaicPreview_anotherGrid(t *testing.T) {
	e := defaultEnv(t)
	first := e.mosaicOf("ph1")

	e.press(first.named(t, "8×6 · 48"))

	status := e.api.last(t, "editMessageCaption")
	require.Contains(t, status.form["text"], "Готовлю превью")
	require.Empty(t, status.data(t))
	second := e.api.lastText(t)
	require.Equal(t, "editMessageMedia", second.method)
	require.Equal(t, first.msg, status.msg)
	require.Equal(t, first.msg, second.msg)
	require.Equal(t, "mosaic:8x6:ph1", second.photo)
	require.Contains(t, second.form["text"], "Сделать мозаику 8×6 из 48 эмодзи?")
	require.NotContains(t, second.form["text"], "пропадёт", "it fits")
	require.Equal(t, []string{"3×2 · 6", "5×4 · 20", "7×5 · 35", makeIt, backIt}, second.labels(t))
	require.Len(t, e.api.all("sendPhoto"), 1)
	require.Equal(t, 2, e.files.Count("Download"), "one a picture")

	e.press(first.named(t, makeIt))
	require.Contains(t, e.lastToast(), "недоступно", "it was for 5×4")
	e.requireNothingMade()

	e.press(second.named(t, makeIt))
	require.Equal(t, stickerbot.Grid{Cols: 8, Rows: 6}, e.repo.Live(userID)[0].Grid)
}

func TestMosaicPreview_photoNotReplaced(t *testing.T) {
	tests := []struct {
		name string
		edit answer
		send []answer
		want string // method of the screen with the new grid
	}{
		{"a new photo replaces it", badPhoto(), nil, "sendPhoto"},
		{"message gone", messageGone(), nil, "sendPhoto"},
		{"flood limit", tooManyRequests(30), nil, "sendPhoto"},
		{"telegram is down", serverError(), nil, "sendPhoto"},
		{"timeout after the edit", lostAnswer(), nil, "sendPhoto"},
		{"no photo at all", badPhoto(), []answer{badPhoto()}, "sendMessage"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			first := e.mosaicOf("ph1")
			e.api.script("editMessageMedia", tt.edit)
			e.api.script("sendPhoto", tt.send...)

			e.press(first.named(t, "8×6 · 48"))

			shown := e.api.lastText(t)
			require.Equal(t, tt.want, shown.method)
			require.Contains(t, shown.form["text"], "8×6")
			require.Equal(t, first.msg, e.api.last(t, "deleteMessage").msg, "the 5×4 does not stay above it")
			e.requireNothingMade()
			e.press(shown.named(t, makeIt))
			require.Equal(t, 48, e.repo.Live(userID)[0].Count)
		})
	}
}

func TestMosaicPreview_photoNotSent(t *testing.T) {
	const refused, unsure = "Telegram не принял превью", "не знаю, дошло ли превью"
	tests := []struct {
		name string
		ans  answer
		want string
	}{
		{"extreme proportions", badPhoto(), refused},
		{"flood limit", tooManyRequests(30), refused},
		{"telegram is down", serverError(), unsure},
		{"answer lost", lostAnswer(), unsure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conv := fakeConverter(800, 600)
			conv.Transparent = true
			e := newEnv(t, conv)
			e.api.script("sendPhoto", tt.ans)

			failed := e.mosaicOf("ph1")

			require.Contains(t, failed.form["text"], tt.want)
			require.Contains(t, failed.form["text"], "Сделать мозаику 5×4 из 20 эмодзи?\n\nКартинка", "no lines and no white to explain")
			require.Equal(t, []string{retryIt, "3×2 · 6", "7×5 · 35", "8×6 · 48", makeIt, backIt}, failed.labels(t))
			e.requireNothingMade()

			e.press(failed.named(t, retryIt))
			require.Equal(t, "mosaic:5x4:ph1", e.api.last(t, "sendPhoto").photo)
			e.press(failed.named(t, makeIt))
			require.Contains(t, e.lastToast(), "недоступно", "an older screen")
			e.press(e.api.lastText(t).named(t, makeIt))
			require.Contains(t, e.packShown().form["text"], "Мозаика 5×4 готова")
		})
	}
}

// The photo shows transparent places white: a caption with the lines says so too.
func TestMosaicPreview_transparencyIsNamed(t *testing.T) {
	for _, transparent := range []bool{false, true} {
		conv := fakeConverter(800, 600)
		conv.Transparent = transparent
		e := newEnv(t, conv)
		const lines, white = "в самих эмодзи их нет.", "\nПрозрачные места здесь белые, в эмодзи они останутся прозрачными."
		preview := e.mosaicOf("ph1")
		require.True(t, contains(preview, lines))
		require.Equal(t, transparent, contains(preview, lines+white))
		e.press(preview.named(t, "8×6 · 48"))
		require.Equal(t, transparent, contains(e.api.last(t, "editMessageMedia"), lines+white), "kept with another grid")
	}
}

// The mosaic can be made from the text that stands for its picture.
func TestMosaicPreview_madeWithoutThePhoto(t *testing.T) {
	e := defaultEnv(t)
	e.api.script("sendPhoto", badPhoto())
	e.mosaic("ph1")
	require.Contains(t, e.packShown().form["text"], "Мозаика 5×4 готова")
}

func TestMosaicPreview_blockedBot(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")
	e.api.script("sendPhoto", answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"})
	e.press(e.api.lastText(t).button(t, "st:m:"))
	require.Len(t, e.api.all("sendMessage"), 1, "the question, nothing after the refusal")
	e.requireNothingMade()
}

// The way from the mosaic to the sticker takes the mosaic's picture away and
// draws the sticker.
func TestMosaicPreview_toTheSticker(t *testing.T) {
	tests := []struct {
		name  string
		act   func(e *env, ask, mosaic call)
		emoji string
	}{
		{"back, then a button", func(e *env, _, mosaic call) {
			e.press(mosaic.named(e.t, backIt))
			require.Contains(e.t, e.api.lastText(e.t).form["text"], "Какой эмодзи")
			require.Equal(e.t, "sendMessage", e.api.lastText(e.t).method)
			e.press(e.api.lastText(e.t).button(e.t, "st:e:"))
		}, "😀"},
		{"back, then typed", func(e *env, _, mosaic call) {
			e.press(mosaic.named(e.t, backIt))
			e.text("🔥")
		}, "🔥"},
		{"typed at once", func(e *env, _, _ call) { e.text("🔥") }, "🔥"},
		{"a button of the old question", func(e *env, ask, _ call) { e.press(ask.button(e.t, "st:e:")) }, "😀"},
		{"after a sticker's preview", func(e *env, _, _ call) {
			e.text("😎")
			e.press(e.api.lastText(e.t).named(e.t, emojiIt))
			e.press(e.api.lastText(e.t).button(e.t, "st:m:"))
			require.Equal(e.t, "editMessageMedia", e.api.lastText(e.t).method)
			e.text("🔥")
		}, "🔥"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.photo("ph1", "")
			ask := e.api.lastText(t)
			e.press(ask.button(t, "st:m:"))

			tt.act(e, ask, e.api.lastText(t))

			preview := e.api.lastText(t)
			require.Equal(t, "white:png:ph1", preview.photo)
			require.Contains(t, preview.form["text"], "Эмодзи: "+tt.emoji)
			e.requireStickerTextsOffMosaics()
			e.requireNothingMade()
			e.confirm()
			require.Equal(t, [][]string{{tt.emoji}}, e.emoji())
			require.Equal(t, stickerbot.KindStickers, e.repo.Live(userID)[0].Kind)
		})
	}
}

// requireStickerTextsOffMosaics replays the messages: a mosaic's picture has
// only texts about the mosaic under it, and none is left in the chat.
func (e *env) requireStickerTextsOffMosaics() {
	e.t.Helper()
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	mosaics := map[int]bool{}
	for _, c := range e.api.calls {
		switch {
		case c.failed:
		case c.method == "deleteMessage":
			delete(mosaics, c.msg)
		case c.photo != "":
			delete(mosaics, c.msg)
			if strings.HasPrefix(c.photo, "mosaic:") {
				mosaics[c.msg] = true
			}
		case mosaics[c.msg] && c.method != "editMessageReplyMarkup":
			require.Contains(e.t, c.form["text"], "мозаик", "under the mosaic's picture")
		}
	}
	require.Empty(e.t, mosaics, "pictures of the mosaic left in the chat")
}

func TestMosaicPreview_renderFails(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		want  string
		retry bool
	}{
		{"busy", admission.ErrBusy, "много картинок в обработке", true},
		{"unknown failure", errors.New("boom"), "Что-то пошло не так", true},
		{"unreadable", stickerbot.ErrUnsupportedImage, "Не смог прочитать картинку", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conv := fakeConverter(800, 600)
			conv.Script = &stickerbottest.Script{}
			conv.Script.Fail("TilesPreview", tt.err)
			e := newEnv(t, conv)

			failed := e.mosaicOf("ph1")

			require.Contains(t, failed.form["text"], tt.want)
			require.Empty(t, e.api.all("sendPhoto"))
			e.requireNothingMade()
			if !tt.retry {
				require.Equal(t, []string{backIt}, failed.labels(t), "a sticker is still possible")
				return
			}
			require.Equal(t, []string{retryIt, backIt}, failed.labels(t))
			conv.Script.Fail("TilesPreview", nil)
			e.press(failed.named(t, retryIt))
			require.Equal(t, "mosaic:5x4:ph1", e.api.lastText(t).photo)

			// With a picture on the screen it stays, and so does the grid asked for.
			conv.Script.Fail("TilesPreview", tt.err)
			e.press(e.api.lastText(t).named(t, "8×6 · 48"))
			failed = e.api.lastText(t)
			require.Equal(t, "editMessageCaption", failed.method)
			require.Contains(t, failed.form["text"], tt.want)
			conv.Script.Fail("TilesPreview", nil)
			e.press(failed.named(t, retryIt))
			require.Equal(t, "mosaic:8x6:ph1", e.api.lastText(t).photo)
		})
	}
}

// A failure that may pass leaves the draft where it was: the same picture, the
// other grids and the button to make it.
func TestMosaicPreview_makingFailsAndIsRetried(t *testing.T) {
	e := defaultEnv(t)
	preview := e.mosaicOf("ph1")
	e.sets.Fail("Create", &stickerbot.RateLimitedError{RetryAfter: time.Minute})

	e.press(preview.named(t, makeIt))

	failed := e.api.lastText(t)
	require.Equal(t, "editMessageCaption", failed.method)
	require.Contains(t, failed.form["text"], "Telegram просит подождать")
	require.Equal(t, preview.labels(t), failed.labels(t))
	require.Empty(t, e.repo.Live(userID))
	e.sets.Fail("Create", nil)
	e.press(preview.named(t, makeIt))
	require.Contains(t, e.lastToast(), "недоступно", "an older screen")
	e.press(failed.named(t, makeIt))
	require.Contains(t, e.packShown().form["text"], "Мозаика 5×4 готова")
	require.Len(t, e.sets.Names(), 1)
}

// The set may exist after all, so there is no button that would make another: the
// bot settles it by itself. What the user reads holds with a message after it and
// without one: either way the mosaic is in /packs, made and paid for once.
func TestMosaicPreview_unconfirmedOffersNoRetry(t *testing.T) {
	const pending = "⏳ Не получил ясного ответа и пока не знаю, создалась ли мозаика. " +
		"Обычно проверяю сам и пишу в течение получаса. Не напишу — загляни в /packs: если создалась, будет там. " +
		"Заново пока не делай: дважды за эту мозаику ничего не спишется."
	down := errors.New("down")
	tests := []struct {
		name    string
		setup   func(e *env)
		notices int // from the recovery
	}{
		{"telegram gave no answer", func(e *env) {
			e.sets.Lose("Create", context.DeadlineExceeded)
			e.sets.Fail("Get", down)
		}, 1},
		{"stored, the answer lost and the lookup failed", func(e *env) {
			e.repo.Lose("CreatePack", context.DeadlineExceeded)
			e.repo.Fail("PackByName", down)
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			preview := e.mosaicOf("ph1")
			tt.setup(e)

			e.press(preview.named(t, makeIt))

			require.Equal(t, pending, e.api.lastText(t).form["text"])
			require.Empty(t, e.api.lastText(t).data(t))
			e.press(preview.named(t, makeIt))
			require.Contains(t, e.lastToast(), "недоступно")
			require.Equal(t, 1, e.sets.Count("Create"))

			e.sets.Fail("Get", nil)
			e.repo.Lose("CreatePack", nil)
			e.repo.Fail("PackByName", nil)
			e.now = e.now.Add(20 * time.Minute)
			e.recoverMosaics()
			require.Len(t, e.notices(), tt.notices)
			packs := e.repo.Live(userID)
			require.Len(t, packs, 1)
			require.Equal(t, []string{packs[0].Name}, e.sets.Names())
			uses := e.repo.Uses(userID)
			require.Len(t, uses, 1)
			require.Equal(t, stickerbottest.UseCommitted, uses[0].Status)
			e.text("/packs")
			e.press(e.api.lastText(t).named(t, "🧩 Мозаики"))
			require.NotEmpty(t, e.api.lastText(t).button(t, "st:p:"+string(packs[0].ID)))
		})
	}
}

func TestMosaicPreview_editAnswers(t *testing.T) {
	tests := []struct {
		name string
		ans  answer
	}{
		{"not modified", answer{code: http.StatusBadRequest, desc: "Bad Request: message is not modified"}},
		{"bot blocked", answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			first := e.mosaicOf("ph1")
			sent := len(e.api.all("sendMessage"))
			e.api.script("editMessageMedia", tt.ans)

			e.press(first.named(t, "8×6 · 48"))

			require.Len(t, e.api.all("sendPhoto"), 1, "nothing replaces the photo")
			require.Len(t, e.api.all("sendMessage"), sent)
			require.Len(t, e.api.all("deleteMessage"), 1, "only the first status")
			e.requireNothingMade()
		})
	}
}

// The grid is switched but the photo cannot get the status: the new picture
// takes the place of the old one, which does not stay in the chat.
func TestMosaicPreview_statusNotPutOnThePhoto(t *testing.T) {
	e := defaultEnv(t)
	first := e.mosaicOf("ph1")
	e.api.script("editMessageCaption", serverError())

	e.press(first.named(t, "8×6 · 48"))
	second := e.api.lastText(t)
	require.Equal(t, "mosaic:8x6:ph1", second.photo)
	e.press(second.named(t, backIt))
	e.text("🔥")

	e.requireStickerTextsOffMosaics()
}

func TestMosaicPreview_strangersTaps(t *testing.T) {
	e := defaultEnv(t)
	preview := e.mosaicOf("ph1")
	for _, data := range preview.data(t) {
		e.send(strangerPress(data))
		require.Contains(t, e.lastToast(), "недоступно", data)
	}
	require.Equal(t, preview, e.api.lastText(t))
	e.requireNothingMade()
	e.press(preview.named(t, makeIt))
	require.Len(t, e.repo.Live(userID), 1, "the owner's tap still works")
}
