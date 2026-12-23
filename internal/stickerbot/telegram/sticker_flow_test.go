package telegram_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/imaging"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestPhotoAsksEmojiThenAdds(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "")

	ask := e.api.last(t, "sendMessage")
	require.Contains(t, ask.form["text"], "Какой эмодзи")
	btn := ask.button(t, "st:e:")
	require.Contains(t, ask.data(t), "st:m:"+btn[len("st:e:"):len("st:e:")+16], "mosaic offered")

	e.press(btn)
	require.Empty(t, e.repo.Live(userID), "a preview adds nothing")
	add := e.api.lastText(t).named(t, addIt)
	e.press(add)

	packs := e.repo.Live(userID)
	require.Len(t, packs, 1)
	require.Equal(t, "Мои стикеры @most_stickers_bot", packs[0].Title)
	set := e.sets.Set(packs[0].Name)
	require.Equal(t, [][]string{{"😀"}}, set.Emoji)
	done := e.api.last(t, "editMessageCaption")
	require.Contains(t, done.form["text"], "Создал пак «"+packs[0].Title+"»", "the user sees the title in full")
	require.Contains(t, done.data(t), packs[0].Link())

	st := e.api.last(t, "sendSticker")
	require.Equal(t, set.Stickers[0].FileID, st.form["sticker"])
	require.Len(t, st.data(t), 1)
	require.NotEmpty(t, st.named(t, undoIt), "undo button under the new sticker")

	// A second tap on either button acts once.
	for _, used := range []string{btn, add} {
		e.press(used)
		require.Contains(t, e.lastToast(), "недоступно")
	}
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
	require.Empty(t, e.api.all("sendPhoto"), "no preview")
	require.NotEmpty(t, e.api.last(t, "sendSticker").named(t, undoIt))
}

func TestTypedEmojiAppliesToNewestPhoto(t *testing.T) {
	e := defaultEnv(t)
	e.text("😎")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")

	e.photo("ph1", "")
	e.text("привет")
	require.Contains(t, e.api.lastText(t).form["text"], "Это не эмодзи")

	e.text("🔥")
	require.NotEmpty(t, e.api.all("editMessageReplyMarkup"), "the prompt's buttons are cleared")
	e.confirm()
	p := e.repo.Live(userID)[0]
	require.Equal(t, [][]string{{"🔥"}}, e.sets.Set(p.Name).Emoji)

	// The draft is used: its button is stale, and more emoji have no picture.
	e.text("😂")
	require.Contains(t, e.api.lastText(t).form["text"], "Пришли картинку")
}

func TestDocuments(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 10, 10))))
	valid := buf.String() // FakeFiles returns the file ID as the downloaded bytes.
	tests := []struct {
		name, mime, data, prompt string
		size                     int64
		wantSticker              bool
	}{
		{"declared pdf", "application/pdf", "%PDF-1.7", "Пришли картинку", 10, false},
		{"too big", "image/png", valid, "больше 20\u00a0МБ", 21 << 20, false},
		{"mime alias", "IMAGE/JPG; charset=binary", valid, "Какой эмодзи", 1000, true},
		{"mislabeled raster", "image/webp", valid, "Какой эмодзи", 1000, true},
		{"mislabeled document", "application/pdf", valid, "Какой эмодзи", 1000, true},
		{"missing mime", "", valid, "Какой эмодзи", 1000, true},
		{"generic mime", "application/octet-stream", valid, "Какой эмодзи", 1000, true},
		{"false image label", "image/png", "%PDF-1.7", "Какой эмодзи", 10, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, imaging.Converter{})
			e.send(&models.Update{Message: &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: private(),
				Document: &models.Document{FileID: tt.data, MimeType: tt.mime, FileSize: tt.size}}})
			ask := e.api.lastText(t)
			require.Contains(t, ask.form["text"], tt.prompt)
			if tt.prompt == "Какой эмодзи" {
				e.press(ask.button(t, "st:e:"))
				if !tt.wantSticker {
					require.Contains(t, e.api.last(t, "editMessageText").form["text"], "Не смог прочитать картинку")
				} else {
					e.confirm()
				}
			}
			if tt.wantSticker {
				require.Len(t, e.repo.Live(userID), 1)
			} else {
				require.Empty(t, e.repo.Live(userID))
			}
		})
	}
}

func TestOtherMedia(t *testing.T) {
	e := defaultEnv(t)
	e.send(&models.Update{Message: &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: private(),
		Animation: &models.Animation{FileID: "a"}, Document: &models.Document{FileID: "a", MimeType: "video/mp4"}}})
	require.Contains(t, e.api.lastText(t).form["text"], "без анимации")
}

