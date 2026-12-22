package telegram

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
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
	d.stage, d.emoji, d.photo = stagePreview, "🔥", true
	h.st.prompted(tok, d)
	added := draft{owner: user, uniqueID: "u", setName: "s", undo: true, chat: user}
	undo := h.st.put(added)
	now = now.Add(draftTTL + time.Second)

	for _, row := range previewKeyboard(tok, d).InlineKeyboard {
		q := &models.CallbackQuery{ID: "cb", From: models.User{ID: user}, Data: row[0].CallbackData}
		h.callback(context.Background(), b, &models.Update{CallbackQuery: q})
		require.Equal(t, "answerCallbackQuery "+textDraftGone, <-calls, row[0].Text)
		require.Empty(t, calls, row[0].Text)
	}

	press := &models.CallbackQuery{ID: "cb", From: models.User{ID: user}, Data: draftKeyboard(undo, added).InlineKeyboard[0][0].CallbackData}
	h.callback(context.Background(), b, &models.Update{CallbackQuery: press})
	require.Equal(t, "answerCallbackQuery "+textActionGone, <-calls)
	require.Empty(t, calls)
}
