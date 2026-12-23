package telegram

import (
	"cmp"
	"context"
	"fmt"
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
// clock. A method in held waits until its channel is closed or the bot gives up.
type memoryAPI struct {
	mu    sync.Mutex // guards calls: handlers run at once
	calls []memoryCall
	held  map[string]chan struct{}
	// panics is a method whose call panics, "" for none.
	panics string
	// plain makes Telegram drop the entities of a message it takes.
	plain bool
}

type memoryCall struct {
	method, text string // text is the caption of a photo
	at           time.Time
}

func (a *memoryAPI) Do(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err // like a real client: nothing is sent
	}
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	a.mu.Lock()
	a.calls = append(a.calls, memoryCall{method, r.FormValue("text") + r.FormValue("caption"), time.Now()})
	a.mu.Unlock()
	if method == a.panics {
		panic("in " + method)
	}
	if held := a.held[method]; held != nil {
		select {
		case <-held:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	body := `{"ok":true,"result":true}`
	if strings.HasPrefix(method, "send") || strings.HasPrefix(method, "edit") {
		entities := cmp.Or(r.FormValue("entities"), "[]")
		if a.plain {
			entities = "[]"
		}
		body = fmt.Sprintf(`{"ok":true,"result":{"message_id":9,"chat":{"id":7},"entities":%s}}`, entities)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (a *memoryAPI) sent() []memoryCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.calls)
}

// methods lists the methods called so far, oldest first.
func (a *memoryAPI) methods() []string {
	var out []string
	for _, c := range a.sent() {
		out = append(out, c.method)
	}
	return out
}

const lockUser = 7

type memoryEnv struct {
	h      *handlers
	b      *bot.Bot
	api    *memoryAPI
	sets   *stickerbottest.FakeSets
	render *stickerbottest.Script
}

func newMemoryEnv(t *testing.T) memoryEnv {
	render := &stickerbottest.Script{}
	m := memoryEnvWith(t, stickerbottest.FakeConverter{W: 800, H: 600, Script: render})
	m.render = render
	return m
}

func memoryEnvWith(t *testing.T, conv stickerbot.Converter) memoryEnv {
	api := &memoryAPI{held: map[string]chan struct{}{}}
	b, err := bot.New("1:A", bot.WithHTTPClient(time.Minute, api), bot.WithSkipGetMe())
	require.NoError(t, err)
	sets := stickerbottest.NewFakeSets()
	repo := stickerbottest.NewFakeRepo(time.Now)
	repo.TgUsers["user-1"] = lockUser
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: repo, Files: stickerbottest.FakeFiles{},
		Converter: conv, Sets: sets, Payments: &stickerbottest.FakePayments{},
	}, "most_stickers_bot", stickerbot.Titles{Stickers: TitleStickers, Mosaic: TitleMosaic})
	deps := Deps{Log: slog.New(slog.DiscardHandler), Svc: svc}
	h := newHandlers(deps)
	return memoryEnv{h: h, b: b, api: api, sets: sets}
}

// waiting stores an image whose preview is being made, its status in message 5.
func (m memoryEnv) waiting() (string, draft) {
	d := draft{owner: lockUser, fileID: "f", image: true, stage: stageRender, emoji: "🔥", chat: lockUser, msg: 5}
	tok := m.h.st.beginImage(d)
	m.h.st.prompted(tok, d)
	return tok, d
}

func pressed(data string) *models.Update {
	return &models.Update{CallbackQuery: &models.CallbackQuery{ID: "cb", From: models.User{ID: lockUser}, Data: data}}
}

func typedEmoji(emoji string) *models.Update {
	return &models.Update{Message: &models.Message{
		From: &models.User{ID: lockUser}, Chat: models.Chat{ID: lockUser, Type: models.ChatTypePrivate}, Text: emoji,
	}}
}

// The preview is ready but the dialogue stays locked for longer than the reply
// budget: its status does not stay, and the draft does not wait forever.
func TestPreviewLockWaitExpires(t *testing.T) {
	tests := []struct {
		name     string
		replaced bool // by another choice, under the lock
		want     memoryCall
	}{
		{"still waiting: the status says it failed", false, memoryCall{method: "editMessageText", text: textFailed}},
		{"replaced: the status is deleted", true, memoryCall{method: "deleteMessage"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMemoryEnv(t)
				tok, d := m.waiting()
				unlock, locked := m.h.st.lock(t.Context(), lockUser)
				require.True(t, locked)
				if tt.replaced {
					newer := d
					newer.change()
					m.h.st.prompted(tok, newer)
				}
				start := time.Now()

				m.h.makePreview(tg.ContextWithUserID(t.Context(), "user-1"), m.b, tok, d)

				require.Equal(t, replyBudget, time.Since(start))
				unlock()
				tt.want.at = time.Now()
				require.Equal(t, []memoryCall{tt.want}, m.api.sent())
				_, active := m.h.st.peek(tok, lockUser)
				require.Equal(t, tt.replaced, active)
				require.False(t, m.h.st.setChoice(tok, d), "an emoji chosen too late does not bring it back")
				require.Empty(t, m.sets.Calls())
				require.Empty(t, m.h.st.locks)
			})
		})
	}
}

