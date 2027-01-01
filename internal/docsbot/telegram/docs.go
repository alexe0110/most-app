package telegram

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/gdrive"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// docs is the inbound adapter for the core document flow: it turns updates into
// Service calls and renders the replies. State is the domain's; the only local
// state is which document a user is renaming (force-reply).
type docs struct {
	svc  *docsbot.Service
	auth Authorizer
	// connectAuth builds the consent URL of the explicit Google Drive connect
	// button; nil: auth does.
	connectAuth Authorizer
	// yandexAuth builds the Yandex Disk consent URL; nil: Yandex is off.
	yandexAuth Authorizer
	// yandexFolder is the name of the app folder on Yandex Disk, shown before
	// Yandex's consent page.
	yandexFolder string
	log          *slog.Logger
	// renames: the document a user is renaming or giving an expiry date, or the album
	// whose PDF they are naming, and the message showing the prompt.
	renames *tg.TTLMap[int64, renameEntry]
	// confirms: users asked to confirm data deletion; a stale arm just means the
	// user taps "Удалить мои данные" again.
	confirms *tg.TTLMap[int64, struct{}]
	// searches: the query a results message answers, for its pages and «К списку» of a
	// card opened from it. Get keeps the entry so repeated presses work.
	searches *tg.TTLMap[originKey, string]
	// origins: where each card message was opened from, see originKey.
	origins *tg.TTLMap[originKey, string]
	// updating: the cards that wait for a sync, see UpdatingCards.
	updating *tg.TTLMap[docsbot.DocumentID, originKey]
	// settingsMsgs remembers the /settings message per chat for the OAuth return.
	settingsMsgs *tg.TTLMap[int64, settingsMsg]
	// albums collects the parts of an album; albumTimer times its end, nil: time.AfterFunc.
	albums     *tg.Groups[string, albumState]
	albumTimer tg.AfterFunc
	// feedbackChat is where feedback goes and replies come from; zero: feedback is
	// off. Set by WithFeedbackChat; the desk is built from it once all options apply.
	feedbackChat int64
	// feedback is the support desk; its mode lives there.
	feedback *feedback.Desk
	// driveFolder is the Drive root folder name, shown on the screen before the consent page.
	driveFolder string
	// botUsername is the bot's @username (without @), for what explains the inline mode; may be empty.
	botUsername string
	// toolsBot is the @username (without @) of Most Tools; empty: it is not offered.
	toolsBot string
	// privacyURL is the privacy page linked from /help and /settings; empty leaves the line out.
	privacyURL string
	// plainEmoji: custom emoji are off, see WithCustomEmoji.
	plainEmoji bool
	// albumPDFs makes the "one PDF" offer of an album; set by Register (the
	// converter owns the PDF work). Nil: albums are always saved one by one.
	albumPDFs *converter.Converter
	// pauseFile and pauseAlbum space out export sends under the Bot API rate limit.
	pauseFile, pauseAlbum time.Duration
	// exports holds the users with an export or a data deletion in flight: one of
	// them at a time per user, see dataTask.
	exportsMu      sync.Mutex
	exports        map[docsbot.UserID]dataTask
	exportProgress *tg.TTLMap[docsbot.UserID, exportProgress]
	exportStarts   *tg.TTLMap[originKey, struct{}]
	// copyChecks holds each user's running copy check, one at a time;
	// copyChecksMu makes its claim atomic.
	copyChecksMu sync.Mutex
	copyChecks   *tg.TTLMap[int64, copyCheckRun]
}

