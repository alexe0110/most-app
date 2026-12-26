package telegram

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
)

// Deps are the collaborators of the adapter.
type Deps struct {
	Log *slog.Logger
	// Svc runs the file operations; with none of them allowed the bot never
	// downloads a file.
	Svc *toolsbot.Service
	// Support is the non-personal support contact that /support shows.
	Support string
	// FilesBot is the username of Most Files, where a result can be taken to keep;
	// empty: nothing leads there.
	FilesBot string
	// CustomEmoji draws the icons with Most Emoji; false: with ordinary emoji.
	CustomEmoji bool
	// AlbumTimer times the end of an album: tg.Bot.AfterFunc, which shutdown
	// waits for; nil: time.AfterFunc.
	AlbumTimer tg.AfterFunc
}

type handlers struct {
	Deps
	texts   answers
	albums  *albums
	dialogs *dialogs
	arrived *arrivals
}

// on reports whether any file operation is allowed.
func (h *handlers) on() bool { return len(h.Svc.Operations()) > 0 }

// Register wires the handlers onto b. Order matters, the first match wins:
// commands, buttons, then messages by what they carry, and plain text last. What
// matches nothing, like an edited or a service message, stays unanswered.
func Register(b *bot.Bot, deps Deps) {
	h := &handlers{Deps: deps, texts: answersFor(deps.Svc.Operations()), albums: newAlbums(deps.AlbumTimer), dialogs: newDialogs(), arrived: newArrivals()}
	for cmd, text := range map[string]string{
		"help": h.texts.help, "privacy": fmt.Sprintf(textPrivacy, minutes(draftTTL), minutes(arrivalTTL)),
		"support": fmt.Sprintf(textSupport, html.EscapeString(deps.Support)),
	} {
		b.RegisterHandlerMatchFunc(owns(isCommand(cmd)), h.reply(text))
	}
	b.RegisterHandlerMatchFunc(owns(isCommand("start")), h.onStart)
	b.RegisterHandlerMatchFunc(owns(isCommand("cancel")), h.onCancel)
	onFile, onText := h.reply(textFile), h.reply(h.texts.unknown)
	if h.on() {
		onFile, onText = h.onFile, h.onText
	}
	b.RegisterHandlerMatchFunc(ownsCallback, h.onButton)
	b.RegisterHandlerMatchFunc(owns(isAlbumPart), h.onAlbumPart) // before other media: an album gets one answer
	b.RegisterHandlerMatchFunc(owns(isOther), h.reply(h.texts.otherMedia))
	b.RegisterHandlerMatchFunc(owns(isFile), onFile)
	b.RegisterHandlerMatchFunc(owns(isText), onText)
}

// GroupNotice is the text sent to a group before the bot leaves it.
func GroupNotice() string { return textGroupNotice }

// Commands is the command menu, published at startup via setMyCommands.
func Commands() []models.BotCommand {
	return []models.BotCommand{
		{Command: "start", Description: cmdDescStart},
		{Command: "help", Description: cmdDescHelp},
		{Command: "cancel", Description: cmdDescCancel},
		{Command: "support", Description: cmdDescSupport},
		{Command: "privacy", Description: cmdDescPrivacy},
	}
}

// owns matches a new message of a person in a private chat if kind takes it. A
// payment service message passes the private-only filter of tg from any chat; the
// bot sells nothing, so it answers none of them.
func owns(kind func(*models.Message) bool) bot.MatchFunc {
	return func(u *models.Update) bool {
		m := u.Message
		return m != nil && m.From != nil && m.Chat.Type == models.ChatTypePrivate && !tg.IsPaymentService(m) && kind(m)
	}
}

// ownsCallback matches any button: whether it is one of the bot's live ones is for
// the handler to tell.
func ownsCallback(u *models.Update) bool { return u.CallbackQuery != nil }

// isCommand matches a message that begins with /cmd or /cmd@bot. In a private
// chat there is nobody else to address, so the name of the bot is not compared.
func isCommand(cmd string) func(*models.Message) bool {
	return func(m *models.Message) bool {
		for _, e := range m.Entities {
			// The length is checked because a panic here, outside the middleware, would end the process.
			if e.Type != models.MessageEntityTypeBotCommand || e.Offset != 0 || e.Length < 1 || e.Length > len(m.Text) {
				continue
			}
			name, _, _ := strings.Cut(m.Text[1:e.Length], "@")
			return name == cmd
		}
		return false
	}
}

// isFile matches a photo or a file. An animation also carries a document, but it
// is other media.
func isFile(m *models.Message) bool {
	return !tg.OtherMedia(m) && (len(m.Photo) > 0 || m.LivePhoto != nil || m.Document != nil)
}

// isOther matches whatever else a person can send or forward, so that nothing of
// theirs is met with silence. Service messages are not listed: nobody wrote them.
func isOther(m *models.Message) bool {
	return tg.OtherMedia(m) || m.Dice != nil || m.Story != nil || m.PaidMedia != nil || m.Checklist != nil ||
		m.RichMessage != nil || m.Game != nil || m.Invoice != nil || m.Giveaway != nil || m.GiveawayWinners != nil
}

func isText(m *models.Message) bool { return m.Text != "" }

// reply answers a message with a fixed text.
func (h *handlers) reply(text string) bot.HandlerFunc {
	return func(ctx context.Context, b *bot.Bot, u *models.Update) {
		h.send(ctx, b, u.Message.Chat.ID, text)
	}
}

// send posts a screen (HTML) with at most one keyboard, returns the id of the message (0
// if it failed) and logs a failure without the user in it, as /privacy says:
// the SDK quotes an answer it cannot decode, and Telegram answers with the message
// and its chat. A refusal has only Telegram's description of what is wrong.
func (h *handlers) send(ctx context.Context, b *bot.Bot, chat int64, text string, kb ...*models.InlineKeyboardMarkup) int {
	out := h.out(b)
	id, err := out.TrySend(ctx, chat, text, kb...)
	if err != nil && !tg.IsRefusal(err) {
		err = tg.PrivateAPIError("sendMessage", err)
	}
	out.LogFailure(ctx, slog.LevelError, "send telegram message", err)
	return id
}

// onDeadButton stops the spinner of the button and says that it is dead.
func (h *handlers) onDeadButton(ctx context.Context, b *bot.Bot, u *models.Update) {
	h.out(b).Answer(ctx, u.CallbackQuery.ID, tg.WithToast(toastDeadButton))
}

func (h *handlers) out(b *bot.Bot) emoji.Screens {
	return emoji.NewScreens(tg.NewSender(b, h.Log), h.CustomEmoji)
}
