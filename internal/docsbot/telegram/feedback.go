package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Second segment of the feedback button data: where the request starts.
const (
	fbSettings = "s" // d:fb:s
	fbHelp     = "h" // d:fb:h
	fbError    = "e" // d:fb:e:<scenario>:<unix time of the error>
)

// feedbackCancelData is the data of the prompt's cancel button, drawn by the desk.
const feedbackCancelData = cbPrefix + actFeedbackCancel

// scenarioPattern is what a scenario slug may look like. The data comes from our
// own buttons; the check keeps a stale or odd button from putting text into the
// message the team reads.
var scenarioPattern = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// newFeedbackDesk is the support desk of the bot: the shared flow with the
// bot's texts, links and events. after is the timer of the document albums, so
// one test hook drives both.
func newFeedbackDesk(svc *docsbot.Service, chat int64, after tg.AfterFunc, log *slog.Logger) *feedback.Desk {
	return feedback.New(feedback.Config{
		Chat: chat, Store: feedbackLinks{svc: svc}, Tracker: feedbackLinks{svc: svc},
		CancelData: feedbackCancelData,
		After:      feedback.AfterFunc(after), Log: log, Now: time.Now,
		Texts: feedback.Texts{
			Prompt: textFeedbackPrompt, Cancel: btnCancel, Canceled: textFeedbackCanceled,
			Unavailable: textFeedbackUnavailable, Unsupported: textFeedbackUnsupported, Limit: textFeedbackLimit,
			Sent: textFeedbackSent, Failed: textFeedbackFailed,
			Header: textFeedbackHeader, NoValue: textFeedbackNoValue, Answer: textFeedbackAnswer,
			Delivered: textFeedbackDelivered, Blocked: textFeedbackBlocked,
			NotFound: textFeedbackNotFound, NotDelivered: textFeedbackNotDelivered,
		},
	})
}

// feedbackLinks keeps the desk's links and events in the domain: it implements
// feedback.Store and feedback.Tracker.
type feedbackLinks struct{ svc *docsbot.Service }

func (l feedbackLinks) CountSince(ctx context.Context, user string, since time.Time) (int, error) {
	return l.svc.CountFeedbackSince(ctx, docsbot.UserID(user), since)
}

func (l feedbackLinks) Record(ctx context.Context, user string, chatID int64, msgIDs []int) error {
	return l.svc.RecordFeedback(ctx, docsbot.UserID(user), chatID, msgIDs)
}

func (l feedbackLinks) Author(ctx context.Context, chatID int64, msgID int) (int64, error) {
	tgUser, err := l.svc.FeedbackAuthor(ctx, chatID, msgID)
	if errors.Is(err, docsbot.ErrFeedbackNotFound) {
		return 0, feedback.ErrNotFound
	}
	return tgUser, err
}

// FeedbackSent tracks the source only, never the text.
func (l feedbackLinks) FeedbackSent(ctx context.Context, user, source string) {
	l.svc.Track(ctx, docsbot.UserID(user), docsbot.EventFeedbackSent, docsbot.EventProps{Source: source})
}

// ReportButton is the «Сообщить о проблеме» button under an error of the given
// scenario. It implements converter.ProblemReporter.
func (d *docs) ReportButton(scenario string) models.InlineKeyboardButton {
	if !scenarioPattern.MatchString(scenario) {
		scenario = "" // keeps the data within Telegram's 64 bytes whatever the caller passes
	}
	return models.InlineKeyboardButton{
		Text:         btnReportProblem,
		CallbackData: docCB(actFeedback, "", fbError, scenario, strconv.FormatInt(time.Now().Unix(), 10)),
	}
}

// DropFeedback leaves the feedback mode of the user. It implements
// converter.ProblemReporter: /convert ends it like the docs commands do.
func (d *docs) DropFeedback(tgUser int64) { d.feedback.Drop(tgUser) }

// problemKeyboard is the keyboard of an error message: the report button alone.
func (d *docs) problemKeyboard(scenario string) *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{d.ReportButton(scenario)}}}
}