func newDocs(svc *docsbot.Service, auth Authorizer, log *slog.Logger, opts ...Option) *docs {
	d := &docs{
		svc: svc, auth: auth, log: log,
		renames:      tg.NewTTLMap[int64, renameEntry](renameTTL, tg.MaxStoreEntries, time.Now),
		confirms:     tg.NewTTLMap[int64, struct{}](confirmTTL, tg.MaxStoreEntries, time.Now),
		searches:     tg.NewTTLMap[originKey, string](originTTL, tg.MaxStoreEntries, time.Now),
		origins:      tg.NewTTLMap[originKey, string](originTTL, tg.MaxStoreEntries, time.Now),
		updating:     NewUpdatingCards().m,
		settingsMsgs: tg.NewTTLMap[int64, settingsMsg](settingsTTL, tg.MaxStoreEntries, time.Now),

		driveFolder: gdrive.DefaultRootFolder,

		pauseFile: exportPause, pauseAlbum: exportPerFilePause,
		exports:        map[docsbot.UserID]dataTask{},
		exportProgress: tg.NewTTLMap[docsbot.UserID, exportProgress](exportTTL, tg.MaxStoreEntries, time.Now),
		exportStarts:   tg.NewTTLMap[originKey, struct{}](exportTTL, tg.MaxStoreEntries, time.Now),
		copyChecks:     tg.NewTTLMap[int64, copyCheckRun](copyCheckTTL, tg.MaxStoreEntries, time.Now),
	}
	for _, opt := range opts {
		opt(d)
	}
	d.albums = newAlbums(d.albumTimer)
	d.feedback = newFeedbackDesk(svc, d.feedbackChat, d.albumTimer, log)
	return d
}

// ownsCallback matches this feature's inline buttons.
func (d *docs) ownsCallback(u *models.Update) bool {
	return u.CallbackQuery != nil && strings.HasPrefix(u.CallbackQuery.Data, cbPrefix)
}

// ownsFile matches a message carrying a photo or a document.
func (d *docs) ownsFile(u *models.Update) bool {
	return u.Message != nil && (len(u.Message.Photo) > 0 || u.Message.Document != nil)
}

// ownsUnsupported matches messages with media the bot does not store (and
// would otherwise misread as a search query).
func (d *docs) ownsUnsupported(u *models.Update) bool {
	return u.Message != nil && tg.OtherMedia(u.Message)
}

// route handles an update the way the registered handlers would after the
// feedback ones: unsupported media, files, then text (search). Used when a message
// that looked like a feedback reply turns out to be an ordinary one.
func (d *docs) route(ctx context.Context, b *bot.Bot, u *models.Update) {
	switch {
	case d.ownsUnsupported(u):
		d.onUnsupported(ctx, b, u)
	case d.ownsFile(u):
		d.receive(ctx, b, u)
	default:
		d.onText(ctx, b, u)
	}
}

// onUnsupported tells the user which media the bot takes.
func (d *docs) onUnsupported(ctx context.Context, b *bot.Bot, u *models.Update) {
	d.out(b).Send(ctx, u.Message.Chat.ID, textUnsupported)
}

// onText handles the text no other handler took: an unknown command, the answer to a
// pending prompt (renames), otherwise a search. A text sent after the prompt is over
// (it expired, the bot restarted, the PDF to name is being made) is just a search.
func (d *docs) onText(ctx context.Context, b *bot.Bot, u *models.Update) {
	if u.Message == nil || u.Message.From == nil {
		return
	}
	chatID := u.Message.Chat.ID
	if strings.HasPrefix(u.Message.Text, "/") {
		d.endInput(ctx, b, u.Message.From.ID) // an unknown command is a command too
		d.out(b).Send(ctx, chatID, textUnknown)
		return
	}
	user, ok := userID(ctx)
	if !ok {
		return
	}
	if _, armed := d.confirms.Take(u.Message.From.ID); armed {
		d.onDeleteConfirm(ctx, b, chatID, user, u.Message.Text)
		return
	}
	if isConfirmWord(u.Message.Text) {
		// The confirmation lapsed, gave way to another prompt, was lost on restart or
		// never asked for: the word answers neither that prompt nor a search.
		d.out(b).Send(ctx, chatID, textDeleteNotAsked)
		return
	}
	if e, ok := d.renames.Take(u.Message.From.ID); ok {
		taken := true
		switch {
		case e.album != "":
			taken = d.applyPDFName(ctx, b, user, e, u.Message)
		case e.expiry:
			d.applyExpiry(ctx, b, e, u.Message)
		default:
			d.applyRename(ctx, b, user, e, u.Message)
		}
		if taken {
			return
		}
	}
	d.runSearch(ctx, b, chatID, user, u.Message.Text)
}

