package converter

import (
	"context"
	"log/slog"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// SavedView shows the docs side of a saved PDF. Declared here, at the consumer; the
// docs adapter implements it.
type SavedView interface {
	// SendAlreadySaved shows the card of a document the user already has, under a
	// header that says so.
	SendAlreadySaved(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, id docsbot.DocumentID)
	// SendNotice answers a reply the converter does not own: the category picker
	// of a new document or an intake limit.
	SendNotice(ctx context.Context, b *bot.Bot, chatID int64, rep docsbot.Reply)
}

// ProblemReporter lets an error message offer «Сообщить о проблеме» without the
// converter knowing how feedback works. Declared here, at the consumer; the docs
// adapter implements it.
type ProblemReporter interface {
	// ReportButton is the button that starts a feedback about the failed scenario.
	ReportButton(scenario string) models.InlineKeyboardButton
}

// Deps are the collaborators of the converter. Problems is optional: without it
// errors carry no report button.
type Deps struct {
	Log      *slog.Logger
	Media    *admission.Budget
	Svc      *docsbot.Service
	Files    tg.FileDownloader
	Saved    SavedView
	Problems ProblemReporter
}

// Converter makes a PDF of an album and saves it. What its buttons act on is in
// memory, by the token in their data.
type Converter struct {
	log     *slog.Logger
	results *tokenMap[convResult]
	albums  *tokenMap[convAlbum]
	now     func() time.Time
	files   tg.FileDownloader
	media   *admission.Budget

	svc *docsbot.Service
	// docs shows what saving a result produced; the docs adapter owns that rendering.
	docs SavedView
	// problems adds the report button to error messages; may be nil.
	problems ProblemReporter
}

// New makes the converter.
func New(deps Deps) *Converter {
	if deps.Media == nil {
		deps.Media = admission.New(admission.DefaultSlots, deps.Log, nil)
	}
	return &Converter{
		log:      deps.Log,
		results:  newTokenMap[convResult](time.Now),
		albums:   newTokenMap[convAlbum](time.Now),
		now:      time.Now,
		files:    deps.Files,
		media:    deps.Media,
		svc:      deps.Svc,
		docs:     deps.Saved,
		problems: deps.Problems,
	}
}

// Register wires the converter's buttons onto b. mw runs before a press is handled.
func (c *Converter) Register(b *bot.Bot, mw ...bot.Middleware) {
	b.RegisterHandlerMatchFunc(ownsCallback, c.callback, mw...)
}

// callback handles a button press.
func (c *Converter) callback(ctx context.Context, b *bot.Bot, update *models.Update) {
	p := newPress(ctx, update.CallbackQuery)
	if !p.hasMsg { // too old a message for its token to be remembered
		c.out(b).Answer(ctx, p.queryID, tg.WithToast(toastOld))
		return
	}
	c.out(b).Answer(ctx, p.queryID)
	switch p.data.action {
	case actAlbum:
		c.onAlbum(ctx, b, p)
	case actSave:
		c.onSave(ctx, b, p)
	case actSkip:
		c.onSkip(ctx, b, p)
	}
}

// out is the one way this handler talks to Telegram's message API.
func (c *Converter) out(b *bot.Bot) tg.Sender { return tg.NewSender(b, c.log) }

// show puts text and the keyboard (nil for none) on message msgID by editing it.
// If the edit fails (the message is gone, too old, can't be edited) it sends a new
// message instead; either way it returns the id of the live message. An edit that
// changes nothing counts as success.
func (c *Converter) show(ctx context.Context, b *bot.Bot, chatID int64, msgID int, text string, kb *models.InlineKeyboardMarkup) int {
	out := c.out(b)
	if msgID > 0 {
		// An omitted keyboard keeps the old one, which is what a nil kb means here.
		var opts []tg.MsgOpt
		if kb != nil {
			opts = append(opts, tg.WithKeyboard(kb))
		}
		err := out.TryEdit(ctx, chatID, msgID, text, opts...)
		if err == nil {
			return msgID
		}
		out.LogFailure(ctx, slog.LevelWarn, "edit album message failed, sending a new one", err)
	}
	if id := out.Send(ctx, chatID, text, tg.WithKeyboard(kb)); id != 0 {
		return id
	}
	return msgID // both failed: the old message stays
}

// finish removes the progress message once the result is sent; if it can't be
// deleted it turns into a short "done" note without buttons.
func (c *Converter) finish(ctx context.Context, b *bot.Bot, chatID int64, msgID int) {
	if msgID == 0 {
		return
	}
	if err := c.out(b).TryDelete(ctx, chatID, msgID); err != nil {
		c.show(ctx, b, chatID, msgID, textDone, nil)
	}
}

// Scenarios named in the report button, so the team sees what failed.
const (
	scenarioAlbum = "convert_album"
	scenarioSave  = "convert_save"
)

// reportable adds a «Сообщить о проблеме» row under kb (nil: alone).
func (c *Converter) reportable(kb *models.InlineKeyboardMarkup, scenario string) *models.InlineKeyboardMarkup {
	if c.problems == nil {
		return kb
	}
	var rows [][]models.InlineKeyboardButton
	if kb != nil {
		rows = append(rows, kb.InlineKeyboard...)
	}
	rows = append(rows, []models.InlineKeyboardButton{c.problems.ReportButton(scenario)})
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// Reset discards what the buttons act on after all updates and album callbacks
// have returned.
func (c *Converter) Reset() {
	c.results.m.Clear()
	c.albums.m.Clear()
}
