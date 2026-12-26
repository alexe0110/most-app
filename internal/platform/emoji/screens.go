package emoji

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Screens is the way out for the text messages of a bot: a tg.Sender whose
// Send and Edit take a screen, an HTML text (whoever builds it escapes the
// values in it) and its keyboard, drawn with Most Emoji. The screen goes out in
// its plain form when custom emoji are off or Telegram refuses them. The other
// calls (Answer, Delete, ClearKeyboard, LogFailure, ...) are tg.Sender's own;
// SetKeyboard among them knows no plain form.
//
// kb is at most one keyboard. As with tg.WithKeyboard, an edit without one keeps
// the message's keyboard, and a nil one removes it.
type Screens struct {
	tg.Sender
	plain bool // custom emoji are off
}

// NewScreens makes Screens over out; custom false draws ordinary emoji from the start.
func NewScreens(out tg.Sender, custom bool) Screens { return Screens{Sender: out, plain: !custom} }

// Send posts a screen and returns the message id, 0 if it failed (logged here).
func (s Screens) Send(ctx context.Context, chatID int64, text string, kb ...*models.InlineKeyboardMarkup) int {
	id, err := s.TrySend(ctx, chatID, text, kb...)
	s.LogFailure(ctx, slog.LevelError, "send telegram message", err)
	return id
}

// TrySend is Send that returns the error instead of logging it.
func (s Screens) TrySend(ctx context.Context, chatID int64, text string, kb ...*models.InlineKeyboardMarkup) (int, error) {
	var id int
	err := s.draw(ctx, text, kb, func(text string, opts []tg.MsgOpt) (err error) {
		id, err = s.Sender.TrySend(ctx, chatID, text, opts...)
		return err
	})
	return id, err
}

// Edit turns a message into the screen; a failure is logged here.
func (s Screens) Edit(ctx context.Context, chatID int64, msgID int, text string, kb ...*models.InlineKeyboardMarkup) {
	s.LogFailure(ctx, slog.LevelError, "edit telegram message", s.TryEdit(ctx, chatID, msgID, text, kb...))
}

// TryEdit is Edit that returns the error instead of logging it; a message that
// already looks as asked is success.
func (s Screens) TryEdit(ctx context.Context, chatID int64, msgID int, text string, kb ...*models.InlineKeyboardMarkup) error {
	return s.draw(ctx, text, kb, func(text string, opts []tg.MsgOpt) error {
		return s.Sender.TryEdit(ctx, chatID, msgID, text, opts...)
	})
}

// draw makes the call with the screen. Only when Telegram refused it because of
// a custom emoji, so that nothing was delivered, it makes the call once more
// with the plain form; any other error may hide a delivered message.
func (s Screens) draw(ctx context.Context, text string, kb []*models.InlineKeyboardMarkup, call func(text string, opts []tg.MsgOpt) error) error {
	var markup *models.InlineKeyboardMarkup
	if len(kb) > 0 {
		markup = kb[0]
	}
	opts := func(markup *models.InlineKeyboardMarkup) []tg.MsgOpt {
		opts := []tg.MsgOpt{tg.WithHTML()}
		if strings.Contains(text, linkTag) {
			opts = append(opts, tg.WithoutPreview())
		}
		if len(kb) > 0 {
			opts = append(opts, tg.WithKeyboard(markup))
		}
		return opts
	}
	if !s.plain {
		err := call(text, opts(markup))
		if !emojiRefused(err) || !hasCustom(text, markup) {
			return err
		}
		s.LogFailure(ctx, slog.LevelWarn, "custom emoji refused, falling back to ordinary ones", err)
	}
	text, markup = PlainForm(text, markup)
	return call(text, opts(markup))
}

// linkTag starts a link in the text of a screen. Its links lead to the user's
// folders and to the bot's own pages: a preview of the page would only take
// room. Escaped text has no "<", so no title or query can match.
const linkTag = "<a href="

// emojiRefused reports Telegram's refusal of a message because of a custom
// emoji. The Bot API has no error code for it, only the description: a bad id in
// the text, the name of the button's field, or an emoji document it does not
// take (these messages carry no other document).
func emojiRefused(err error) bool {
	if !errors.Is(err, bot.ErrorBadRequest) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "invalid custom emoji identifier") ||
		strings.Contains(msg, "icon_custom_emoji_id") || strings.Contains(msg, "document_invalid")
}
