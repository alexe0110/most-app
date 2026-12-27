package converter

import (
	"testing"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

const hexToken = "0123456789abcdef"

func TestParseCallback(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		data  string
		want  callbackData
		ok    bool // the converter's prefix
		works bool // a button that still does something
	}{
		{"album", "conv:alb:" + hexToken, callbackData{actAlbum, hexToken}, true, true},
		{"no token", "conv:alb", callbackData{action: actAlbum}, true, true},
		{"an empty token", "conv:alb:", callbackData{action: actAlbum}, true, true},
		{"extra colons stay in the token", "conv:alb:a:b", callbackData{actAlbum, "a:b"}, true, true},
		{"the save of older PDFs", "conv:sv:" + hexToken, callbackData{"sv", hexToken}, true, false},
		{"the refusal of older PDFs", "conv:skip:" + hexToken, callbackData{"skip", hexToken}, true, false},
		{"a replacement", "conv:rpy:" + hexToken, callbackData{"rpy", hexToken}, true, false},
		{"bare prefix", "conv:", callbackData{}, true, false},
		{"empty", "", callbackData{}, false, false},
		{"docs prefix is not ours", "d:lb", callbackData{}, false, false},
		{"prefix without colon", "conv", callbackData{}, false, false},
		{"prefix is case sensitive", "Conv:alb:a", callbackData{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseCallback(tt.data)

			require.Equal(t, tt.ok, ok)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.works, ownsCallback(&models.Update{CallbackQuery: &models.CallbackQuery{Data: tt.data}}))
		})
	}
	require.False(t, ownsCallback(&models.Update{}))
}

// The choice is the converter's button over the one its caller handles. The first one
// goes once the PDF is in the chat. The data fits Telegram's limit.
func TestChoiceKeyboard(t *testing.T) {
	t.Parallel()
	const each = "d:gpk:0190b3a0-0000-7000-8000-000000000000"
	token := tg.NewToken()

	kb := choiceKeyboard(token, each)

	require.Len(t, kb.InlineKeyboard, 2)
	require.Equal(t, kb.InlineKeyboard[1:], eachKeyboard(each).InlineKeyboard)
	for i, want := range []string{"conv:alb:" + token, each} {
		row := kb.InlineKeyboard[i]
		require.Len(t, row, 1, "one button per row")
		require.LessOrEqual(t, utf8.RuneCountInString(row[0].Text), 25, row[0].Text)
		require.Equal(t, want, row[0].CallbackData)
		require.LessOrEqual(t, len(want), 64, want)
		require.Equal(t, i == 0, ownsCallback(&models.Update{CallbackQuery: &models.CallbackQuery{Data: want}}), want)
	}
}

func TestNewPress(t *testing.T) {
	t.Parallel()
	ctx := tg.ContextWithUserID(t.Context(), "u1")
	msg := &models.Message{ID: 7, Chat: models.Chat{ID: 100}}

	p := newPress(ctx, &models.CallbackQuery{
		ID: "q", From: models.User{ID: 42}, Data: "conv:alb:" + hexToken,
		Message: models.MaybeInaccessibleMessage{Message: msg},
	})
	require.Equal(t, press{
		queryID: "q", tgUser: 42, user: "u1", hasUser: true, chatID: 100, msgID: 7, hasMsg: true,
		data: callbackData{action: actAlbum, token: hexToken},
	}, p)

	p = newPress(t.Context(), &models.CallbackQuery{ID: "q", From: models.User{ID: 42}, Data: "conv:alb:x"})
	require.False(t, p.hasMsg, "a message Telegram no longer gives")
	require.False(t, p.hasUser, "no user from the auth middleware")
	require.Zero(t, p.chatID)
	require.Equal(t, actAlbum, p.data.action)
}
