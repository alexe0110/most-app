package telegram

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/platform/fileinfo"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// listTimeout bounds the upload of the list of fields.
const listTimeout = 30 * time.Second

// sendInfo sends the screen «О файле» once, with its buttons while the draft lives. The
// values come from the file: the screen escapes them, and without a preview Telegram
// does not open an address among them.
func (h *handlers) sendInfo(ctx context.Context, b *bot.Bot, t task, found toolsbot.Found) (sent, error) {
	note, cleans := "", h.Svc.Operations().Has(toolsbot.OpFileClean)
	if cleans {
		note = cleanRefusalNote(found.Refusal)
	}
	text, cut := fileinfo.Render(t.draft.files[0].title(), found.FileInfo, note)
	opts := []tg.MsgOpt{tg.WithHTML(), tg.WithoutPreview()}
	live := h.dialogs.holds(t.user, t.draft.token)
	if live {
		opts = append(opts, tg.WithKeyboard(infoKeyboard(t.draft.token, cleans && found.Refusal == nil)))
	}
	msg, err := h.out(b).Sender.TrySend(ctx, t.draft.chat, text, opts...) // its icons are ordinary emoji
	if err != nil && !tg.IsRefusal(err) {
		err = tg.PrivateAPIError("sendMessage", err)
	}
	return delivered(message{id: msg}, live, cut, err)
}

// sendFieldList sends every field as a text file after a screen that did not hold them
// all. The screen has been delivered, so a failure is only logged.
func (h *handlers) sendFieldList(ctx context.Context, b *bot.Bot, t task, found toolsbot.Found) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	title, out := t.draft.files[0].title(), h.out(b)
	doc := tg.Document{Name: fileinfo.ListName(title), Data: []byte(fileinfo.Plain(title, found.FileInfo))}
	_, err := out.TrySendDocument(ctx, t.draft.chat, doc, captionFieldList)
	out.LogFailure(ctx, slog.LevelWarn, "send field list", err)
}

// cleanRefusalNote is the line of the screen on why the file cannot be cleaned, "" when
// it can or the screen says so itself.
func cleanRefusalNote(refusal error) string {
	switch {
	case errors.Is(refusal, toolsbot.ErrOwnerPassword):
		return textOwnerPassword
	case errors.Is(refusal, toolsbot.ErrSigned):
		return textSigned
	}
	return ""
}