// callback dispatches an inline-button press by its action.
func (d *docs) callback(ctx context.Context, b *bot.Bot, u *models.Update) {
	p := newPress(ctx, u.CallbackQuery)
	if !answersItself(p.data) {
		d.out(b).Answer(ctx, p.queryID, tg.WithToast(toastFor(p.data)))
	}
	if !p.hasUser {
		if answersItself(p.data) {
			d.out(b).Answer(ctx, p.queryID) // never leave the button spinning
		}
		return
	}
	d.endInputOnPress(ctx, b, p)
	switch p.data.action {
	case actCategory:
		d.onCategory(ctx, b, p)
	case actCategoryGroup:
		d.onCategoryGroup(ctx, b, p)
	case actGroupPick:
		d.onGroupPick(ctx, b, p)
	case actPDFName:
		d.onPDFName(ctx, b, p)
	case actPDFNameCancel:
		d.onPDFNameCancel(ctx, b, p)
	case actSetCategory:
		d.onSetCategory(ctx, b, p)
	case actChangeCat:
		d.onChangeCat(ctx, b, p)
	case actCardBack:
		d.onCardBack(ctx, b, p)
	case actSend:
		d.onSend(ctx, b, p)
	case actMore:
		d.onMore(ctx, b, p)
	case actCopy:
		d.onCopy(ctx, b, p)
	case actRename:
		d.onRenamePrompt(ctx, b, p)
	case actRenameCancel:
		d.onRenameCancel(ctx, b, p)
	case actDeleteAsk:
		d.onDeleteAsk(ctx, b, p)
	case actDeleteYes:
		d.onDeleteYes(ctx, b, p)
	case actDeleteNo:
		d.onDeleteNo(ctx, b, p)
	case actListCat:
		d.onListCat(ctx, b, p)
	case actOpenCard:
		d.onOpenCard(ctx, b, p)
	case actReminder:
		d.onReminder(ctx, b, p)
	case actReminderDate:
		d.onReminderDate(ctx, b, p)
	case actReminderLeads:
		d.onReminderLeads(ctx, b, p)
	case actReminderSet:
		d.onReminderSet(ctx, b, p)
	case actReminderDelete:
		d.onReminderDelete(ctx, b, p)
	case actUpcoming:
		d.onUpcoming(ctx, b, p)
	case actSearchBack:
		d.onSearchBack(ctx, b, p)
	case actListBack:
		d.onListBack(ctx, b, p)
	case actTransfer, actTransferYes:
		d.onTransfer(ctx, b, p)
	case actTransferNo:
		d.onTransferNo(ctx, b, p)
	case actRetry:
		d.onRetry(ctx, b, p)
	case actRetrySync:
		d.onRetrySync(ctx, b, p)
	case actDisconnectAsk:
		d.onDisconnectAsk(ctx, b, p)
	case actDisconnect:
		d.onDisconnect(ctx, b, p)
	case actConnectAsk:
		d.onConnectAsk(ctx, b, p)
	case actConnectNo:
		d.onConnectNo(ctx, b, p)
	case actRetryAll:
		d.onRetryAll(ctx, b, p)
	case actExport:
		d.onExport(ctx, b, p)
	case actExportMore:
		d.onExportMore(ctx, b, p)
	case actExportRetry, actExportSkip:
		d.onExportRecovery(ctx, b, p)
	case actDeleteData:
		d.onDeleteData(ctx, b, p)
	case actDeleteDataNo:
		d.onDeleteDataNo(ctx, b, p)
	case actRetryBatch:
		d.onRetryBatch(ctx, b, p)
	case actInline:
		d.onInlineSwitch(ctx, b, p)
	case actFeedback:
		d.onFeedbackButton(ctx, b, p)
	case actFeedbackCancel:
		d.onFeedbackCancel(ctx, b, p)
	case actCheckCopies:
		d.onCheckCopies(ctx, b, p)
	case actCheckStop:
		d.onCheckStop(ctx, b, p)
	case actSettings:
		d.showSettings(ctx, b, p, p.data.section())
	case actDisconnectNo:
		d.showSettings(ctx, b, p, settingsCloud)
	case actHelp:
		d.onHelp(ctx, b, p)
	case actTools:
		d.onTools(ctx, b, p)
	case actToolsClose:
		d.onToolsClose(ctx, b, p)
	case actNoop:
	}
}

