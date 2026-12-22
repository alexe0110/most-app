package tg

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

// TrySendSticker sends a sticker by file id, with the keyboard of WithKeyboard,
// and returns the message id.
func (s Sender) TrySendSticker(ctx context.Context, chatID int64, fileID string, opts ...MsgOpt) (int, error) {
	o := collect(opts)
	params := &bot.SendStickerParams{ChatID: chatID, Sticker: &models.InputFileString{Data: fileID}}
	if o.kb != nil {
		params.ReplyMarkup = o.kb
	}
	start := time.Now()
	msg, err := s.api.SendSticker(ctx, params)
	TraceAPI(ctx, s.log, "sendSticker", start)
	if err != nil {
		return 0, apiError("sendSticker", err)
	}
	if msg == nil {
		return 0, nil
	}
	return msg.ID, nil
}

// TrySendPhoto uploads a PNG as a photo with a caption, with the keyboard of
// WithKeyboard, and returns the message id. Telegram shows a photo without
// transparency and refuses extreme proportions.
func (s Sender) TrySendPhoto(ctx context.Context, chatID int64, png []byte, caption string, opts ...MsgOpt) (int, error) {
	o := collect(opts)
	params := &bot.SendPhotoParams{
		ChatID: chatID, Caption: caption, Photo: &models.InputFileUpload{Filename: "photo.png", Data: bytes.NewReader(png)},
	}
	if o.kb != nil {
		params.ReplyMarkup = o.kb
	}
	start := time.Now()
	msg, err := s.api.SendPhoto(ctx, params)
	TraceAPI(ctx, s.log, "sendPhoto", start)
	switch {
	case IsRefusal(err):
		return 0, apiError("sendPhoto", err)
	case err != nil:
		// The SDK quotes an answer it cannot decode: the caption and file ids.
		return 0, PrivateAPIError("sendPhoto", err)
	case msg == nil:
		return 0, nil
	}
	return msg.ID, nil
}

// IsRefusal reports an answer by which Telegram refused a call, a 4xx or a
// flood limit: it did nothing. After any other error it may have acted.
func IsRefusal(err error) bool {
	var limited *bot.TooManyRequestsError
	return IsBlocked(err) || errors.As(err, &limited) || errors.Is(err, bot.ErrorForbidden) || errors.Is(err, bot.ErrorBadRequest) ||
		errors.Is(err, bot.ErrorNotFound) || errors.Is(err, bot.ErrorConflict) || errors.Is(err, bot.ErrorUnauthorized)
}

// StarsInvoice is a one-time purchase in Telegram Stars (stars.Currency, no
// provider token, one price).
type StarsInvoice struct {
	Title, Description, Payload, Label string
	Amount                             int
	// StartParameter, if set, turns the Pay button of a forwarded copy into a
	// deep link to the bot with this /start parameter, so only the user the
	// invoice was sent to can pay it.
	StartParameter string
}

// TrySendStarsInvoice sends an invoice for Telegram Stars.
func (s Sender) TrySendStarsInvoice(ctx context.Context, chatID int64, inv StarsInvoice) error {
	start := time.Now()
	_, err := s.api.SendInvoice(ctx, &bot.SendInvoiceParams{
		ChatID: chatID, Title: inv.Title, Description: inv.Description, Payload: inv.Payload,
		Currency: stars.Currency, Prices: []models.LabeledPrice{{Label: inv.Label, Amount: inv.Amount}},
		StartParameter: inv.StartParameter,
	})
	TraceAPI(ctx, s.log, "sendInvoice", start)
	if err != nil {
		return apiError("sendInvoice", err)
	}
	return nil
}

// AnswerPreCheckout confirms (reason "") or refuses a payment about to be
// charged; Telegram waits for it up to 10 seconds. A failure is logged here.
func (s Sender) AnswerPreCheckout(ctx context.Context, queryID, reason string) {
	start := time.Now()
	_, err := s.api.AnswerPreCheckoutQuery(ctx, &bot.AnswerPreCheckoutQueryParams{
		PreCheckoutQueryID: queryID, OK: reason == "", ErrorMessage: reason,
	})
	TraceAPI(ctx, s.log, "answerPreCheckoutQuery", start)
	if err != nil {
		err = apiError("answerPreCheckoutQuery", err)
	}
	s.LogFailure(ctx, slog.LevelError, "answer pre-checkout query", err)
}
