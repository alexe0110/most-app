package telegram

import (
	"context"
	"log/slog"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Authorizer builds a cloud's consent URL for a user. Declared here, at the
// consumer; platform/oauth.Service implements it (wiring picks the user's
// cloud). The connect button, the reconnect link and the notifier use it, so
// the domain never sees OAuth.
type Authorizer interface {
	AuthURL(ctx context.Context, userID, bot string) (string, error)
	Cancel(ctx context.Context, userID, bot, provider, cancellationID string) error
}

// Deps are the required collaborators of the adapter.
type Deps struct {
	Log   *slog.Logger
	Svc   *docsbot.Service
	Auth  Authorizer
	Files tg.FileDownloader
	Media *admission.Budget
}

// Register returns a reset to run between drained intake leases.
// It wires the docsbot handlers onto b. Order matters: the first matching
// handler wins. Commands come first so they always work; then a user in the
// feedback mode, whose next message is feedback and nothing else; then the
// team's replies in the feedback chat; then the buttons of the album PDF, those
// of the converter that is gone and the document callbacks; then unsupported media
// and files; the catch-all text handler (search) is last. docs.route repeats the
// order of the last handlers for a reply that turns out to be an ordinary message:
// keep the two in sync.
func Register(b *bot.Bot, deps Deps, opts ...Option) func() {
	d := newDocs(deps.Svc, deps.Auth, deps.Log, opts...)
	conv := converter.New(converter.Deps{Log: deps.Log, Svc: deps.Svc, Files: deps.Files, Media: deps.Media, Saved: d, Problems: d})
	d.albumPDFs = conv

	b.RegisterHandler(bot.HandlerTypeMessageText, "start", bot.MatchTypeCommand, d.endingInput(d.start))
	b.RegisterHandler(bot.HandlerTypeMessageText, "help", bot.MatchTypeCommand, d.endingInput(d.help))
	b.RegisterHandler(bot.HandlerTypeMessageText, "settings", bot.MatchTypeCommand, d.endingInput(d.settings))
	b.RegisterHandler(bot.HandlerTypeMessageText, "list", bot.MatchTypeCommand, d.endingInput(d.list))
	b.RegisterHandler(bot.HandlerTypeMessageText, "export", bot.MatchTypeCommand, d.endingInput(d.exportCmd)) // not in Commands(): the settings and the delete-data prompt lead to it
	b.RegisterHandler(bot.HandlerTypeMessageText, "convert", bot.MatchTypeCommand, d.endingInput(d.convert))  // not in Commands(): it only says where the work has moved
	b.RegisterHandler(bot.HandlerTypeMessageText, "feedback", bot.MatchTypeCommand, d.endingInput(d.feedbackCmd))
	b.RegisterHandlerMatchFunc(d.feedback.Owns, d.feedback.OnMessage)
	b.RegisterHandlerMatchFunc(d.feedback.OwnsReply, d.onFeedbackReply)
	conv.Register(b, d.endingInput)
	b.RegisterHandlerMatchFunc(ownsRetired, d.endingInput(d.onRetired)) // after the converter: every "conv:" button it did not take
	b.RegisterHandlerMatchFunc(ownsInline, d.inline)
	b.RegisterHandlerMatchFunc(ownsChosenInline, d.chosenInline)
	b.RegisterHandlerMatchFunc(d.ownsCallback, d.callback)
	b.RegisterHandlerMatchFunc(d.ownsUnsupported, d.onUnsupported) // before files: an animation also carries a document
	b.RegisterHandlerMatchFunc(d.ownsFile, d.receive)
	b.RegisterHandler(bot.HandlerTypeMessageText, "", bot.MatchTypePrefix, d.onText)
	return func() {
		d.feedback.Reset()
		conv.Reset()
		d.renames.Clear()
		d.confirms.Clear()
		d.searches.Clear()
		d.origins.Clear()
		d.updating.Clear()
		d.settingsMsgs.Clear()
		d.exportProgress.Clear()
		d.exportStarts.Clear()
	}
}

// GroupNotice is the text sent to a group before the bot leaves it.
func GroupNotice() string { return textGroupNotice }

// Commands is the bot's command menu, published at startup via setMyCommands
// (same for dev and prod, so BotFather is never edited by hand).
func Commands() []models.BotCommand {
	return []models.BotCommand{
		{Command: "start", Description: cmdDescStart},
		{Command: "list", Description: cmdDescList},
		{Command: "settings", Description: cmdDescSettings},
		{Command: "feedback", Description: cmdDescFeedback},
		{Command: "help", Description: cmdDescHelp},
	}
}
