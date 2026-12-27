package emoji

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// sentID is the message id the fake API gives every sent message.
const sentID = 777

// faultDropped is a scripted fault: the connection closes without an answer.
const faultDropped = "dropped connection"

// Telegram's refusals of a message because of a custom emoji.
var (
	badEmojiInText   = apiFault(http.StatusBadRequest, "Bad Request: invalid custom emoji identifier specified")
	badEmojiOnButton = apiFault(http.StatusBadRequest, `Bad Request: can't parse inline keyboard button: field "icon_custom_emoji_id" must be a valid Number`)
)

// apiFault is the response body of a failed Bot API call.
func apiFault(code int, description string) string {
	body, _ := json.Marshal(map[string]any{"ok": false, "error_code": code, "description": description}) // strings and numbers always marshal
	return string(body)
}

// api is the Bot API without a network: it answers each call with the next scripted
// fault, and when there is none left, with success.
type api struct {
	faults []string
	tries  []url.Values
}

func newBot(t *testing.T) (*bot.Bot, *api) {
	t.Helper()
	a := &api{}
	b, err := bot.New("123:abc", bot.WithSkipGetMe(), bot.WithHTTPClient(0, a))
	require.NoError(t, err)
	return b, a
}

func (a *api) script(faults ...string) { a.faults = faults }

func (a *api) attempts() []url.Values { return a.tries }

func (a *api) Do(r *http.Request) (*http.Response, error) {
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return nil, err
	}
	a.tries = append(a.tries, r.Form)
	body := `{"ok":true,"result":{"message_id":` + strconv.Itoa(sentID) + `}}`
	if len(a.faults) > 0 {
		body, a.faults = a.faults[0], a.faults[1:]
	}
	if body == faultDropped {
		return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: io.ErrUnexpectedEOF}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// iconButton is a keyboard with one button under a custom emoji.
func iconButton() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: "Написать", CallbackData: "d:fb:s", IconCustomEmojiID: Chat.On(models.InlineKeyboardButton{}).IconCustomEmojiID},
	}}}
}