// errRejected is Telegram refusing to create a set: nothing was made, a retry is safe.
var errRejected = fmt.Errorf("createNewStickerSet: %w", stickerbot.ErrRejected)

func TestFailureKeepsTheDraftForRetry(t *testing.T) {
	limited := &stickerbot.RateLimitedError{RetryAfter: 5 * time.Second}
	tests := []struct {
		name   string
		script func(e *env, failing bool) // makes the pack fail, or not
		want   string                     // the failure the user sees
	}{
		{name: "telegram refused", script: createFails(errRejected), want: "Что-то пошло не так"},
		{name: "rate limited", script: createFails(limited), want: "Telegram просит подождать 5\u00a0секунд."},
		{
			// The cleanup's rate limit is not the user's: they may retry now.
			name: "pack not stored and the cleanup rate limited",
			script: func(e *env, failing bool) {
				e.repo.Fail("CreatePack", iff(failing, errors.New("db down")))
				e.sets.Fail("DeleteSet", iff(failing, error(limited)))
			},
			want: "Что-то пошло не так",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.photo("ph1", "")
			e.press(e.api.last(t, "sendMessage").button(t, "st:e:"))
			preview := e.api.lastText(t)

			tt.script(e, true)
			e.press(preview.named(t, addIt))
			failed := e.api.last(t, "editMessageCaption")
			require.Contains(t, failed.form["text"], tt.want)
			require.Equal(t, preview.labels(t), failed.labels(t), "the same buttons come back")
			require.Empty(t, e.repo.Live(userID))

			tt.script(e, false)
			e.press(failed.named(t, addIt))
			require.Contains(t, e.api.lastText(t).form["text"], "Создал пак")
			packs := e.repo.Live(userID)
			require.Len(t, packs, 1)
			require.Len(t, e.sets.Set(packs[0].Name).Stickers, 1)
		})
	}
}

// createFails makes creating a set fail with err, or succeed.
func createFails(err error) func(e *env, failing bool) {
	return func(e *env, failing bool) { e.sets.Fail("Create", iff(failing, err)) }
}

// iff is err when on, nil otherwise.
func iff(on bool, err error) error {
	if on {
		return err
	}
	return nil
}

func TestStickerAddedButCountNotStored(t *testing.T) {
	e := defaultEnv(t)
	e.photo("before", "🙂")
	e.photo("ph1", "")
	e.press(e.api.last(t, "sendMessage").button(t, "st:e:"))
	btn := e.api.lastText(t).named(t, addIt)
	e.repo.Fail("SetPackCount", errors.New("db down"))

	e.press(btn)

	done := e.api.last(t, "editMessageCaption")
	require.Contains(t, done.form["text"], "Добавил в пак «Мои стикеры» (2 из 120)", "the sticker counts as added")
	require.Equal(t, []string{"📦 Открыть пак"}, done.labels(t), "no retry is offered")

	e.repo.Fail("SetPackCount", nil)
	e.press(btn)
	require.Contains(t, e.lastToast(), "недоступно", "a second tap adds nothing")
	packs := e.repo.Live(userID)
	require.Len(t, packs, 1)
	require.Len(t, e.sets.Set(packs[0].Name).Stickers, 2)
	require.Equal(t, 1, e.sets.Count("Add"))
}

