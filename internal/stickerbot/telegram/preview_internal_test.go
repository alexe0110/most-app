package telegram

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// A preview or an undo button left alone for longer than a draft lives does
// nothing.
func TestPreviewExpires(t *testing.T) {
	const user = 7
	calls := make(chan string, 8)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:] + " " + r.FormValue("text")
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`) // a failed write fails the call, and the test
	}))
	defer ts.Close()
	b, err := bot.New("1:A", bot.WithServerURL(ts.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	deps := Deps{Log: slog.New(slog.DiscardHandler)}
	h := &handlers{Deps: deps, st: newStores(func() time.Time { return now }), feedback: newFeedbackDesk(deps)}
	d := draft{owner: user, fileID: "f", image: true, chat: user, msg: 5}
	tok := h.st.beginImage(d)
	d.stage, d.emoji, d.photo = stagePreview, "🔥", stickerPhoto
	h.st.prompted(tok, d)
	mosaic := draft{
		owner: user, fileID: "m", image: true, chat: user, msg: 6, stage: stageMosaic, photo: mosaicPhoto,
		grid: stickerbot.Grid{Cols: 5, Rows: 4}, grids: stickerbot.Grids(800, 600), takes: stickerbot.UseFree,
	}
	mosaicTok := h.st.put(mosaic)
	added := draft{owner: user, uniqueID: "u", setName: "s", undo: true, chat: user}
	undo := h.st.put(added)
	now = now.Add(draftTTL + time.Second)

	for _, row := range slices.Concat(previewKeyboard(tok, d).InlineKeyboard, mosaicKeyboard(mosaicTok, mosaic, nil).InlineKeyboard) {
		q := &models.CallbackQuery{ID: "cb", From: models.User{ID: user}, Data: row[0].CallbackData}
		h.callback(tg.ContextWithUserID(t.Context(), "user-1"), b, &models.Update{CallbackQuery: q})
		require.Equal(t, "answerCallbackQuery "+toastDraftGone, <-calls, row[0].Text)
		require.Empty(t, calls, row[0].Text)
	}

	press := &models.CallbackQuery{ID: "cb", From: models.User{ID: user}, Data: draftKeyboard(undo, added).InlineKeyboard[0][0].CallbackData}
	h.callback(context.Background(), b, &models.Update{CallbackQuery: press})
	require.Equal(t, "answerCallbackQuery "+textActionGone, <-calls)
	require.Empty(t, calls)
}
