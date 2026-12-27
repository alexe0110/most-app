package converter

import (
	"bytes"
	"context"
	"fmt"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// convResult is a sent PDF waiting for the user's "save or just the file" choice.
// The file is already in Telegram: file holds the ids Telegram returned for it, so
// saving needs no upload.
type convResult struct {
	user docsbot.UserID
	file docsbot.IncomingFile
}

// sendPDF uploads the PDF with the save and do-nothing buttons. After an error that
// is not a refusal (tg.IsRefusal) the PDF may still have arrived. The choice is remembered only if Telegram echoes the stored
// file back; if it doesn't, the buttons are removed again, since they could not work.
func (c *Converter) sendPDF(ctx context.Context, b *bot.Bot, p press, name string, pdf fileop.Result) error {
	token := tg.NewToken()
	msg, err := b.SendDocument(ctx, &bot.SendDocumentParams{
		ChatID:      p.chatID,
		Document:    &models.InputFileUpload{Filename: name, Data: bytes.NewReader(pdf.Data)},
		Caption:     fmt.Sprintf(textResultPages, pdf.Pages, plural(pdf.Pages, pluralPageOne, pluralPageFew, pluralPageMany)),
		ReplyMarkup: resultKeyboard(token),
	})
	if tg.IsRefusal(err) {
		return tg.APIError("sendDocument", err)
	}
	if err != nil { // the SDK quotes an answer it cannot decode, with the ids and the caption of the file
		return tg.PrivateAPIError("sendDocument", err)
	}
	if msg == nil || msg.Document == nil {
		if msg != nil {
			c.out(b).ClearKeyboard(ctx, p.chatID, msg.ID)
		}
		return nil
	}
	c.results.put(token, p.tgUser, convResult{user: p.user, file: sentFile(msg.Document, name, pdf)})
	return nil
}

// sentFile describes a sent PDF for saving it later: the ids of doc, the copy
// Telegram has stored, and what the operation knows about the file.
func sentFile(doc *models.Document, name string, r fileop.Result) docsbot.IncomingFile {
	return docsbot.IncomingFile{
		Kind: docsbot.KindDocument, FileID: doc.FileID, FileUniqueID: doc.FileUniqueID,
		Title: docsbot.TrimExt(name), FileSize: doc.FileSize, MIME: doc.MimeType,
		PageCount: r.Pages,
	}
}

// resultKeyboard is the choice under a sent PDF.
func resultKeyboard(token string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: btnSavePDF, CallbackData: buttonData(actSave, token)}},
		{{Text: btnSkipResult, CallbackData: buttonData(actSkip, token)}},
	}}
}

// onSave stores the PDF as a new pending document and asks for its category:
// conv:sv:<token>.
func (c *Converter) onSave(ctx context.Context, b *bot.Bot, p press) {
	token := p.data.token
	res, ok := c.results.take(token, p.tgUser) // a double tap saves once
	if !ok {
		c.clearButtons(ctx, b, p)
		c.out(b).Send(ctx, p.chatID, textResultOld)
		return
	}
	file := res.file
	file.UserID = res.user
	rep, err := c.svc.Receive(ctx, file)
	if err != nil {
		c.log.ErrorContext(ctx, "save converted file", "err", err, "user_id", res.user)
		c.results.put(token, p.tgUser, res) // for another try
		// A second tap that came meanwhile has removed the buttons.
		c.out(b).SetKeyboard(ctx, p.chatID, p.msgID, resultKeyboard(token))
		c.out(b).Send(ctx, p.chatID, textError, tg.WithKeyboard(c.reportable(nil, scenarioSave)))
		return
	}
	c.clearButtons(ctx, b, p)
	if r, ok := rep.(docsbot.AlreadySaved); ok {
		c.docs.SendAlreadySaved(ctx, b, p.chatID, res.user, r.Doc.ID)
		return
	}
	c.docs.SendNotice(ctx, b, p.chatID, rep)
}

// onSkip keeps only the file: conv:skip:<token>.
func (c *Converter) onSkip(ctx context.Context, b *bot.Bot, p press) {
	_, ok := c.results.take(p.data.token, p.tgUser)
	c.clearButtons(ctx, b, p)
	if !ok {
		c.out(b).Send(ctx, p.chatID, textResultOld)
	}
}

// clearButtons removes the keyboard from the message a button was pressed on.
func (c *Converter) clearButtons(ctx context.Context, b *bot.Bot, p press) {
	c.out(b).ClearKeyboard(ctx, p.chatID, p.msgID)
}