// Telegram holds the answer to a tap made while the preview is rendered. The
// draft must not be left waiting for a render nobody makes: the next emoji
// still leads to a preview.
func TestPreviewSurvivesAHeldAnswer(t *testing.T) {
	tests := []struct {
		name  string
		data  func(tok string) string
		shown []string // a part of the caption of each photo sent; none is the first render's if it no longer counts
	}{
		{"another emoji", func(tok string) string { return cbEmoji + tok + ":1" }, []string{stickerEmoji()[1]}},
		{"mosaic", func(tok string) string { return cbMosaic + tok }, []string{"Сделать мозаику 5×4"}},
		{"back to the emoji", func(tok string) string { return cbBackEmoji + tok }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMemoryEnv(t)
				held := make(chan struct{})
				m.api.held["answerCallbackQuery"] = held
				ctx := tg.ContextWithUserID(t.Context(), "user-1")
				tok, d := m.waiting()
				gate := m.render.Block("Sticker")
				go m.h.makePreview(ctx, m.b, tok, d)
				gate.RequireEntered(t)
				go m.h.callback(ctx, m.b, pressed(tt.data(tok)))
				synctest.Wait()
				require.Contains(t, m.api.methods(), "answerCallbackQuery")

				gate.Release()
				time.Sleep(replyBudget + time.Second)
				synctest.Wait()

				photos := slices.DeleteFunc(m.api.sent(), func(c memoryCall) bool { return c.method != "sendPhoto" })
				require.Len(t, photos, len(tt.shown), "%v", m.api.methods())
				for i, photo := range photos {
					require.Contains(t, photo.text, tt.shown[i])
				}
				require.Contains(t, m.api.methods(), "deleteMessage", "the status of the first render")
				m.h.onText(ctx, m.b, typedEmoji("👻"))
				require.True(t, slices.ContainsFunc(m.api.sent(), func(c memoryCall) bool {
					return (c.method == "sendPhoto" || c.method == "editMessageCaption") && strings.Contains(c.text, "👻")
				}), "%v", m.api.methods())
				close(held)
				synctest.Wait()
				require.Empty(t, m.h.st.locks)
			})
		})
	}
}

// Whole flows leave no dialogue lock behind.
func TestImageFlowReleasesLocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemoryEnv(t)
		h, b := m.h, m.b
		ctx := tg.ContextWithUserID(context.Background(), "user-1")
		from := &models.User{ID: lockUser}
		chat := models.Chat{ID: lockUser, Type: models.ChatTypePrivate}
		photo := func(caption string) {
			h.onImage(ctx, b, &models.Update{Message: &models.Message{
				From: from, Chat: chat, Caption: caption, Photo: []models.PhotoSize{{FileID: "f"}},
			}})
		}
		press := func(data string) {
			h.callback(ctx, b, pressed(data))
		}
		typed := func() string {
			h.onText(ctx, b, typedEmoji("🔥"))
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

		require.Equal(t, []int{2}, m.sets.Sizes())
		require.Empty(t, h.st.locks)
	})
}

// The preview is sent under the dialogue lock: a tap waits until the draft knows
// it, and no longer than the reply budget, the text in place of the photo
// included. Deleting the status is not waited for.
func TestPreviewSendHoldsTheDialogue(t *testing.T) {
	tests := []struct {
		name     string
		held     []string // methods Telegram does not answer
		answered bool     // the photo, once the tap waits
		waits    time.Duration
	}{
		{"photo sent", nil, true, 0},
		{"photo sent, the status is not deleted", []string{"deleteMessage"}, true, 0},
		{"no answer to the photo", nil, false, photoBudget},
		{"no answer to the photo and its text", []string{"editMessageText"}, false, replyBudget},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMemoryEnv(t)
				photo := make(chan struct{})
				m.api.held["sendPhoto"] = photo
				for _, method := range tt.held {
					m.api.held[method] = make(chan struct{})
				}
				tok, d := m.waiting()
				ctx := tg.ContextWithUserID(t.Context(), "user-1")
				start := time.Now()
				go m.h.makePreview(ctx, m.b, tok, d)
				synctest.Wait()
				go m.h.callback(ctx, m.b, pressed(cbImageCancel+tok))
				synctest.Wait()
				require.Equal(t, []string{"sendPhoto"}, m.api.methods(), "the tap waits")

				if tt.answered {
					close(photo)
				}
				time.Sleep(3 * replyBudget) // both are done
				synctest.Wait()

				calls := m.api.sent()
				tap := slices.IndexFunc(calls, func(c memoryCall) bool { return c.method == "answerCallbackQuery" })
				require.Positive(t, tap)
				require.Equal(t, tt.waits, calls[tap].at.Sub(start))
				require.Empty(t, m.sets.Calls())
				require.Empty(t, m.h.st.locks)
				_, active := m.h.st.peek(tok, lockUser)
				require.False(t, active, "cancelled")
			})
		})
	}
}
