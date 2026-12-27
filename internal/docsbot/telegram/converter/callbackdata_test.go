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
		{"save", "conv:sv:" + hexToken, callbackData{actSave, hexToken}, true, true},
		{"skip", "conv:skip:" + hexToken, callbackData{actSkip, hexToken}, true, true},
		{"no token", "conv:sv", callbackData{action: actSave}, true, true},
		{"an empty token", "conv:alb:", callbackData{action: actAlbum}, true, true},
		{"extra colons stay in the token", "conv:sv:a:b", callbackData{actSave, "a:b"}, true, true},
		{"the save of older messages", "conv:save:" + hexToken, callbackData{"save", hexToken}, true, false},
		{"a replacement", "conv:rpy:" + hexToken, callbackData{"rpy", hexToken}, true, false},
		{"bare prefix", "conv:", callbackData{}, true, false},
		{"empty", "", callbackData{}, false, false},
		{"docs prefix is not ours", "d:lb", callbackData{}, false, false},
		{"prefix without colon", "conv", callbackData{}, false, false},
		{"prefix is case sensitive", "Conv:sv:a", callbackData{}, false, false},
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

// Every button the converter makes is one that works, and its data fits Telegram's
// limit.
func TestButtons(t *testing.T) {
	t.Parallel()
	token := tg.NewToken()
	data := []string{AlbumCB(token)}
	for _, row := range resultKeyboard(token).InlineKeyboard {
		require.Len(t, row, 1, "one button per row")
		require.LessOrEqual(t, utf8.RuneCountInString(row[0].Text), 25, row[0].Text)
		data = append(data, row[0].CallbackData)
	}

	require.Equal(t, []string{"conv:alb:" + token, "conv:sv:" + token, "conv:skip:" + token}, data)
	for _, d := range data {
		require.LessOrEqual(t, len(d), 64, d)
		require.True(t, ownsCallback(&models.Update{CallbackQuery: &models.CallbackQuery{Data: d}}), d)
	}
}

func TestNewPress(t *testing.T) {
	t.Parallel()
	ctx := tg.ContextWithUserID(t.Context(), "u1")
	msg := &models.Message{ID: 7, Chat: models.Chat{ID: 100}}

	p := newPress(ctx, &models.CallbackQuery{
		ID: "q", From: models.User{ID: 42}, Data: "conv:sv:" + hexToken,
		Message: models.MaybeInaccessibleMessage{Message: msg},
	})
	require.Equal(t, press{
		queryID: "q", tgUser: 42, user: "u1", hasUser: true, chatID: 100, msgID: 7, hasMsg: true, msg: msg,
		data: callbackData{action: actSave, token: hexToken},
	}, p)

	p = newPress(t.Context(), &models.CallbackQuery{ID: "q", From: models.User{ID: 42}, Data: "conv:sv:x"})
	require.False(t, p.hasMsg, "a message Telegram no longer gives")
	require.False(t, p.hasUser, "no user from the auth middleware")
	require.Zero(t, p.chatID)
	require.Equal(t, actSave, p.data.action)
}