// leavingFeedback ends the feedback mode of the user who sends a command.
func (d *docs) leavingFeedback(h bot.HandlerFunc) bot.HandlerFunc {
	return func(ctx context.Context, b *bot.Bot, u *models.Update) {
		if u.Message != nil && u.Message.From != nil {
			d.DropFeedback(u.Message.From.ID)
		}
		h(ctx, b, u)
	}
}

// feedbackCmd is /feedback.
func (d *docs) feedbackCmd(ctx context.Context, b *bot.Bot, u *models.Update) {
	if u.Message == nil || u.Message.From == nil {
		return
	}
	entry := feedback.Entry{Source: string(docsbot.FeedbackCommand), Context: textFeedbackFromCommand}
	d.startFeedback(ctx, b, u.Message.Chat.ID, u.Message.From.ID, entry)
}

// feedbackButton starts feedback from a screen: fbSettings or fbHelp.
func feedbackButton(from string) models.InlineKeyboardButton {
	return emoji.Chat.On(models.InlineKeyboardButton{Text: btnFeedback, CallbackData: docCB(actFeedback, "", from)})
}

// onFeedbackButton starts feedback from the button of the settings or the help,
// or from the one under an error: d:fb:s, d:fb:h or d:fb:e:<scenario>:<unix>.
func (d *docs) onFeedbackButton(ctx context.Context, b *bot.Bot, p press) {
	entry := feedback.Entry{Source: string(docsbot.FeedbackSettings), Context: textFeedbackFromSettings}
	if args := p.data.args; len(args) > 0 {
		switch args[0] {
		case fbHelp:
			entry = feedback.Entry{Source: string(docsbot.FeedbackHelp), Context: textFeedbackFromHelp}
		case fbError:
			entry = errorEntry(args[1:])
		}
	}
	// The chat of a private conversation has the id of its user.
	d.startFeedback(ctx, b, p.tgUser, p.tgUser, entry)
}

// errorEntry reads the scenario and the time of an error button; what does not
// parse is left out of the header.
func errorEntry(args []string) feedback.Entry {
	scenario := textFeedbackNoValue
	if len(args) > 0 && scenarioPattern.MatchString(args[0]) {
		scenario = args[0]
	}
	where := fmt.Sprintf(textFeedbackFromError, scenario)
	if len(args) > 1 {
		if sec, err := strconv.ParseInt(args[1], 10, 64); err == nil && sec > 0 {
			where = fmt.Sprintf(textFeedbackFromErrorAt, scenario, time.Unix(sec, 0).UTC().Format(time.DateTime))
		}
	}
	return feedback.Entry{Source: string(docsbot.FeedbackError), Context: where}
}

// startFeedback asks the user to write and arms the mode.
func (d *docs) startFeedback(ctx context.Context, b *bot.Bot, chatID, tgUser int64, entry feedback.Entry) {
	if d.feedback.Enabled() {
		// The prompt takes over the user's next message: end the other dialogues
		// that would claim it (a delete confirmation, a rename).
		d.confirms.Delete(tgUser)
		user, known := userID(ctx)
		if e, ok := d.renames.Take(tgUser); ok && known {
			d.restoreCard(ctx, b, user, e.at(), e.id)
		}
	}
	d.feedback.Start(ctx, b, chatID, tgUser, entry)
}

// onFeedbackCancel leaves the feedback mode.
func (d *docs) onFeedbackCancel(ctx context.Context, b *bot.Bot, p press) {
	d.feedback.Cancel(ctx, b, p.tgUser, p.msg)
}

// onFeedbackReply sends the team's reply to its author. A reply that answers no
// request is an ordinary message of the owner when the feedback chat is their
// private chat: it is handled as usual.
func (d *docs) onFeedbackReply(ctx context.Context, b *bot.Bot, u *models.Update) {
	if d.feedback.Reply(ctx, b, u) {
		d.route(ctx, b, u)
	}
}