// Only a definite refusal because of a custom emoji is worth a second call, and
// only one; after any other error the message may be delivered already.
func TestScreens_plainRetry(t *testing.T) {
	const plainText, plainLabel = "🔔 Полис", "💬 Написать"
	tests := []struct {
		name      string
		faults    []string
		noEmoji   bool // the screen carries no custom emoji
		wantTries int
		wantErr   func(error) bool // nil: success
		wantLogs  []string         // levels of what Send and Edit log
	}{
		{name: "accepted", wantTries: 1},
		{name: "bad id in the text", faults: []string{badEmojiInText}, wantTries: 2, wantLogs: []string{"WARN"}},
		{name: "bad id on a button", faults: []string{badEmojiOnButton}, wantTries: 2, wantLogs: []string{"WARN"}},
		{name: "emoji document refused", faults: []string{apiFault(400, "Bad Request: DOCUMENT_INVALID")}, wantTries: 2, wantLogs: []string{"WARN"}},
		{name: "the plain form is refused too", faults: []string{badEmojiInText, badEmojiInText, badEmojiInText}, wantTries: 2,
			wantErr: isBadRequest, wantLogs: []string{"WARN", "ERROR"}},
		{name: "blocked before the plain form", faults: []string{badEmojiInText, apiFault(403, "Forbidden: bot was blocked by the user")}, wantTries: 2,
			wantErr: tg.IsBlocked, wantLogs: []string{"WARN", "INFO"}},
		{name: "no custom emoji to blame", faults: []string{apiFault(400, "Bad Request: DOCUMENT_INVALID")}, noEmoji: true, wantTries: 1,
			wantErr: isBadRequest, wantLogs: []string{"ERROR"}},
		{name: "another bad request", faults: []string{apiFault(400, "Bad Request: can't parse entities: unclosed start tag")}, wantTries: 1,
			wantErr: isBadRequest, wantLogs: []string{"ERROR"}},
		{name: "message gone", faults: []string{apiFault(400, "Bad Request: message to edit not found")}, wantTries: 1,
			wantErr: tg.IsMessageGone, wantLogs: []string{"ERROR"}},
		{name: "blocked", faults: []string{apiFault(403, "Forbidden: invalid custom emoji identifier")}, wantTries: 1,
			wantErr: tg.IsBlocked, wantLogs: []string{"INFO"}},
		{name: "rate limit", faults: []string{apiFault(429, "Too Many Requests: invalid custom emoji identifier")}, wantTries: 1,
			wantErr: isRateLimit, wantLogs: []string{"ERROR"}},
		{name: "server error", faults: []string{apiFault(500, "Internal Server Error: invalid custom emoji identifier")}, wantTries: 1,
			wantErr: isUnknownOutcome, wantLogs: []string{"ERROR"}},
		{name: "answer that is no JSON", faults: []string{"invalid custom emoji identifier"}, wantTries: 1,
			wantErr: isUnknownOutcome, wantLogs: []string{"ERROR"}},
		{name: "connection lost", faults: []string{faultDropped}, wantTries: 1,
			wantErr: isUnknownOutcome, wantLogs: []string{"ERROR"}},
	}
	calls := []struct {
		name string
		try  func(context.Context, Screens, string, *models.InlineKeyboardMarkup) error
		do   func(context.Context, Screens, string, *models.InlineKeyboardMarkup)
	}{
		{"send", func(ctx context.Context, s Screens, text string, kb *models.InlineKeyboardMarkup) error {
			id, err := s.TrySend(ctx, 100, text, kb)
			if err == nil && id != sentID {
				return errors.New("the message id is lost")
			}
			return err
		}, func(ctx context.Context, s Screens, text string, kb *models.InlineKeyboardMarkup) {
			s.Send(ctx, 100, text, kb)
		}},
		{"edit", func(ctx context.Context, s Screens, text string, kb *models.InlineKeyboardMarkup) error {
			return s.TryEdit(ctx, 100, 7, text, kb)
		}, func(ctx context.Context, s Screens, text string, kb *models.InlineKeyboardMarkup) {
			s.Edit(ctx, 100, 7, text, kb)
		}},
	}
	for _, call := range calls {
		for _, tt := range tests {
			t.Run(call.name+"/"+tt.name, func(t *testing.T) {
				b, sent := newBot(t)
				var logs bytes.Buffer
				out := NewScreens(tg.NewSender(b, slog.New(slog.NewJSONHandler(&logs, nil))), true)
				text, kb := Bell.Tag()+" Полис", iconButton()
				if tt.noEmoji {
					text, kb = "Полис", nil
				}

				sent.script(tt.faults...)
				err := call.try(t.Context(), out, text, kb)

				if tt.wantErr == nil {
					require.NoError(t, err)
				} else {
					require.Error(t, err)
					require.True(t, tt.wantErr(err), err)
				}
				tries := sent.attempts()
				require.Len(t, tries, tt.wantTries)
				require.Equal(t, text, tries[0].Get("text"))
				if tt.wantTries == 2 {
					require.Equal(t, plainText, tries[1].Get("text"))
					require.Equal(t, "HTML", tries[1].Get("parse_mode"))
					require.Contains(t, tries[1].Get("reply_markup"), `"text":"`+plainLabel+`"`)
					require.NotContains(t, tries[1].Get("reply_markup"), "icon_custom_emoji_id")
				}
				require.Equal(t, max(tt.wantTries-1, 0), strings.Count(logs.String(), "\n"), "only the first refusal is logged, the caller owns the error")

				logs.Reset()
				sent.script(tt.faults...)
				call.do(t.Context(), out, text, kb)

				require.Len(t, sent.attempts(), 2*tt.wantTries)
				require.Equal(t, len(tt.wantLogs), strings.Count(logs.String(), "\n"), logs.String())
				for _, level := range tt.wantLogs {
					require.Equal(t, 1, strings.Count(logs.String(), `"level":"`+level+`"`), logs.String())
				}
			})
		}
	}
}

func isBadRequest(err error) bool { return errors.Is(err, bot.ErrorBadRequest) }

func isRateLimit(err error) bool {
	var limited *bot.TooManyRequestsError
	return errors.As(err, &limited)
}

func isUnknownOutcome(err error) bool { return !tg.IsRefusal(err) }

func TestScreens_unchangedEditIsSuccess(t *testing.T) {
	b, sent := newBot(t)
	out := NewScreens(tg.NewSender(b, slog.New(slog.DiscardHandler)), true)
	unchanged := apiFault(http.StatusBadRequest, "Bad Request: message is not modified")
	for _, faults := range [][]string{{unchanged}, {badEmojiInText, unchanged}} {
		before := len(sent.attempts())
		sent.script(faults...)

		require.NoError(t, out.TryEdit(t.Context(), 100, 7, Bell.Tag()))
		require.Len(t, sent.attempts(), before+len(faults))
	}
}

// An edit without a keyboard says nothing about it, and one with a nil keyboard
// removes it, in both forms of the screen.
func TestScreens_keyboardOfAnEdit(t *testing.T) {
	tests := []struct {
		name string
		kb   []*models.InlineKeyboardMarkup
		want string // reply_markup, "" when the request has none
	}{
		{"none given", nil, ""},
		{"nil removes", []*models.InlineKeyboardMarkup{nil}, `{"inline_keyboard":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, customEmoji := range []bool{true, false} {
				b, sent := newBot(t)
				if customEmoji {
					sent.script(badEmojiInText)
				}

				NewScreens(tg.NewSender(b, slog.New(slog.DiscardHandler)), customEmoji).Edit(t.Context(), 100, 7, Bell.Tag(), tt.kb...)

				require.NotEmpty(t, sent.attempts())
				for _, try := range sent.attempts() {
					require.Equal(t, tt.want != "", try.Has("reply_markup"))
					require.Equal(t, tt.want, try.Get("reply_markup"))
				}
			}
		})
	}
}
