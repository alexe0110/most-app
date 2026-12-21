package feedback

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// sendTimeout bounds one request: the limit check, the header, the copies and
// the record. An album flush runs outside the update's deadline.
const sendTimeout = 30 * time.Second

// errLimit means the user made MaxPerHour requests within the last hour.
var errLimit = errors.New("feedback limit reached")

// request is a message of the user on its way to the team.
type request struct {
	user   string // the bot's internal user id
	from   *models.User
	chatID int64 // the user's chat
	ids    []int // the user's messages to copy, ascending
	entry  Entry
}

// checkLimit fails with errLimit when the user has already made MaxPerHour
// requests within the last hour. It runs before anything is sent to the support
// chat, so a refused request costs nothing there.
func (d *Desk) checkLimit(ctx context.Context, user string) error {
	n, err := d.store.CountSince(ctx, user, d.now().Add(-limitWindow))
	if err != nil {
		return fmt.Errorf("count feedback: %w", err)
	}
	if n >= MaxPerHour {
		return errLimit
	}
	return nil
}

// send copies the user's messages to the support chat under a header and
// records which messages there belong to the user. What reached the chat is
// recorded even if a later step failed: a reply to it must still find the user,
// and the limit must see it. Nothing the user wrote is logged.
func (d *Desk) send(ctx context.Context, b *bot.Bot, req request) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	out := d.out(b)
	if req.entry.promptMsgID != 0 {
		out.ClearKeyboard(ctx, req.chatID, req.entry.promptMsgID)
	}

	err := d.checkLimit(ctx, req.user)
	if errors.Is(err, errLimit) {
		out.Send(ctx, req.chatID, d.texts.Limit)
		return
	}
	if err == nil {
		var delivered []int
		delivered, err = d.deliver(ctx, out, req)
		if len(delivered) > 0 {
			// The team has the message either way: a lost link only costs the reply
			// route, so it is logged and does not turn a delivered request into a failure.
			if rerr := d.store.Record(ctx, req.user, d.chat, delivered); rerr != nil {
				d.log.ErrorContext(ctx, "record feedback", "err", rerr, "user_id", req.user)
			}
		}
	}
	if err != nil {
		d.log.ErrorContext(ctx, "send feedback", "err", err, "user_id", req.user, "source", req.entry.Source)
		out.Send(ctx, req.chatID, d.texts.Failed)
		return
	}
	// The source only, never the text. A request that failed halfway is not "sent".
	if d.tracker != nil {
		d.tracker.FeedbackSent(ctx, req.user, req.entry.Source)
	}
	out.Send(ctx, req.chatID, d.texts.Sent)
}

// deliver posts the header and the copies to the support chat and returns the
// ids of the messages that got there, with the first error.
func (d *Desk) deliver(ctx context.Context, out tg.Sender, req request) ([]int, error) {
	header, err := out.TrySend(ctx, d.chat, d.header(req.from, req.entry))
	if err != nil {
		return nil, err
	}
	delivered := []int{header}
	if len(req.ids) == 1 {
		id, err := out.TryCopy(ctx, d.chat, req.chatID, req.ids[0])
		if err != nil {
			return delivered, err
		}
		return append(delivered, id), nil
	}
	copies, err := out.TryCopyMany(ctx, d.chat, req.chatID, req.ids)
	if err != nil {
		return delivered, err
	}
	return append(delivered, copies...), nil
}

// header is the note above a request in the support chat: who wrote and from
// where. It holds nothing the user typed except their public username.
func (d *Desk) header(from *models.User, e Entry) string {
	username, lang, where := d.texts.NoValue, d.texts.NoValue, d.texts.NoValue
	if from.Username != "" {
		username = "@" + from.Username
	}
	if from.LanguageCode != "" {
		lang = from.LanguageCode
	}
	if e.Context != "" {
		where = e.Context
	}
	return fmt.Sprintf(d.texts.Header, from.ID, username, lang, where, d.now().UTC().Format(time.DateTime))
}
