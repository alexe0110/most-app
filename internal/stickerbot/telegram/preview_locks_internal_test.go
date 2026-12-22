package telegram

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// memoryAPI answers the Bot API without a network, so synctest can move the
// clock. It keeps each call's method and text. A non-nil held keeps sendPhoto
// waiting until it is closed or the bot gives up.
type memoryAPI struct {
	mu    sync.Mutex // guards calls: handlers run at once
	calls []string
	held  chan struct{}
}

func (a *memoryAPI) Do(r *http.Request) (*http.Response, error) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	a.mu.Lock()
	a.calls = append(a.calls, method+" "+r.FormValue("text"))
	a.mu.Unlock()
	if method == "sendPhoto" && a.held != nil {
		select {
		case <-a.held:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	body := `{"ok":true,"result":true}`
	if strings.HasPrefix(method, "send") {
		body = `{"ok":true,"result":{"message_id":9,"chat":{"id":7}}}`
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (a *memoryAPI) sent() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.calls)
}

const lockUser = 7

func memoryHandlers(t *testing.T) (*handlers, *bot.Bot, *memoryAPI, *stickerbottest.FakeSets) {
	api := &memoryAPI{}
	b, err := bot.New("1:A", bot.WithHTTPClient(time.Minute, api), bot.WithSkipGetMe())
	require.NoError(t, err)
	sets := stickerbottest.NewFakeSets()
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: stickerbottest.NewFakeRepo(time.Now), Files: stickerbottest.FakeFiles{},
		Converter: stickerbottest.FakeConverter{}, Sets: sets, Payments: &stickerbottest.FakePayments{},
	}, "most_stickers_bot", stickerbot.Titles{Stickers: TitleStickers, Mosaic: TitleMosaic})
	deps := Deps{Log: slog.New(slog.DiscardHandler), Svc: svc}
	return &handlers{Deps: deps, st: newStores(time.Now), feedback: newFeedbackDesk(deps)}, b, api, sets
}

// The preview is ready but the dialogue stays locked for longer than the reply
// budget: the status says it failed and the draft does not wait forever.
func TestPreviewLockWaitExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, b, api, sets := memoryHandlers(t)
		d := draft{owner: lockUser, fileID: "f", image: true, stage: stageRender, emoji: "🔥", chat: lockUser, msg: 5}
		tok := h.st.beginImage(d)
		h.st.prompted(tok, d)
		unlock, locked := h.st.lock(t.Context(), lockUser)
		require.True(t, locked)
		start := time.Now()

		h.makePreview(tg.ContextWithUserID(t.Context(), "user-1"), b, tok, d)

		require.Equal(t, replyBudget, time.Since(start))
		unlock()
		require.Equal(t, []string{"editMessageText " + textFailed}, api.sent())
		_, waiting := h.st.peek(tok, lockUser)
		require.False(t, waiting)
		require.Empty(t, sets.Calls())
		require.Empty(t, h.st.locks)
	})
}

// Whole flows leave no dialogue lock behind.
func TestImageFlowReleasesLocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, b, _, sets := memoryHandlers(t)
		ctx := tg.ContextWithUserID(context.Background(), "user-1")
		from := &models.User{ID: lockUser}
		chat := models.Chat{ID: lockUser, Type: models.ChatTypePrivate}
		photo := func(caption string) {
			h.onImage(ctx, b, &models.Update{Message: &models.Message{
				From: from, Chat: chat, Caption: caption, Photo: []models.PhotoSize{{FileID: "f"}},
			}})
		}
		press := func(data string) {
			h.callback(ctx, b, &models.Update{CallbackQuery: &models.CallbackQuery{ID: "cb", From: *from, Data: data}})
		}
		typed := func() string {
			h.onText(ctx, b, &models.Update{Message: &models.Message{From: from, Chat: chat, Text: "🔥"}})
			tok, ok := h.st.last.Get(lockUser)
			require.True(t, ok)
			return tok
		}

		photo("")
		tok := typed()
		d, ok := h.st.peek(tok, lockUser)
		require.True(t, ok)
		for _, row := range previewKeyboard(tok, d).InlineKeyboard {
			if data := row[0].CallbackData; strings.HasPrefix(data, cbAdd) {
				press(data)
				press(data)
			}
		}
		photo("")
		press(cbImageCancel + typed())
		photo("😎")

		require.Equal(t, []int{2}, sets.Sizes())
		require.Empty(t, h.st.locks)
	})
}

// The photo is sent under the dialogue lock: a tap waits until the draft knows
// it, and no longer than the reply budget.
func TestPreviewSendHoldsTheDialogue(t *testing.T) {
	for _, answered := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			h, b, api, sets := memoryHandlers(t)
			api.held = make(chan struct{})
			d := draft{owner: lockUser, fileID: "f", image: true, stage: stageRender, emoji: "🔥", chat: lockUser, msg: 5}
			tok := h.st.beginImage(d)
			h.st.prompted(tok, d)
			ctx := tg.ContextWithUserID(t.Context(), "user-1")
			start := time.Now()
			go h.makePreview(ctx, b, tok, d)
			synctest.Wait()
			tapped := make(chan time.Duration)
			go func() {
				q := &models.CallbackQuery{ID: "cb", From: models.User{ID: lockUser}, Data: cbImageCancel + tok}
				h.callback(ctx, b, &models.Update{CallbackQuery: q})
				tapped <- time.Since(start)
			}()
			synctest.Wait()
			require.Len(t, api.sent(), 1, "only the photo: the tap waits")

			if answered {
				close(api.held)
				require.Zero(t, <-tapped)
			} else {
				require.Equal(t, replyBudget, <-tapped)
			}
			synctest.Wait()

			require.Empty(t, sets.Calls())
			require.Empty(t, h.st.locks)
			_, waiting := h.st.peek(tok, lockUser)
			require.False(t, waiting, "cancelled")
		})
	}
}
