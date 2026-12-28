package telegram

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// convert answers /convert, which once opened a dialogue: it opens none.
func (d *docs) convert(ctx context.Context, b *bot.Bot, u *models.Update) {
	d.sendConvertMoved(ctx, b, u.Message.Chat.ID)
}

// ownsRetired matches the buttons of the converter that no longer do anything. It is
// registered after the converter, which takes the working ones.
func ownsRetired(u *models.Update) bool {
	return u.CallbackQuery != nil && strings.HasPrefix(u.CallbackQuery.Data, converter.CallbackPrefix)
}

// onRetired answers a button of the converter that no longer does anything the way
// /convert is answered, and touches no document; one that was under the PDF of an
// album says how to save the file. The message loses its buttons, unless they include
// working ones.
func (d *docs) onRetired(ctx context.Context, b *bot.Bot, u *models.Update) {
	p := newPress(ctx, u.CallbackQuery)
	out := d.out(b)
	underPDF := choseAboutPDF(u.CallbackQuery.Data)
	if !p.hasMsg {
		toast := toastButtonGone
		if underPDF {
			toast = converter.ToastOld
		}
		out.Answer(ctx, p.queryID, tg.WithToast(toast))
		return
	}
	out.Answer(ctx, p.queryID)
	if !onLiveScreen(u.CallbackQuery.Data) {
		out.ClearKeyboard(ctx, p.chatID, p.msgID)
	}
	if underPDF {
		out.Send(ctx, p.chatID, textPDFButtonGone)
		return
	}
	d.sendConvertMoved(ctx, b, p.chatID)
}

// retiredAction is the action of an old button of the converter.
func retiredAction(data string) string {
	action, _, _ := strings.Cut(strings.TrimPrefix(data, converter.CallbackPrefix), ":")
	return action
}

// choseAboutPDF reports an old button under the PDF of an album: it saved the PDF or
// left it alone.
func choseAboutPDF(data string) bool {
	action := retiredAction(data)
	return action == "sv" || action == "skip"
}

// onLiveScreen reports whether an old button of the converter was one of the rows of
// a category picker or of a card's «Ещё»: without its keyboard the picker's document
// could not get a category.
func onLiveScreen(data string) bool {
	action := retiredAction(data)
	return action == "doc" || action == "i" // «Преобразовать» and its variants, «О файле»
}

// sendConvertMoved says that the converter is gone and, while Most Tools is
// configured, leads there.
func (d *docs) sendConvertMoved(ctx context.Context, b *bot.Bot, chatID int64) {
	out := d.out(b)
	if d.toolsBot == "" {
		out.Send(ctx, chatID, fmt.Sprintf(textConvertGone, emoji.File.Tag()))
		return
	}
	text, kb := renderTools(d.toolsBot, docsbot.ToolsFromConvert)
	if _, err := out.TrySend(ctx, chatID, text, kb); err != nil {
		out.LogFailure(ctx, slog.LevelError, "show the offer of the other bot", err)
		return
	}
	d.trackOffer(ctx, docsbot.ToolsFromConvert)
}
