package telegram_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

// rawAPI answers every call with body and status, recording the multipart form.
type rawAPI struct {
	mu     sync.Mutex
	method string
	status int
	body   string
	form   map[string]string
	files  map[string]string
}

func (a *rawAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseMultipartForm(1 << 20)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.method = r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	a.form, a.files = map[string]string{}, map[string]string{}
	for k, v := range r.Form {
		a.form[k] = v[0]
	}
	if r.MultipartForm != nil {
		for k, fs := range r.MultipartForm.File {
			f, _ := fs[0].Open()
			data, _ := io.ReadAll(f)
			a.files[k] = string(data)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.status)
	_, _ = io.WriteString(w, a.body)
}

func newRawAPI(t *testing.T, status int, body string) (*rawAPI, *bot.Bot) {
	t.Helper()
	a := &rawAPI{status: status, body: body}
	ts := httptest.NewServer(a)
	t.Cleanup(ts.Close)
	b, err := bot.New("123:ABC", bot.WithServerURL(ts.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	return a, b
}

func TestSetsCreateMosaicUploadsTiles(t *testing.T) {
	a, b := newRawAPI(t, 200, `{"ok":true,"result":true}`)
	sets := telegram.NewSets(b, slog.New(slog.DiscardHandler))
	err := sets.Create(t.Context(), stickerbot.NewSet{
		User: 7, Kind: stickerbot.KindMosaic, Name: "e1_by_bot", Title: "Мозаика",
		Stickers: []stickerbot.InputSticker{{PNG: []byte("t0"), Emoji: []string{"🧩"}}, {PNG: []byte("t1"), Emoji: []string{"🧩"}}},
	})
	require.NoError(t, err)
	require.Equal(t, "custom_emoji", a.form["sticker_type"])
	var stickers []models.InputSticker
	require.NoError(t, json.Unmarshal([]byte(a.form["stickers"]), &stickers))
	require.Len(t, stickers, 2)
	require.Equal(t, "attach://tile1", stickers[1].Sticker)
	require.Equal(t, "static", stickers[1].Format)
	require.Equal(t, map[string]string{"tile0": "t0", "tile1": "t1"}, a.files)
}

func TestSetsUploadAndAdd(t *testing.T) {
	a, b := newRawAPI(t, 200, `{"ok":true,"result":{"file_id":"F1"}}`)
	sets := telegram.NewSets(b, slog.New(slog.DiscardHandler))
	id, err := sets.Upload(t.Context(), 7, []byte("png"))
	require.NoError(t, err)
	require.Equal(t, "F1", id)
	require.Equal(t, "static", a.form["sticker_format"])
	require.Equal(t, "png", a.files["sticker"])

	a.body = `{"ok":true,"result":true}`
	require.NoError(t, sets.Add(t.Context(), 7, "s_by_bot", stickerbot.InputSticker{FileID: "F1", Emoji: []string{"😎"}}))
	var st models.InputSticker
	require.NoError(t, json.Unmarshal([]byte(a.form["sticker"]), &st))
	require.Equal(t, models.InputSticker{Sticker: "F1", Format: "static", EmojiList: []string{"😎"}}, st)
	require.Error(t, sets.Add(t.Context(), 7, "s_by_bot", stickerbot.InputSticker{PNG: []byte("x")}), "add takes uploaded files only")
}

func TestSetsChange(t *testing.T) {
	none := map[string]string{}
	tests := []struct {
		name, method string
		call         func(telegram.Sets) error
		form, files  map[string]string // the whole request: a field left out resets
	}{
		{
			"title", "setStickerSetTitle",
			func(s telegram.Sets) error { return s.SetTitle(t.Context(), "s_by_bot", "Коты @bot") },
			map[string]string{"name": "s_by_bot", "title": "Коты @bot"}, none,
		},
		{
			"sticker cover", "setStickerSetThumbnail",
			func(s telegram.Sets) error { return s.SetStickerCover(t.Context(), 7, "s_by_bot", []byte("png")) },
			map[string]string{"name": "s_by_bot", "user_id": "7", "format": "static"}, map[string]string{"thumbnail": "png"},
		},
		{
			"sticker cover reset", "setStickerSetThumbnail",
			func(s telegram.Sets) error { return s.SetStickerCover(t.Context(), 7, "s_by_bot", nil) },
			map[string]string{"name": "s_by_bot", "user_id": "7", "format": "static"}, none,
		},
		{
			"emoji cover", "setCustomEmojiStickerSetThumbnail",
			func(s telegram.Sets) error { return s.SetEmojiCover(t.Context(), "e_by_bot", "C1") },
			map[string]string{"name": "e_by_bot", "custom_emoji_id": "C1"}, none,
		},
		{
			"emoji cover reset", "setCustomEmojiStickerSetThumbnail",
			func(s telegram.Sets) error { return s.SetEmojiCover(t.Context(), "e_by_bot", "") },
			map[string]string{"name": "e_by_bot"}, none,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := newRawAPI(t, 200, `{"ok":true,"result":true}`)
			sets := telegram.NewSets(b, slog.New(slog.DiscardHandler))
			require.NoError(t, tt.call(sets))
			require.Equal(t, tt.method, a.method)
			require.Equal(t, tt.form, a.form)
			require.Equal(t, tt.files, a.files)

			a.status, a.body = 400, `{"ok":false,"error_code":400,"description":"Bad Request: STICKERSET_INVALID"}`
			require.ErrorIs(t, tt.call(sets), stickerbot.ErrSetGone)
		})
	}
}

// Simulated Bot API error responses follow the documented ok/error_code/
// description/parameters shape; the descriptions exercise our error mapping,
// and are not live captures. See https://core.telegram.org/bots/api#making-requests
// and https://core.telegram.org/bots/api#responseparameters.
func TestSetsErrorsBecomeDomainErrors(t *testing.T) {
	for _, tc := range []struct {
		desc string
		want error
	}{
		{"Bad Request: STICKERSET_INVALID", stickerbot.ErrSetGone},
		{"Bad Request: STICKERS_TOO_MUCH", stickerbot.ErrSetFull},
		{"Bad Request: sticker set name is already occupied", stickerbot.ErrNameTaken},
		{"Bad Request: STICKER_EMOJI_INVALID", stickerbot.ErrBadEmoji},
		{"Bad Request: invalid sticker emojis", stickerbot.ErrBadEmoji},
		{"Bad Request: STICKER_PNG_DIMENSIONS", stickerbot.ErrUnsupportedImage},
		{"Bad Request: STICKER_INVALID", stickerbot.ErrStickerGone},
	} {
		_, b := newRawAPI(t, 400, fmt.Sprintf(`{"ok":false,"error_code":400,"description":%q}`, tc.desc))
		sets := telegram.NewSets(b, slog.New(slog.DiscardHandler))
		err := sets.DeleteSet(t.Context(), "s")
		require.ErrorIs(t, err, tc.want, tc.desc)
		require.NotContains(t, err.Error(), "123:ABC")
	}

	_, b := newRawAPI(t, 400, `{"ok":false,"error_code":400,"description":"Bad Request: wrong file identifier/HTTP URL specified"}`)
	err := telegram.NewSets(b, slog.New(slog.DiscardHandler)).DeleteSticker(t.Context(), "F1")
	require.ErrorIs(t, err, stickerbot.ErrStickerGone, "a stale sticker, not a bad image")

	_, b = newRawAPI(t, 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`)
	_, err = telegram.NewSets(b, slog.New(slog.DiscardHandler)).Get(t.Context(), "s")
	var rl *stickerbot.RateLimitedError
	require.True(t, errors.As(err, &rl), "%v", err)
	require.Equal(t, 7.0, rl.RetryAfter.Seconds())

	// Any other refusal is still a refusal; a 5xx may come after Telegram acted.
	for _, tc := range []struct {
		status   int
		desc     string
		rejected bool
	}{
		{400, "Bad Request: something new", true},
		{403, "Forbidden: bot was blocked by the user", true},
		{500, "Internal Server Error", false},
	} {
		_, b = newRawAPI(t, tc.status, fmt.Sprintf(`{"ok":false,"error_code":%d,"description":%q}`, tc.status, tc.desc))
		err = telegram.NewSets(b, slog.New(slog.DiscardHandler)).DeleteSet(t.Context(), "s")
		require.Error(t, err)
		require.True(t, strings.HasPrefix(err.Error(), "deleteStickerSet"), err.Error())
		require.Equal(t, tc.rejected, errors.Is(err, stickerbot.ErrRejected), tc.desc)
	}
}

// The SDK quotes an answer it cannot decode, and the error goes to the log.
func TestSetsErrorsHideTheAnswer(t *testing.T) {
	const title = "Мамины рецепты"
	for _, body := range []string{
		"<html>" + title + "</html>",
		`{"ok":true,"result":{"name":"s_by_bot","title":"` + title,
		`{"ok":true,"result":"` + title + `"}`,
	} {
		_, b := newRawAPI(t, 200, body)
		_, err := telegram.NewSets(b, slog.New(slog.DiscardHandler)).Get(t.Context(), "s_by_bot")
		require.Error(t, err)
		require.NotContains(t, err.Error(), title)
		require.True(t, strings.HasPrefix(err.Error(), "getStickerSet"), err.Error())
		require.NotErrorIs(t, err, stickerbot.ErrRejected, "Telegram may have acted")
	}

	_, b := newRawAPI(t, 200, `{"ok":true,"result":true}`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := telegram.NewSets(b, slog.New(slog.DiscardHandler)).SetTitle(ctx, "s_by_bot", title)
	require.ErrorIs(t, err, context.Canceled)
	require.NotContains(t, err.Error(), "123:ABC")
}

func TestSetsGet(t *testing.T) {
	tests := []struct {
		name, body string
		want       stickerbot.Set
	}{
		{
			name: "custom emoji",
			body: `{"ok":true,"result":{"name":"e","title":"M","sticker_type":"custom_emoji","stickers":[{"file_id":"F1","file_unique_id":"U1","custom_emoji_id":"C1"},{"file_id":"F2","file_unique_id":"U2","custom_emoji_id":"C2"}]}}`,
			want: stickerbot.Set{Title: "M", Kind: stickerbot.KindMosaic, Stickers: []stickerbot.SetSticker{
				{FileID: "F1", UniqueID: "U1", CustomEmojiID: "C1"}, {FileID: "F2", UniqueID: "U2", CustomEmojiID: "C2"},
			}},
		},
		{
			name: "regular",
			body: `{"ok":true,"result":{"name":"s","title":"S","sticker_type":"regular","stickers":[{"file_id":"F1","file_unique_id":"U1"}]}}`,
			want: stickerbot.Set{Title: "S", Kind: stickerbot.KindStickers, Stickers: []stickerbot.SetSticker{{FileID: "F1", UniqueID: "U1"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, b := newRawAPI(t, 200, tt.body)
			set, err := telegram.NewSets(b, slog.New(slog.DiscardHandler)).Get(t.Context(), "x")
			require.NoError(t, err)
			require.Equal(t, tt.want, set)
		})
	}
}

func TestPaymentsRefund(t *testing.T) {
	a, b := newRawAPI(t, 200, `{"ok":true,"result":true}`)
	pay := telegram.NewPayments(b, slog.New(slog.DiscardHandler))
	require.NoError(t, pay.Refund(t.Context(), 7, "ch1"))
	require.Equal(t, "ch1", a.form["telegram_payment_charge_id"])

	a.status, a.body = 400, `{"ok":false,"error_code":400,"description":"Bad Request: CHARGE_ALREADY_REFUNDED"}`
	require.ErrorIs(t, pay.Refund(t.Context(), 7, "ch1"), stickerbot.ErrAlreadyRefunded)

	a.status, a.body = 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 90","parameters":{"retry_after":90}}`
	var limited *stickerbot.RateLimitedError
	require.ErrorAs(t, pay.Refund(t.Context(), 7, "ch1"), &limited)
	require.Equal(t, 90*time.Second, limited.RetryAfter)
}

// downloads fails every download with err.
type downloads struct{ err error }

func (d downloads) Download(context.Context, string) ([]byte, string, error) { return nil, "", d.err }

func TestFilesErrorsBecomeDomainErrors(t *testing.T) {
	boom := errors.New("connection reset")
	limited := &bot.TooManyRequestsError{Message: "Too Many Requests", RetryAfter: 28000}
	tests := []struct {
		name string
		err  error
		want error // by errors.Is
		wait time.Duration
	}{
		{name: "too large", err: fmt.Errorf("get file: %w", tg.ErrFileTooLarge), want: stickerbot.ErrFileTooLarge},
		{name: "rate limited", err: fmt.Errorf("get file: %w", limited), wait: 28000 * time.Second},
		{name: "any other", err: boom, want: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := telegram.Files{D: downloads{tt.err}}.Download(t.Context(), "f")

			require.Error(t, err)
			var rl *stickerbot.RateLimitedError
			require.Equal(t, tt.wait > 0, errors.As(err, &rl))
			if tt.want != nil {
				require.ErrorIs(t, err, tt.want)
			} else {
				require.Equal(t, tt.wait, rl.RetryAfter)
			}
		})
	}
}
