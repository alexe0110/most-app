package telegram

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

const never = time.Hour // longer than any test waits

// previewed is a draft with the preview of a mosaic on the screen, in message 5.
func previewed() draft {
	return draft{
		owner: lockUser, fileID: "f", image: true, stage: stageMosaic, chat: lockUser, msg: 5, photo: mosaicPhoto,
		grid: stickerbot.Grid{Cols: 3, Rows: 2}, grids: stickerbot.Grids(800, 600), width: 800, height: 600,
		takes: stickerbot.UseFree,
	}
}

// The mosaic is made and Telegram is slow to take what the bot says about it.
// Each message has a budget of its own, so one that hangs does not take the
// others along: above all the link.
func TestMosaicResultWhileTelegramHangs(t *testing.T) {
	d := previewed()
	done := fmt.Sprintf(textMosaicDone, d.grid)
	byHand := done + fmt.Sprintf(textMosaicByHand, d.grid.Rows, d.grid.Cols)
	const link, picture, drop = "editMessageCaption", "sendMessage", "deleteMessage"
	tests := []struct {
		name    string
		answers map[string]time.Duration // since the mosaic was made; at once if not named
		off     bool                     // STICKER_MOSAIC_MESSAGE=false
		plain   bool                     // the picture comes without its emoji
		took    time.Duration
		calls   []string
		text    string // the last one with the link
	}{
		{"nothing hangs", nil, false, false, 0, []string{link, picture}, done},
		{
			"the link", map[string]time.Duration{link: replyBudget + time.Second}, false, false,
			replyBudget + time.Second, []string{link, picture, link}, done,
		},
		{
			"the link, and there is no picture to send", map[string]time.Duration{link: replyBudget + time.Second}, true, false,
			replyBudget + time.Second, []string{link, link}, byHand,
		},
		{"the picture", map[string]time.Duration{picture: never}, false, false, replyBudget, []string{link, picture, link}, byHand},
		{
			"the picture without emoji and its deletion", map[string]time.Duration{picture: 8 * time.Second, drop: 16 * time.Second}, false, true,
			16 * time.Second, []string{link, picture, drop, link}, byHand,
		},
		{"everything", map[string]time.Duration{link: never, picture: never}, false, false, 3 * replyBudget, []string{link, picture, link}, byHand},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMemoryEnv(t)
				m.h.MosaicMessage, m.api.plain = !tt.off, tt.plain
				for method, after := range tt.answers {
					held := make(chan struct{})
					m.api.held[method] = held
					timer := time.AfterFunc(after, func() { close(held) })
					defer timer.Stop()
				}
				res := stickerbot.Mosaic{Pack: stickerbot.Pack{Kind: stickerbot.KindMosaic, Name: "s"}}
				for i := range d.grid.Tiles() {
					res.EmojiIDs = append(res.EmojiIDs, fmt.Sprint(i))
				}
				start := time.Now()

				m.h.showMosaic(t.Context(), m.b, d, res)

				require.Equal(t, tt.took, time.Since(start))
				require.Equal(t, tt.calls, m.api.methods())
				links := slices.DeleteFunc(m.api.sent(), func(c memoryCall) bool { return c.method != link })
				require.Equal(t, tt.text, links[len(links)-1].text)
			})
		})
	}
}

// Telegram holds the answer to «Сделать мозаику»: the user sees the status and
// may go on, and the mosaic is made no later than the reply budget.
func TestMakingAMosaicSurvivesAHeldAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemoryEnv(t)
		m.api.held["answerCallbackQuery"] = make(chan struct{})
		d := previewed()
		tok := m.h.st.beginImage(d)
		m.h.st.prompted(tok, d)

		go m.h.callback(tg.ContextWithUserID(t.Context(), "user-1"), m.b, pressed(cbMakeMosaic+revisionData(tok, d)))
		synctest.Wait()

		require.Equal(t, []string{"editMessageCaption", "answerCallbackQuery"}, m.api.methods())
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		unlock, free := m.h.st.lock(ctx, lockUser)
		require.True(t, free, "the dialogue does not wait for the answer")
		unlock()
		time.Sleep(replyBudget + time.Second)
		synctest.Wait()
		require.Equal(t, []int{d.grid.Tiles()}, m.sets.Sizes())
		sent := m.api.sent()
		require.True(t, strings.HasPrefix(sent[len(sent)-1].text, fmt.Sprintf(textMosaicDone, d.grid)))
		require.Empty(t, m.h.st.locks)
	})
}
