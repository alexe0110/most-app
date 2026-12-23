package telegram

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// «Остановить» works on a batch that still waits for its turn.
func TestAlbumStoppedWhileWaitingForItsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.takes(5*time.Second, 1, 2)
		m.send(lockUser, "a", 1, 2, "🔥")
		time.Sleep(100 * time.Millisecond)
		m.send(lockUser, "b", 3, 4, "🔥")
		time.Sleep(feedback.DefaultAlbumDebounce + time.Second)
		require.Equal(t, textBatchWait, m.lastText())

		m.tap(m.button(cbAlbumStop, "b"))
		synctest.Wait()
		require.Contains(t, m.lastText(), textHaltStopped, "without waiting for the first batch")

		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, []string{"f1", "f2"}, m.conv.Rendered())
		require.Empty(t, m.h.st.locks)
	})
}

func TestAlbumRetryAfterTimeRanOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.takes(30*time.Second, 1, 5)
		m.send(lockUser, "g", 1, 5, "🔥")
		time.Sleep(tg.HandlerTimeout)

		m.tap(m.button(cbAlbumRetry, "g"))
		time.Sleep(tg.HandlerTimeout)

		require.Contains(t, m.lastText(), "✅ Добавил 2\u00a0стикера")
		require.Equal(t, []string{"f1", "f2", "f3", "f4", "f5"}, m.conv.Rendered())
		require.Equal(t, 5, m.sets.Count("Upload"))
		require.Equal(t, []int{5}, m.sets.Sizes())
	})
}

// The buttons of a question and of a result live as long as a draft.
func TestAlbumScreensExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.conv.On("f4", func() error { return errors.New("boom") })
		m.send(lockUser, "asks", 1, 2, "")
		m.send(lockUser, "failed", 3, 4, "🔥")
		time.Sleep(time.Minute)
		synctest.Wait()
		ask, retry := m.button(cbAlbumEmoji, "asks")+":0", m.button(cbAlbumRetry, "failed")

		time.Sleep(draftTTL)
		m.tap(ask)
		m.tap(retry)
		m.h.onText(tg.ContextWithUserID(context.Background(), "7"), m.b, typedEmoji("🔥"))
		time.Sleep(time.Minute)
		synctest.Wait()

		require.Equal(t, []string{"f3", "f4"}, m.conv.Rendered())
		require.Equal(t, textNoDraft, m.lastText())
		require.Empty(t, m.h.st.locks)
	})
}

// A part that arrives while the collected ones wait for the dialogue lock is
// not lost and makes no second question.
func TestAlbumPartWhileTheAlbumWaitsForTheDialogue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.send(lockUser, "g", 1, 2, "")
		unlock, locked := m.h.st.lock(t.Context(), lockUser)
		require.True(t, locked)
		time.Sleep(2 * time.Second) // the first two are collected and wait
		go m.send(lockUser, "g", 3, 3, "")
		time.Sleep(2 * time.Second)

		unlock()
		time.Sleep(time.Minute)
		synctest.Wait()

		require.Equal(t, []string{askText(2), askText(3)}, m.texts())
		require.Empty(t, m.h.st.locks)
		require.Zero(t, m.h.groups.Len())
	})
}

// An image that comes while the question is being sent joins it.
func TestAlbumPartWhileTheQuestionIsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		gate := make(chan struct{})
		m.api.held["sendMessage"] = gate
		m.send(lockUser, "g", 1, 2, "")
		time.Sleep(2 * time.Second)
		go m.send(lockUser, "g", 3, 3, "")
		time.Sleep(2 * time.Second)

		close(gate)
		time.Sleep(time.Minute)
		synctest.Wait()

		require.Equal(t, []string{askText(2), askText(3)}, m.texts())
		require.Equal(t, "editMessageText", m.api.sent()[len(m.api.sent())-1].method)
	})
}

func TestAlbumDialogueBusyTooLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.send(lockUser, "g", 1, 2, "")
		unlock, locked := m.h.st.lock(t.Context(), lockUser)
		require.True(t, locked)
		time.Sleep(tg.HandlerTimeout + time.Minute)
		synctest.Wait()

		require.Equal(t, []string{textFailed}, m.texts())
		unlock()
		require.Empty(t, m.h.st.locks)
	})
}