func TestStatusMessageFailures(t *testing.T) {
	tests := []struct {
		name   string
		method string // the Bot API method whose first call gets ans
		ans    answer
		setup  func(e *env)
		// shown is what the user is left with, and the method that showed it.
		shown, shownBy string
		statusSent     bool // "⏳ Делаю стикер…" reached the user
		sends, edits   int  // sendMessage and editMessageText attempts
		created        bool // the pack is made and the sticker sent
	}{
		{
			name: "result edit on a gone message is sent anew", method: "editMessageText", ans: messageGone(),
			shown: "Создал пак", shownBy: "sendMessage", statusSent: true, sends: 2, edits: 1, created: true,
		},
		{
			name: "status not sent: the result is sent anew", method: "sendMessage", ans: serverError(),
			shown: "Создал пак", shownBy: "sendMessage", sends: 2, created: true,
		},
		{
			// The bot never learns the status message's id, so the result
			// comes as a second message under it.
			name: "status sent but its answer lost: both are visible", method: "sendMessage", ans: lostAnswer(),
			shown: "Создал пак", shownBy: "sendMessage", statusSent: true, sends: 2, created: true,
		},
		// Telegram rejected the edit: it is retried after retry_after when
		// that fits the reply budget, otherwise the outcome comes once as a
		// new message. The sticker is never made twice.
		{
			name: "429 on the result edit is waited out", method: "editMessageText", ans: tooManyRequests(1),
			shown: "Создал пак", shownBy: "editMessageText", statusSent: true, sends: 1, edits: 2, created: true,
		},
		{
			name: "429 longer than the reply budget: the result is sent anew", method: "editMessageText", ans: tooManyRequests(60),
			shown: "Создал пак", shownBy: "sendMessage", statusSent: true, sends: 2, edits: 1, created: true,
		},
		{
			name: "5xx on the result edit: the result is sent anew", method: "editMessageText", ans: serverError(),
			shown: "Создал пак", shownBy: "sendMessage", statusSent: true, sends: 2, edits: 1, created: true,
		},
		{
			name: "5xx on the failure edit: the failure is sent anew", method: "editMessageText", ans: serverError(),
			setup: func(e *env) { e.sets.Fail("Create", errRejected) },
			shown: "Что-то пошло не так", shownBy: "sendMessage", statusSent: true, sends: 2, edits: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			if tt.setup != nil {
				tt.setup(e)
			}
			e.api.script(tt.method, tt.ans)

			e.photo("ph1", "😎")

			shown := e.api.lastText(t)
			require.Contains(t, shown.form["text"], tt.shown)
			require.Equal(t, tt.shownBy, shown.method)
			sends := e.api.all("sendMessage")
			require.Len(t, sends, tt.sends)
			require.Equal(t, "⏳ Делаю стикер…", sends[0].form["text"])
			require.Equal(t, tt.statusSent, !sends[0].failed, "status message reached the user")
			require.Len(t, e.api.all("editMessageText"), tt.edits, "no edit is repeated")
			if !tt.created {
				require.Empty(t, e.repo.Live(userID))
				require.Empty(t, e.api.all("sendSticker"))
				return
			}
			p := e.repo.Live(userID)[0]
			require.Len(t, e.sets.Set(p.Name).Stickers, 1, "the sticker is made once")
			require.Len(t, e.api.all("sendSticker"), 1)
		})
	}
}

// An edit Telegram answers without showing the result must not be followed by
// a second message when the user already has the text or cannot be written to.
func TestResultEditNeedsNoFallback(t *testing.T) {
	tests := []struct {
		name string
		ans  answer
	}{
		{name: "message is not modified", ans: answer{code: http.StatusBadRequest, desc: "Bad Request: message is not modified: specified new message content and reply markup are exactly the same"}},
		{name: "user blocked the bot", ans: answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.api.script("editMessageText", tt.ans)

			e.photo("ph1", "😎")

			require.Len(t, e.api.all("sendMessage"), 1, "only the status message, no fallback")
			require.Len(t, e.api.all("editMessageText"), 1, "the edit is not repeated")
			p := e.repo.Live(userID)[0]
			require.Len(t, e.sets.Set(p.Name).Stickers, 1, "the sticker is made once")
		})
	}
}

func TestExpiredUpdateStillShowsTheOutcome(t *testing.T) {
	tests := []struct {
		name   string
		before int    // stickers made before
		method string // the FakeRepo call the update expires in
		shown  string
		sets   []int // stickers in each set in Telegram
	}{
		{name: "count not stored", before: 1, method: "SetPackCount", shown: "Добавил в пак «Мои стикеры» (2 из 120)", sets: []int{2}},
		{name: "pack stored after the update expired", method: "CreatePack", shown: "Создал пак", sets: []int{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			for range tt.before {
				e.photo("before", "🙂")
			}
			gate := e.repo.Block(tt.method)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			returned := make(chan error, 1)
			go func() {
				e.sendCtx(ctx, &models.Update{Message: &models.Message{
					ID: 1, From: &models.User{ID: userTg}, Chat: private(), Caption: "😎",
					Photo: []models.PhotoSize{{FileID: "ph1"}},
				}})
				returned <- nil // an update reports no error; only its return matters
			}()
			gate.RequireEntered(t)

			cancel()
			gate.Release()

			require.NoError(t, stickerbottest.RequireReturn(t, returned))
			shown := e.api.lastText(t)
			require.Contains(t, shown.form["text"], tt.shown)
			require.Equal(t, "editMessageText", shown.method)
			require.Equal(t, tt.sets, e.sets.Sizes())
			require.Len(t, e.api.all("sendSticker"), tt.before+1, "the new sticker can be undone")
		})
	}
}