// answersItself reports whether the action handler answers the callback query
// on its own (to pick the toast from the outcome).
func answersItself(c callbackData) bool {
	switch c.action {
	case actDeleteYes, actRetry, actRetrySync, actRetryBatch, actRetryAll, actTransfer, actTransferYes, actCheckCopies, actTools:
		return true
	}
	return false
}

// toastFor is the short pop-up shown for an action, "" for none.
func toastFor(c callbackData) string {
	switch c.action {
	case actSend:
		return toastSending
	case actSetCategory:
		return toastDone
	}
	return ""
}

// out is the one way this handler talks to Telegram's message API.
func (d *docs) out(b *bot.Bot) screens {
	return screens{Screens: emoji.NewScreens(tg.NewSender(b, d.log), !d.plainEmoji), updating: d.updating}
}

// screens is emoji.Screens that forgets the card noted on a message (UpdatingCards)
// when another screen takes its place. It does so before the edit starts, or the end
// of the sync could be drawn over the screen. The card itself goes out by editNoted.
type screens struct {
	emoji.Screens
	updating *tg.TTLMap[docsbot.DocumentID, originKey]
}

func (s screens) Edit(ctx context.Context, chatID int64, msgID int, text string, kb ...*models.InlineKeyboardMarkup) {
	forgetCard(s.updating, originKey{chatID, msgID})
	s.Screens.Edit(ctx, chatID, msgID, text, kb...)
}

func (s screens) TryEdit(ctx context.Context, chatID int64, msgID int, text string, kb ...*models.InlineKeyboardMarkup) error {
	forgetCard(s.updating, originKey{chatID, msgID})
	return s.Screens.TryEdit(ctx, chatID, msgID, text, kb...)
}

// editNoted is Edit for a card or a status its caller has just passed to noteCard or
// noteStatusCard.
func (s screens) editNoted(ctx context.Context, at originKey, text string, kb *models.InlineKeyboardMarkup) {
	s.Screens.Edit(ctx, at.chat, at.msg, text, kb)
}

// fail logs the real error once and shows the user a generic message.
func (d *docs) fail(ctx context.Context, b *bot.Bot, chatID int64, what string, err error) {
	d.logError(ctx, what, err)
	d.out(b).Send(ctx, chatID, textError, d.problemKeyboard(strings.ReplaceAll(what, " ", "_")))
}

// logError logs an error of a handler with the user it happened to.
func (d *docs) logError(ctx context.Context, what string, err error) {
	if user, ok := userID(ctx); ok {
		d.log.ErrorContext(ctx, what, "err", err, "user_id", user)
		return
	}
	d.log.ErrorContext(ctx, what, "err", err)
}

// userID reads the internal user id the ensureUser middleware put in ctx.
func userID(ctx context.Context) (docsbot.UserID, bool) {
	id, ok := tg.UserIDFromContext(ctx)
	return docsbot.UserID(id), ok
}
