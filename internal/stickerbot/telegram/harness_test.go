package telegram_test

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

const (
	botName = "most_stickers_bot"
	userTg  = 100
	adminTg = 999
	userID  = stickerbot.UserID("user-1")
)

type env struct {
	t    *testing.T
	b    *bot.Bot
	api  *api
	repo *stickerbottest.FakeRepo
	sets *stickerbottest.FakeSets
	pay  *stickerbottest.FakePayments
	now  time.Time
}

// newEnv runs the adapter over the fake API and the domain over fakes.
// Handlers run synchronously, so a test asserts right after an update.
func newEnv(t *testing.T, conv stickerbottest.FakeConverter) *env {
	t.Helper()
	e := &env{t: t, api: &api{}, now: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	ts := httptest.NewServer(e.api)
	t.Cleanup(ts.Close)
	t.Cleanup(e.api.releaseAll) // runs first: a held call would keep Close waiting
	b, err := bot.New("123:ABC", bot.WithServerURL(ts.URL), bot.WithSkipGetMe(), bot.WithNotAsyncHandlers())
	require.NoError(t, err)
	e.b = b
	clock := func() time.Time { return e.now }
	e.repo = stickerbottest.NewFakeRepo(clock)
	e.sets = stickerbottest.NewFakeSets()
	e.pay = &stickerbottest.FakePayments{}
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: conv, Sets: e.sets, Payments: e.pay,
	}, botName, stickerbot.Titles{Stickers: telegram.TitleStickers, Mosaic: telegram.TitleMosaic}, stickerbot.WithClock(clock))
	telegram.Register(b, telegram.Deps{
		Log: slog.New(slog.DiscardHandler), Svc: svc, Support: "@most_support", AdminTgID: adminTg, MosaicMessage: true,
	})
	return e
}

func defaultEnv(t *testing.T) *env { return newEnv(t, stickerbottest.FakeConverter{W: 800, H: 600}) }

func (e *env) send(u *models.Update) { e.sendCtx(e.t.Context(), u) }

// sendCtx processes u under ctx, so a test can cancel an update in flight.
func (e *env) sendCtx(ctx context.Context, u *models.Update) {
	e.b.ProcessUpdate(tg.ContextWithUserID(ctx, string(userID)), u)
}

func private() models.Chat { return models.Chat{ID: userTg, Type: models.ChatTypePrivate} }

func (e *env) text(s string) { e.textFrom(userTg, s) }

func (e *env) textFrom(from int64, s string) { e.send(textUpdate(from, s)) }

// textUpdate is a text message; one starting with "/" is a command.
func textUpdate(from int64, s string) *models.Update {
	m := &models.Message{ID: 1, From: &models.User{ID: from}, Chat: private(), Text: s}
	if strings.HasPrefix(s, "/") {
		cmd, _, _ := strings.Cut(s, " ")
		m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: len(cmd)}}
	}
	return &models.Update{Message: m}
}

func (e *env) photo(fileID, caption string) {
	e.send(&models.Update{Message: &models.Message{
		ID: 1, From: &models.User{ID: userTg}, Chat: private(), Caption: caption,
		Photo: []models.PhotoSize{{FileID: fileID + "-small"}, {FileID: fileID}},
	}})
}

func (e *env) sticker(s models.Sticker) {
	e.send(&models.Update{Message: &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: private(), Sticker: &s}})
}

// press taps a button on message 50.
func (e *env) press(data string) { e.pressOn(50, data) }

func (e *env) pressOn(msg int, data string) {
	e.pressMsg(&models.Message{ID: msg, Chat: private()}, data)
}

// pressOnSticker taps a button under a sticker message.
func (e *env) pressOnSticker(msg int, data string) {
	e.pressMsg(&models.Message{ID: msg, Chat: private(), Sticker: &models.Sticker{FileID: "s"}}, data)
}

func (e *env) pressMsg(m *models.Message, data string) {
	e.send(&models.Update{CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: userTg}, Data: data,
		Message: models.MaybeInaccessibleMessage{Message: m},
	}})
}

// lastToast is the text of the newest callback answer.
func (e *env) lastToast() string {
	cs := e.api.all("answerCallbackQuery")
	require.NotEmpty(e.t, cs)
	return cs[len(cs)-1].form["text"]
}

func stickerbottestConverterErr() stickerbottest.FakeConverter {
	return stickerbottest.FakeConverter{W: 800, H: 600, Err: stickerbot.ErrUnsupportedImage}
}

func fakeConverter(w, h int) stickerbottest.FakeConverter {
	return stickerbottest.FakeConverter{W: w, H: h}
}

// strangerPress is a tap by another user (a forwarded message's buttons).
func strangerPress(data string) *models.Update {
	return &models.Update{CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: 555}, Data: data,
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: 50, Chat: models.Chat{ID: 555, Type: models.ChatTypePrivate}}},
	}}
}