func TestFailureWithoutRetry(t *testing.T) {
	tests := []struct {
		name  string
		conv  stickerbottest.FakeConverter
		setup func(e *env)
		want  string
		sets  []int // stickers in each set in Telegram
		live  int   // packs stored
	}{
		{name: "unreadable image", conv: stickerbottestConverterErr(), setup: func(*env) {}, want: "Не смог прочитать картинку"},
		{
			name: "set creation unconfirmed", conv: stickerbottest.FakeConverter{W: 800, H: 600},
			setup: func(e *env) {
				e.sets.Lose("Create", errors.New("telegram is down"))
				e.sets.Fail("Get", errors.New("telegram is down"))
			},
			want: "не знаю, создался ли пак", sets: []int{1},
		},
		{
			name: "sticker add unconfirmed", conv: stickerbottest.FakeConverter{W: 800, H: 600},
			setup: func(e *env) {
				e.photo("before", "🙂")
				e.sets.Lose("Add", errors.New("telegram is down"))
				e.sets.Fail("Get", errors.New("telegram is down"))
			},
			want: "не знаю, добавился ли стикер", sets: []int{2}, live: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, tt.conv)
			tt.setup(e)
			e.photo("ph1", "😎")
			failed := e.api.last(t, "editMessageText")
			require.Contains(t, failed.form["text"], tt.want)
			require.Empty(t, failed.data(t), "no retry buttons")
			require.Equal(t, tt.sets, e.sets.Sizes())
			require.Len(t, e.repo.Live(userID), tt.live)
		})
	}
}

func TestForeignStickerIsCopied(t *testing.T) {
	for _, emoji := range []string{"🐱", "‼️", "⁉️", "〰️", "〽️", "ℹ️"} {
		t.Run(emoji, func(t *testing.T) {
			e := defaultEnv(t)
			e.sticker(models.Sticker{FileID: "foreign", Emoji: emoji, SetName: "someone_else"})
			offer := e.api.last(t, "sendMessage")
			require.Contains(t, offer.form["text"], "Добавить этот стикер")
			e.press(offer.button(t, "st:cp:"))
			p := e.repo.Live(userID)[0]
			require.Equal(t, [][]string{{emoji}}, e.sets.Set(p.Name).Emoji)
		})
	}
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
	first := e.sets.Set(p.Name).Stickers[0]

	e.sticker(models.Sticker{FileID: first.FileID, FileUniqueID: first.UniqueID, Emoji: "😎", SetName: p.Name})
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

// Telegram does not say whether it deleted one of several same stickers: a
// second try could delete another one, so the bot leads to the pack instead.
func TestOwnStickerAmongCopiesOffersNoRepeat(t *testing.T) {
	for _, tt := range []struct {
		kind stickerbot.Kind
		open string
	}{{stickerbot.KindStickers, "📦 Открыть пак"}, {stickerbot.KindMosaic, "🧩 Открыть пак"}} {
		t.Run(string(tt.kind), func(t *testing.T) {
			e := defaultEnv(t)
			p, err := e.repo.Pack(t.Context(), userID, e.seedPacks(tt.kind, 1)[0])
			require.NoError(t, err)
			same := stickerbot.SetSticker{FileID: "f", UniqueID: "u"}
			e.sets.Sets[p.Name] = &stickerbottest.FakeSet{Title: p.Title, Stickers: []stickerbot.SetSticker{same, same}}
			e.sets.Fail("DeleteSticker", context.DeadlineExceeded)
			e.sticker(models.Sticker{FileID: "f", FileUniqueID: "u", SetName: p.Name})

			e.press(e.api.lastText(t).named(t, deleteIt))

			shown := e.api.lastText(t)
			require.Contains(t, shown.form["text"], "не знаю, удалился ли стикер")
			require.Equal(t, []string{tt.open}, shown.labels(t))
			require.Equal(t, []string{p.Link()}, shown.data(t))
			require.Equal(t, 1, e.sets.Count("DeleteSticker"))
		})
	}
}

func TestDeletedSetIsForgottenOnDelete(t *testing.T) {
	e := defaultEnv(t)
	e.photo("ph1", "😎")
	p := e.repo.Live(userID)[0]
	del := e.api.last(t, "sendSticker").button(t, "st:del:")
	delete(e.sets.Sets, p.Name) // the user deleted the set in @Stickers

	e.press(del)
	require.Contains(t, e.api.lastText(t).form["text"], "Не нашёл этот пак")
	require.Empty(t, e.repo.Live(userID), "the pack is forgotten")
}
