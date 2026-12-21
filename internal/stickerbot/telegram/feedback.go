package telegram

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

// Sources of a support request: where it started. They reach only the logs.
const (
	fbSourceCommand = "command" // /feedback
	fbSourcePayment = "payment" // /paysupport
)

// feedbackAlbumDebounce is how long after the last part a support album is
// sent: the wait of Most Files' albums. Stickers takes no albums of its own.
const feedbackAlbumDebounce = 1500 * time.Millisecond

// newFeedbackDesk is the support desk of the bot: the shared flow with the
// bot's texts and links. The fallback contact closes the texts of a request
// that did not reach the team, and only those.
func newFeedbackDesk(d Deps) *feedback.Desk {
	return feedback.New(feedback.Config{
		Chat: d.FeedbackChatID, Store: feedbackLinks{svc: d.Svc},
		CancelData: cbFeedbackCancel,
		After:      d.AlbumTimer, AlbumDebounce: feedbackAlbumDebounce,
		Log: d.Log, Now: time.Now,
		Texts: feedback.Texts{
			Prompt: textFeedbackPrompt, Cancel: btnCancel, Canceled: textFeedbackCanceled,
			Unavailable: fmt.Sprintf(textFeedbackUnavailable, d.Support),
			Unsupported: textFeedbackUnsupported, Limit: textFeedbackLimit,
			Sent: textFeedbackSent, Failed: fmt.Sprintf(textFeedbackFailed, d.Support),
			Header: textFeedbackHeader, NoValue: textFeedbackNoValue, Answer: textFeedbackAnswer,
			Delivered: textFeedbackDelivered, Blocked: textFeedbackBlocked,
			NotFound: textFeedbackNotFound, NotDelivered: textFeedbackNotDelivered,
		},
	})
}

// feedbackLinks keeps the desk's links in the domain: it implements feedback.Store.
type feedbackLinks struct{ svc *stickerbot.Service }

func (l feedbackLinks) CountSince(ctx context.Context, user string, since time.Time) (int, error) {
	return l.svc.CountFeedbackSince(ctx, stickerbot.UserID(user), since)
}

func (l feedbackLinks) Record(ctx context.Context, user string, chatID int64, msgIDs []int) error {
	return l.svc.RecordFeedback(ctx, stickerbot.UserID(user), chatID, msgIDs)
}

func (l feedbackLinks) Author(ctx context.Context, chatID int64, msgID int) (int64, error) {
	tgUser, err := l.svc.FeedbackAuthor(ctx, chatID, msgID)
	if errors.Is(err, stickerbot.ErrFeedbackNotFound) {
		return 0, feedback.ErrNotFound
	}
	return tgUser, err
}

// leavingFeedback ends the support mode of the user who sends a command that
// starts another flow.
func (h *handlers) leavingFeedback(fn bot.HandlerFunc) bot.HandlerFunc {
	return func(ctx context.Context, b *bot.Bot, u *models.Update) {
		if u.Message != nil && u.Message.From != nil {
			h.feedback.Drop(u.Message.From.ID)
		}
		fn(ctx, b, u)
	}
}

// feedbackCmd is /feedback.
func (h *handlers) feedbackCmd(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	if m.From == nil {
		return
	}
	h.st.dropPicks(m.From.ID)
	h.startFeedback(ctx, b, m.Chat.ID, m.From.ID, feedback.Entry{Source: fbSourceCommand, Context: textFeedbackFromCommand})
}

// startFeedback asks the user to write and arms the mode. The prompt takes
// over the user's next message, so a title wait ends: the user turned to support.
func (h *handlers) startFeedback(ctx context.Context, b *bot.Bot, chat, tgUser int64, e feedback.Entry) {
	if h.feedback.Enabled() {
		h.st.titles.Delete(tgUser)
	}
	h.feedback.Start(ctx, b, chat, tgUser, e)
}

// onFeedbackCancel leaves the support mode, from its prompt or the payment picker.
func (h *handlers) onFeedbackCancel(ctx context.Context, b *bot.Bot, q *models.CallbackQuery, _ string) {
	h.out(b).Answer(ctx, q.ID)
	h.st.dropPicks(q.From.ID)
	h.feedback.Cancel(ctx, b, q.From.ID, q.Message.Message)
}

// onFeedbackReply sends the team's reply to its author. A reply that answers no
// request is an ordinary message of the owner when the support chat is their
// private chat: it is handled as usual.
func (h *handlers) onFeedbackReply(ctx context.Context, b *bot.Bot, u *models.Update) {
	if h.feedback.Reply(ctx, b, u) {
		h.route(ctx, b, u)
	}
}

// route handles a message the way the handlers registered after the support
// ones would (Register): keep the two in sync.
func (h *handlers) route(ctx context.Context, b *bot.Bot, u *models.Update) {
	switch {
	case ownsSticker(u):
		h.onSticker(ctx, b, u)
	case ownsOtherMedia(u):
		h.onOtherMedia(ctx, b, u)
	case ownsImage(u):
		h.onImage(ctx, b, u)
	case ownsText(u):
		h.onText(ctx, b, u)
	}
}
