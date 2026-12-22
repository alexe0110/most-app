package telegram

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// albumMemory runs albums with real timers over a synctest clock.
type albumMemory struct {
	memoryEnv
	conv *stickerbottest.FileConverter
}

func newAlbumMemory(t *testing.T) albumMemory {
	conv := &stickerbottest.FileConverter{}
	return albumMemory{memoryEnvWith(t, conv), conv}
}

// send delivers photos from..to of user's group, the caption on the first.
func (m albumMemory) send(user int64, group string, from, to int, caption string) {
	ctx := tg.ContextWithUserID(context.Background(), fmt.Sprint(user))
	for n := from; n <= to; n++ {
		m.h.onAlbumPart(ctx, m.b, &models.Update{Message: &models.Message{
			ID: n, MediaGroupID: group, From: &models.User{ID: user}, Chat: models.Chat{ID: user}, Caption: caption,
			Photo: []models.PhotoSize{{FileID: fmt.Sprintf("f%d", n)}},
		}})
		caption = ""
	}
}

func (m albumMemory) tap(data string) {
	m.h.callback(tg.ContextWithUserID(context.Background(), fmt.Sprint(lockUser)), m.b, pressed(data))
}

// button is the data of a button on the current screen of lockUser's album.
func (m albumMemory) button(prefix, group string) string {
	a, _ := m.h.st.albums.Get(albumKey{lockUser, lockUser, group})
	return prefix + a.tok
}

// texts are what the bot showed: sent and edited messages.
func (m albumMemory) texts() []string {
	var out []string
	for _, c := range m.api.sent() {
		if c.method == "sendMessage" || c.method == "editMessageText" {
			out = append(out, c.text)
		}
	}
	return out
}

func (m albumMemory) lastText() string {
	texts := m.texts()
	return texts[len(texts)-1]
}

// takes makes each image take d to render.
func (m albumMemory) takes(d time.Duration, from, to int) {
	for n := from; n <= to; n++ {
		m.conv.On(fmt.Sprintf("f%d", n), func() error { time.Sleep(d); return nil })
	}
}

// Parts that keep coming put the end off, but not beyond the album's lifetime.
func TestAlbumEndsInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		for n := 1; n <= 10; n++ {
			m.send(lockUser, "g", n, n, "")
			require.Empty(t, m.texts())
			time.Sleep(time.Second)
		}
		synctest.Wait()
		require.Contains(t, m.lastText(), "10 картинок.")
	})
}

func TestAlbumProgress(t *testing.T) {
	const second, third = "⏳ Добавляю стикеры: 2 из 3…", "⏳ Добавляю стикеры: 3 из 3…"
	tests := []struct {
		name string
		held bool // edits get no answer
		want []string
		took time.Duration
	}{
		{"shown", false, []string{second, third, "✅ Добавил 3 стикера"}, 6 * time.Second},
		// The lost edit may still land, so the result is a message of its own.
		{"edits hang", true, []string{second, "✅ Добавил 3 стикера"}, 6 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newAlbumMemory(t)
				if tt.held {
					m.api.held["editMessageText"] = make(chan struct{})
				}
				m.takes(2*time.Second, 1, 3)
				m.send(lockUser, "g", 1, 3, "🔥")
				start := time.Now().Add(feedback.DefaultAlbumDebounce)
				time.Sleep(time.Minute)

				texts := m.texts()
				require.Equal(t, "⏳ Добавляю стикеры: 1 из 3…", texts[0])
				require.Len(t, texts, 1+len(tt.want))
				for i, want := range tt.want {
					require.Contains(t, texts[i+1], want)
				}
				calls := m.api.sent()
				last := calls[len(calls)-1]
				require.Equal(t, tt.took, last.at.Sub(start), "the progress does not slow the batch")
				if tt.held {
					require.Equal(t, "sendMessage", last.method)
					require.Contains(t, m.api.methods(), "deleteMessage")
				}
			})
		})
	}
}

// Telegram may ask for a pause; it is waited out if the batch still has time.
func TestAlbumPauses(t *testing.T) {
	tests := []struct {
		name  string
		pause time.Duration
		want  string
	}{
		{"fits", 30 * time.Second, "✅ Добавил 3 стикера"},
		{"does not fit", 80 * time.Second, "Не дошла очередь: 2. Telegram просит подождать 80 с."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newAlbumMemory(t)
				paused := false
				m.conv.On("f2", func() error {
					if paused {
						return nil
					}
					paused = true
					return &stickerbot.RateLimitedError{RetryAfter: tt.pause}
				})
				m.send(lockUser, "g", 1, 3, "🔥")
				time.Sleep(tg.HandlerTimeout)
				require.Contains(t, m.lastText(), tt.want)
			})
		})
	}
}

func TestAlbumOutOfTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.takes(30*time.Second, 1, 5)
		m.send(lockUser, "g", 1, 5, "🔥")
		time.Sleep(tg.HandlerTimeout)
		require.Contains(t, m.lastText(), "Добавил 3 из 5")
		require.Contains(t, m.lastText(), "Не дошла очередь: 2. Вышло время на обработку.")
	})
}

// A user's albums are added in turn, one waiting at most; the handlers that
// start them are free at once.
func TestAlbumsOfOneUserTakeTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.takes(5*time.Second, 1, 2)
		m.send(lockUser, "a", 1, 2, "")
		m.send(lockUser, "b", 3, 4, "")
		m.send(lockUser, "c", 5, 6, "")
		time.Sleep(feedback.DefaultAlbumDebounce)
		synctest.Wait()

		start := time.Now()
		for _, group := range []string{"a", "b", "c"} {
			m.tap(m.button(cbAlbumEmoji, group) + ":0")
			synctest.Wait()
		}
		require.Zero(t, time.Since(start), "no handler waits for a batch")
		require.Contains(t, m.texts(), textBatchWait)
		require.Contains(t, m.lastText(), textHaltQueue)

		time.Sleep(time.Minute)
		require.Equal(t, []string{"f1", "f2", "f3", "f4"}, m.conv.Rendered())
		m.tap(m.button(cbAlbumRetry, "c"))
		time.Sleep(time.Minute)
		require.Equal(t, []int{6}, m.sets.Sizes(), "the third is added later")
	})
}

func TestAlbumsOfTwoUsersAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.takes(time.Second, 1, 3)
		m.takes(time.Second, 11, 13)
		m.send(lockUser, "g", 1, 3, "🔥")
		m.send(8, "g", 11, 13, "😎")
		time.Sleep(time.Minute)
		require.Equal(t, []int{3, 3}, m.sets.Sizes())
		first := strings.Join(m.conv.Rendered()[:3], " ")
		require.Contains(t, first, "f1", "both get their turn: "+first)
		require.Contains(t, first, "f11", "both get their turn: "+first)
	})
}

// Deleting the data stops the running batch after its image and leaves nothing
// behind it.
func TestWipeDuringAlbum(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.takes(5*time.Second, 1, 4)
		m.send(lockUser, "g", 1, 4, "🔥")
		time.Sleep(100 * time.Millisecond)
		m.send(lockUser, "waits", 5, 6, "🔥")
		time.Sleep(feedback.DefaultAlbumDebounce + time.Second)
		stop := m.button(cbAlbumStop, "g")
		m.tap(cbWipeYes)
		require.Len(t, m.conv.Rendered(), 1, "the wipe came back after the image it waited for")
		time.Sleep(time.Minute)

		require.Len(t, m.conv.Rendered(), 1)
		require.Contains(t, m.texts(), textWiped)
		user := stickerbot.User{ID: "7", TgID: lockUser}
		page, err := m.h.Svc.PackPage(t.Context(), user, stickerbot.KindStickers, 1)
		require.NoError(t, err)
		require.Nil(t, page.Current)
		for _, tok := range []string{stop, m.button(cbAlbumRetry, "g")} {
			m.tap(tok)
		}
		require.Zero(t, m.h.st.albums.Len()+m.h.st.albumToks.Len()+m.h.st.asked.Len()+m.h.groups.Len())
		require.Len(t, m.conv.Rendered(), 1)
	})
}

// A forced shutdown ends a batch, and an album that ends after it starts none.
func TestAlbumShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		work, shutdown := context.WithCancel(tg.ContextWithUserID(context.Background(), "7"))
		m.takes(5*time.Second, 1, 2)
		var c collected
		for n := 1; n <= 4; n++ {
			c.add(albumPart{msg: n, fileID: fmt.Sprintf("f%d", n), emoji: []string{"🔥"}}, time.Now())
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.h.flushAlbum(work, m.b, albumKey{lockUser, lockUser, "g"}, c)
		}()
		time.Sleep(time.Second)
		shutdown()
		<-done
		require.Equal(t, []string{"f1"}, m.conv.Rendered())
		require.Contains(t, m.lastText(), "Не дошла очередь: 3.")

		calls := len(m.api.sent())
		m.h.flushAlbum(work, m.b, albumKey{lockUser, lockUser, "after"}, c)
		require.Len(t, m.api.sent(), calls, "nobody is left to answer")
		require.Len(t, m.conv.Rendered(), 1)
	})
}
