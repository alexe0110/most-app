package telegram_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Whatever Telegram limits, the user hears for how long in words, not «что-то
// пошло не так» or 28000 seconds.
func TestLongWait(t *testing.T) {
	tests := []struct {
		name string
		act  func(e *env, limited error)
	}{
		{"a download for a sticker", func(e *env, limited error) {
			e.files.Fail("Download", limited)
			e.photo("ph1", "🔥")
		}},
		{"a download for a preview", func(e *env, limited error) {
			e.files.Fail("Download", limited)
			e.photo("ph1", "")
			e.text("🔥")
		}},
		{"a download for a mosaic", func(e *env, limited error) {
			e.files.Fail("Download", limited)
			e.mosaicOf("ph1")
		}},
		{"a new pack", func(e *env, limited error) {
			e.sets.Fail("Create", limited)
			e.photo("ph1", "🔥")
		}},
		{"another grid of a mosaic", func(e *env, limited error) {
			preview := e.mosaicOf("ph1")
			e.files.Fail("Download", limited)
			e.press(preview.named(e.t, "8×6 · 48"))
		}},
		{"a mosaic being made", func(e *env, limited error) {
			preview := e.mosaicOf("ph1")
			e.sets.Fail("Create", limited)
			e.press(preview.named(e.t, makeIt))
		}},
		{"a sticker for an existing pack", func(e *env, limited error) {
			e.photo("ph1", "🔥")
			e.sets.Fail("Add", limited)
			e.photo("ph2", "🔥")
		}},
		{"a rename", func(e *env, limited error) {
			preview := e.previewed(e.ownPack(), "Псы")
			e.sets.Fail("SetTitle", limited)
			e.press(preview.named(e.t, "Сохранить"))
		}},
		{"a refund", func(e *env, limited error) {
			e.paid("ch1")
			e.pay.Fail("Refund", limited)
			e.textFrom(adminTg, "/refund ch1")
			require.False(e.t, e.repo.SettingsByUser[userID].ProUntil.IsZero(), "nothing is taken back")
		}},
	}
	for _, tt := range tests {
		for wait, want := range map[time.Duration]string{
			5 * time.Second: "5\u00a0секунд", 61 * time.Second: "2\u00a0минуты", 28000 * time.Second: "8\u00a0часов",
		} {
			t.Run(tt.name+", "+wait.String(), func(t *testing.T) {
				e := defaultEnv(t)

				tt.act(e, &stickerbot.RateLimitedError{RetryAfter: wait})

				require.Equal(t, "Telegram просит подождать "+want+". Потом попробуй ещё раз.", e.api.lastText(t).form["text"])
			})
		}
	}
}

// An album stopped by a long pause says how long it is, and keeps its retry.
func TestLongWait_album(t *testing.T) {
	e := defaultEnv(t)
	emoji := e.ready(3)
	e.files.Fail("Download", &stickerbot.RateLimitedError{RetryAfter: 28000 * time.Second})

	e.tap(emoji)

	result := e.api.lastText(t)
	require.Contains(t, result.form["text"], "Telegram просит подождать 8\u00a0часов.")
	require.Contains(t, result.form["text"], "Не дошла очередь: 3.")
	require.NotEmpty(t, result.button(t, "st:"))
}