// The batch ends while the dialogue is locked: the result waits for it as long
// as a tap may hold it, and without it offers no «Повторить».
func TestAlbumResultWhileTheDialogueIsBusy(t *testing.T) {
	tests := []struct {
		name       string
		held, down time.Duration // the dialogue is locked, the bot shuts down that long after; 0: it does not
		after      time.Duration // the result comes then
		retry      bool
	}{
		{"by a tap that waits for an image", time.Minute, 0, time.Minute, true},
		{"longer than a tap may last", 2 * resultWait, 0, 2*time.Second + resultWait, false},
		{"until the bot is shut down", 2 * resultWait, 30 * time.Second, 30 * time.Second, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newAlbumMemory(t)
				m.takes(5*time.Second, 1, 1)
				m.conv.On("f2", func() error { return errors.New("boom") })
				m.send(lockUser, "g", 1, 2, "")
				time.Sleep(2 * time.Second)
				a, _ := m.h.st.albums.Get(albumKey{lockUser, lockUser, "g"})
				work, shutDown := context.WithCancel(tg.ContextWithUserID(context.Background(), "7"))
				defer shutDown()
				go m.h.startAlbum(work, m.b, a, []string{"🔥"})()
				time.Sleep(3 * time.Second)
				unlock, locked := m.h.st.lock(t.Context(), lockUser)
				require.True(t, locked)
				start := time.Now()
				time.AfterFunc(tt.held, unlock)
				if tt.down > 0 {
					time.AfterFunc(tt.down, shutDown)
				}
				time.Sleep(3 * resultWait)
				synctest.Wait()

				require.Contains(t, m.lastText(), "Добавил 1 из 2")
				calls := m.api.sent()
				require.Equal(t, tt.after, calls[len(calls)-1].at.Sub(start))
				a, _ = m.h.st.albums.Get(a.key)
				if tt.retry {
					require.Contains(t, m.lastText(), "попробует ещё раз")
					require.Equal(t, albumFailed, a.stage)
				} else {
					require.NotContains(t, m.lastText(), "попробует ещё раз")
					require.Equal(t, albumDone, a.stage)
				}
				require.Empty(t, m.h.st.locks)
			})
		})
	}
}

// slowCheck holds the check of a file whose type is unknown.
type slowCheck struct {
	*stickerbottest.FileConverter
	d time.Duration
}

func (c slowCheck) Size(context.Context, []byte) (int, int, error) {
	time.Sleep(c.d)
	return 800, 600, nil
}

// The second image comes when the first one is known to be alone, but its
// question is not there yet: the album gets one question, about both.
func TestAlbumSecondImageBeforeTheQuestion(t *testing.T) {
	part := func(n int, label string) *models.Update {
		return &models.Update{Message: &models.Message{
			ID: n, MediaGroupID: "g", From: &models.User{ID: lockUser}, Chat: models.Chat{ID: lockUser},
			Document: &models.Document{FileID: fmt.Sprintf("f%d", n), MimeType: label},
		}}
	}
	tests := []struct {
		name  string
		label string        // of the files
		busy  time.Duration // the dialogue is locked that long, from the first part on
		check time.Duration
	}{
		{"the dialogue is busy", "image/png", 5 * time.Second, 0},
		{"the file is being checked", "", 0, 20 * time.Second},
		{"both", "", 5 * time.Second, 20 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				conv := &stickerbottest.FileConverter{}
				m := albumMemory{memoryEnvWith(t, slowCheck{conv, tt.check}), conv}
				ctx := tg.ContextWithUserID(context.Background(), "7")
				if tt.busy > 0 {
					unlock, locked := m.h.st.lock(ctx, lockUser)
					require.True(t, locked)
					time.AfterFunc(tt.busy, unlock)
				}
				go m.h.onAlbumPart(ctx, m.b, part(1, tt.label))
				time.Sleep(2 * time.Second)
				go m.h.onAlbumPart(ctx, m.b, part(2, tt.label))
				time.Sleep(time.Minute)
				synctest.Wait()

				require.Equal(t, []string{askText(2)}, m.texts())
				m.tap(m.button(cbAlbumEmoji, "g") + ":0")
				time.Sleep(time.Minute)
				synctest.Wait()
				require.Equal(t, []string{"f1", "f2"}, m.conv.Rendered())
				require.Empty(t, m.h.st.locks)
			})
		})
	}
}

// A panic in an edit of the progress is not the batch's: the images are added
// and the result comes.
func TestAlbumProgressPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newAlbumMemory(t)
		m.api.panics = "editMessageText"
		m.takes(time.Second, 1, 3)
		m.send(lockUser, "g", 1, 3, "🔥")
		time.Sleep(time.Minute)
		synctest.Wait()

		require.Equal(t, []int{3}, m.sets.Sizes())
		last := m.api.sent()[len(m.api.sent())-1]
		require.Equal(t, "sendMessage", last.method)
		require.Contains(t, last.text, "✅ Добавил 3\u00a0стикера")
	})
}
