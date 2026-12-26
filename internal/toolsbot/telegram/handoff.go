package telegram

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/handoff"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// The ways between this bot and Most Files. Only links: neither files nor anything
// about the user goes from one bot to the other.

// arrivalTTL is how long the bot remembers that a user came from another bot.
const arrivalTTL = time.Hour

// link is a /start link the bot knows. source and task are its words in the log.
type link struct {
	payload, source, task string
	ops                   toolsbot.Operations // what the task is done with
}

// links is every such link. Any other payload is an ordinary /start.
func links() []link {
	return []link{
		{handoff.FilesPhoto, "files", "photo", imageOps()},
		{handoff.FilesPDF, "files", "pdf", pdfOps()},
		{handoff.FilesMeta, "files", "meta", metadataOps()},
	}
}

// onStart greets the user: for the task of the link that has brought them, if there is
// one and something of it is allowed. The payload is anyone's text, so it is never
// logged; a known one is, by the words of its link.
func (h *handlers) onStart(ctx context.Context, b *bot.Bot, u *models.Update) {
	text := h.texts.start
	_, payload, _ := strings.Cut(u.Message.Text, " ")
	known := links()
	if i := slices.IndexFunc(known, func(l link) bool { return l.payload == payload }); i >= 0 {
		l := known[i]
		allowed := slices.DeleteFunc(l.ops, func(op toolsbot.Operation) bool { return !h.Svc.Operations().Has(op) })
		h.Log.InfoContext(ctx, "started from another bot", "source", l.source, "task", l.task, "offered", len(allowed) > 0)
		if len(allowed) > 0 {
			h.arrived.mark(u.Message.From.ID, l.source)
			text = fmt.Sprintf(textStartTask, invited(allowed), startLines(allowed))
		}
	}
	h.send(ctx, b, u.Message.Chat.ID, text)
}

// onKeepIt explains how to keep the file of the button in Most Files. It asks nothing
// of the memory of the bot, so it works for as long as the message is in the chat.
func (h *handlers) onKeepIt(ctx context.Context, b *bot.Bot, u *models.Update) {
	if h.FilesBot == "" {
		h.onDeadButton(ctx, b, u)
		return
	}
	h.Log.InfoContext(ctx, "way to another bot asked", "target", "files")
	h.out(b).Answer(ctx, u.CallbackQuery.ID)
	h.send(ctx, b, chatOf(u.CallbackQuery), fmt.Sprintf(textToFiles, emoji.Inbox.Tag()), &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: btnOpenFiles, URL: handoff.Link(h.FilesBot, handoff.ToolsSave)}},
	}})
}

// arrivals remembers which bot a user came from until their first result, so that the
// log can tell a link that has led to one. Memory only: a restart costs that one word
// in the log.
type arrivals struct {
	users *tg.TTLMap[int64, arrival] // by Telegram id
}

type arrival struct {
	source string
	stale  *time.Timer // forgets it, see mark
}

func newArrivals() *arrivals {
	return &arrivals{users: tg.NewTTLMap[int64, arrival](arrivalTTL, tg.MaxStoreEntries, time.Now)}
}

// mark remembers the source, the latest one. TTLMap drops an expired entry only on the
// next access, so a timer looks it up when it expires, as for a draft (dialogs.put):
// /privacy names the term.
func (a *arrivals) mark(user int64, source string) {
	a.take(user)
	stale := time.AfterFunc(arrivalTTL+time.Second, func() { a.users.Get(user) })
	a.users.Set(user, arrival{source: source, stale: stale})
}

// take returns where the user came from and forgets it; "" when from no other bot.
func (a *arrivals) take(user int64) string {
	from, ok := a.users.Take(user)
	if ok {
		from.stale.Stop()
	}
	return from.source
}
