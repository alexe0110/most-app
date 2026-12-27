package telegram

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// notifierService is the part of docsbot.Service the Notifier needs: it
// refreshes batch status messages and names the chosen cloud. Declared here, at
// the consumer.
type notifierService interface {
	Card(ctx context.Context, user docsbot.UserID, id docsbot.DocumentID) (docsbot.Card, error)
	StatusView(ctx context.Context, user docsbot.UserID, doc docsbot.DocumentID) (docsbot.StatusView, error)
	CloseStatus(ctx context.Context, user docsbot.UserID, id docsbot.StatusMessageID) error
	SetStatusMessageID(ctx context.Context, user docsbot.UserID, id docsbot.StatusMessageID, messageID int) error
	ChosenStorage(ctx context.Context, user docsbot.UserID) (docsbot.Provider, error)
	NotificationBinding(ctx context.Context, user docsbot.UserID) (docsbot.Binding, error)
}

// editInterval is the minimum gap between edits of one status message, to stay
// under Telegram's per-chat rate limits.
const editInterval = time.Second

// notificationHistory is shared by workers. The caller holds the notification
// lock across the read, the Telegram call and the update.
type notificationHistory interface {
	MarkStatusEdit(ctx context.Context, user docsbot.UserID, id docsbot.StatusMessageID) error
	LastReconnectPrompt(ctx context.Context, user docsbot.UserID) (time.Time, error)
	MarkReconnectPrompt(ctx context.Context, user docsbot.UserID) error
}

type notificationLocker interface {
	AcquireWait(ctx context.Context, key string, wait time.Duration) (context.Context, func(), error)
}

// Notifier posts upload outcomes and expiry reminders to the user in Telegram.
// It satisfies docsbot/jobs.Notifier and the other notifiers of the workers
// (checked where it is bound to them in cmd).
type Notifier struct {
	out     emoji.Screens
	users   userLookup
	auth    Authorizer
	svc     notifierService
	log     *slog.Logger
	locker  notificationLocker
	history notificationHistory

	renames *tg.TTLMap[int64, renameEntry] // shared with the docs handlers; nil when not wired
	origins *tg.TTLMap[originKey, string]  // shared with the docs handlers; nil when not wired
	// updating: the cards that wait for a sync, shared with the docs handlers.
	updating *tg.TTLMap[docsbot.DocumentID, originKey]

	yandexFolder string // the app folder on Yandex Disk; "" when Yandex is off
}

// reconnectDebounce limits the reconnect prompt to once per user per this period,
// so a revoked grant does not prompt for every document of a batch.
const reconnectDebounce = 10 * time.Minute

// NotifierDeps connects worker notifications to Telegram and their shared state.
type NotifierDeps struct {
	Users   userLookup
	Auth    Authorizer
	Service notifierService
	History notificationHistory
	Log     *slog.Logger
}

// NewNotifier builds the Telegram Notifier that the upload worker reports to.
func NewNotifier(b *tg.Bot, d NotifierDeps, opts ...NotifierOption) *Notifier {
	n := &Notifier{out: emoji.NewScreens(tg.NewSender(b.Client(), d.Log), true), users: d.Users, auth: d.Auth, svc: d.Service, log: d.Log, history: d.History, updating: NewUpdatingCards().m}
	for _, opt := range opts {
		opt(n)
	}
	return n
}

// NotifierOption tunes a Notifier at construction.
type NotifierOption func(*Notifier)

// WithNotifierRenames shares the rename state with the docs handlers (see Renames).
func WithNotifierRenames(r *Renames) NotifierOption {
	return func(n *Notifier) { n.renames = r.m }
}

// WithNotifierOrigins shares where cards were opened from (see Origins).
func WithNotifierOrigins(o *Origins) NotifierOption {
	return func(n *Notifier) { n.origins = o.m }
}

// WithNotifierUpdatingCards shares the cards that wait for a sync (see
// UpdatingCards).
func WithNotifierUpdatingCards(c *UpdatingCards) NotifierOption {
	return func(n *Notifier) { n.updating = c.m }
}

// WithNotifierYandexFolder sets the app folder on Yandex Disk, so cards of
// documents stored there link to their category folder.
func WithNotifierYandexFolder(folder string) NotifierOption {
	return func(n *Notifier) { n.yandexFolder = folder }
}

// WithNotifierCustomEmoji is WithCustomEmoji for the Notifier's messages.
func WithNotifierCustomEmoji(on bool) NotifierOption {
	return func(n *Notifier) { n.out = emoji.NewScreens(n.out.Sender, on) }
}

// WithNotifierLocker serializes redraws of the same user's status messages
// across worker processes.
func WithNotifierLocker(locker notificationLocker) NotifierOption {
	return func(n *Notifier) { n.locker = locker }
}

func (n *Notifier) lockNotice(ctx context.Context, key string) (context.Context, func(), error) {
	if n.locker == nil {
		return ctx, func() {}, nil
	}
	return n.locker.AcquireWait(ctx, key, 45*time.Second)
}

func (n *Notifier) noticeCurrent(ctx context.Context, user docsbot.UserID, reconnect bool) (bool, error) {
	expected, guarded := docsbot.ExpectedBinding(ctx)
	if !guarded {
		return true, nil
	}
	current, err := n.svc.NotificationBinding(ctx, user)
	if err != nil {
		return false, err
	}
	return current.Provider == expected.Provider && current.Generation == expected.Generation &&
		(expected.Account == "" || current.Account == expected.Account) && (!reconnect || !current.Active), nil
}

// dropRename ends a rename prompt shown on a message the Notifier is about to redraw.
func (n *Notifier) dropRename(chat int64, msg int) {
	if n.renames != nil {
		dropRenamesOn(n.renames, chat, msg)
	}
}

// origin is where the card on the message was opened from; "" when unknown.
func (n *Notifier) origin(at originKey) string {
	if n.origins == nil {
		return ""
	}
	orig, _ := n.origins.Get(at)
	return orig
}

// UploadOutcome reflects a document's final upload state: it refreshes the batch
// status message, or, for a document outside one, sends a single notice. It only
// returns errors; the worker logs them.
func (n *Notifier) UploadOutcome(ctx context.Context, user docsbot.UserID, doc docsbot.DocumentID) error {
	ctx, release, err := n.lockNotice(ctx, "status:"+string(user))
	if err != nil {
		return fmt.Errorf("lock status notification: %w", err)
	}
	defer release()
	current, err := n.noticeCurrent(ctx, user, false)
	if err != nil || !current {
		return err
	}
	view, err := n.svc.StatusView(ctx, user, doc)
	if err != nil {
		return fmt.Errorf("status view: %w", err)
	}
	if !view.Grouped {
		return n.singleOutcome(ctx, user, view)
	}
	text, kb := renderStatusMessage(view, n.yandexFolder, n.origin(originKey{view.Message.ChatID, view.Message.MessageID}))
	if err := n.throttle(ctx, view.Message); err != nil {
		return err
	}
	if current, err := n.noticeCurrent(ctx, user, false); err != nil || !current {
		return err
	}
	n.dropRename(view.Message.ChatID, view.Message.MessageID) // the redraw overwrites a prompt shown here
	id, syncing := noteStatusCard(n.updating, view)
	err = n.out.TryEdit(ctx, view.Message.ChatID, view.Message.MessageID, text, kb)
	n.dropRename(view.Message.ChatID, view.Message.MessageID)
	var errs []error
	switch err = n.out.IgnoreBlocked(ctx, err); {
	case err == nil:
	case tg.IsMessageGone(err):
		mid, serr := n.out.TrySend(ctx, view.Message.ChatID, text, kb)
		if serr = n.out.IgnoreBlocked(ctx, serr); serr != nil {
			errs = append(errs, fmt.Errorf("resend status message: %w", serr))
		} else if mid != 0 { // 0: the resend hit a blocked user
			if uerr := n.svc.SetStatusMessageID(ctx, user, view.Message.ID, mid); uerr != nil {
				errs = append(errs, fmt.Errorf("save status message id: %w", uerr))
			}
			if syncing {
				n.updating.Set(id, originKey{view.Message.ChatID, mid})
			}
		}
	default:
		errs = append(errs, fmt.Errorf("edit status message: %w", err))
	}
	if view.AllTerminal {
		if cerr := n.svc.CloseStatus(ctx, user, view.Message.ID); cerr != nil {
			errs = append(errs, fmt.Errorf("close status message: %w", cerr))
		}
	}
	if syncing { // the sync may have ended before the card above was noted
		errs = append(errs, n.SyncDone(ctx, user, id))
	}
	return errors.Join(errs...)
}

// singleOutcome is the per-document notice for a document without a status
// message; chosen names the cloud of a document whose upload failed.
func (n *Notifier) singleOutcome(ctx context.Context, user docsbot.UserID, view docsbot.StatusView) error {
	doc, chosen := view.Doc, view.Chosen
	var (
		text  string
		kb    *models.InlineKeyboardMarkup
		cloud = cloudOf(docCloud(doc, chosen))
	)
	switch doc.BackupStatus {
	case docsbot.BackupBackedUp:
		if view.Binding().Copy(doc) != docsbot.CopyOwn {
			return nil
		}
		text, kb = placeLine(fmt.Sprintf(textBackedUp, html.EscapeString(doc.Title), cloud.Loc)), openFileKeyboard(doc)
	case docsbot.BackupFailed:
		if doc.BackupReason.Manual() || doc.BackupReason == docsbot.BackupReasonUncertain {
			// No plain failure: where the copy is or may be, and the card's own actions.
			card := docsbot.Card{Doc: doc, Chosen: chosen, CanUpload: view.Binding().CanUpload()}
			text, kb = cardTitle(doc)+"\n\n"+storageLine(card), cardView{card: card, yandexFolder: n.yandexFolder}.keyboard()
			break
		}
		text, kb = troubleLine(fmt.Sprintf(textBackupFailed, html.EscapeString(doc.Title), cloud.Acc)), retryKeyboard(doc.ID)
		if !view.Binding().CanUpload() {
			text, kb = text+" "+textRetryNeedsCloud, myDocsKeyboard()
		}
	default:
		return nil
	}
	chatID, err := n.users.TgUserID(ctx, string(user))
	if err != nil {
		return fmt.Errorf("resolve tg user: %w", err)
	}
	_, err = n.out.TrySend(ctx, chatID, text, kb)
	return err
}

// SyncOutcome shows the document's card after a cloud sync failed or found the
// remote file gone, with the matching button (retry or re-upload).
func (n *Notifier) SyncOutcome(ctx context.Context, user docsbot.UserID, doc docsbot.DocumentID) error {
	if current, err := n.noticeCurrent(ctx, user, false); err != nil || !current {
		return err
	}
	card, err := n.svc.Card(ctx, user, doc)
	if errors.Is(err, docsbot.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load card: %w", err)
	}
	chatID, err := n.users.TgUserID(ctx, string(user))
	if err != nil {
		return fmt.Errorf("resolve tg user: %w", err)
	}
	v := cardView{card: card, yandexFolder: n.yandexFolder}
	if v.canReconnect() {
		url, uErr := n.auth.AuthURL(ctx, string(user), docsbot.BotName)
		if uErr != nil {
			n.log.ErrorContext(ctx, "build auth url", "err", uErr)
			url = ""
		}
		v.reconnectURL = url
	}
	kb := v.keyboard()
	if current, err := n.noticeCurrent(ctx, user, false); err != nil || !current {
		return err
	}
	_, err = n.out.TrySend(ctx, chatID, cardText(card), kb)
	return n.out.IgnoreBlocked(ctx, err)
}

// ExpiryReminder sends the reminder of a document's expiry. The text names no
// document, since the notification preview shows it outside the bot; the
// button opens the card, which the callback scopes to the user who presses it.
// A chat Telegram refuses is docsbot.ErrChatUnreachable.
func (n *Notifier) ExpiryReminder(ctx context.Context, user docsbot.UserID, doc docsbot.DocumentID) error {
	chatID, err := n.users.TgUserID(ctx, string(user))
	if err != nil {
		return fmt.Errorf("resolve tg user: %w", err)
	}
	_, err = n.out.TrySend(ctx, chatID, emoji.Bell.Tag()+" "+textReminderDue, reminderDueKeyboard(doc))
	if tg.IsBlocked(err) {
		return fmt.Errorf("send reminder: %w", docsbot.ErrChatUnreachable)
	}
	return err
}

// RemoteKept tells the user a deleted document's remote file in provider could
// not be trashed.
func (n *Notifier) RemoteKept(ctx context.Context, user docsbot.UserID, provider docsbot.Provider) error {
	chatID, err := n.users.TgUserID(ctx, string(user))
	if err != nil {
		return fmt.Errorf("resolve tg user: %w", err)
	}
	keyboard := deletedRemoteKeyboard(provider, n.yandexFolder, nil)
	_, err = n.out.TrySend(ctx, chatID, trashUnconfirmedText(provider), keyboard)
	return n.out.IgnoreBlocked(ctx, err)
}

// Under the user's status lock, each process sees the previous edit attempt.
func (n *Notifier) throttle(ctx context.Context, msg docsbot.StatusMessage) error {
	if wait := editInterval - time.Since(msg.LastEditAt); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return n.history.MarkStatusEdit(ctx, msg.UserID, msg.ID)
}

// Reconnect asks the user to re-link cloud storage after access was revoked. At most one
// prompt is delivered per reconnectDebounce; a failed send does not count, so a
// retry can still reach the user. A blocked bot does count: retrying on every
// upload would not help.
func (n *Notifier) Reconnect(ctx context.Context, user docsbot.UserID) error {
	if b, ok := docsbot.ExpectedBinding(ctx); ok {
		workCtx, release, err := n.lockNotice(ctx, "oauth:"+docsbot.BotName+":"+string(b.Provider)+":"+string(user))
		if err != nil {
			return err
		}
		defer release()
		ctx = workCtx
	}
	if current, err := n.noticeCurrent(ctx, user, true); err != nil || !current {
		return err
	}
	last, err := n.history.LastReconnectPrompt(ctx, user)
	if err != nil || time.Since(last) < reconnectDebounce {
		return err
	}
	chatID, err := n.users.TgUserID(ctx, string(user))
	if err != nil {
		return fmt.Errorf("resolve tg user: %w", err)
	}
	// The reconnect link leads to the chosen cloud (Authorizer), so the text names it.
	chosen, cErr := n.svc.ChosenStorage(ctx, user)
	if cErr != nil {
		n.log.WarnContext(ctx, "chosen storage", "err", cErr, "user_id", user)
	}
	if current, err := n.noticeCurrent(ctx, user, true); err != nil || !current {
		return err
	}
	cloud := cloudOf(chosen)
	text := fmt.Sprintf(textReconnect, cloud.Dat, cloud.Nom)
	if url, uErr := n.auth.AuthURL(ctx, string(user), docsbot.BotName); uErr != nil {
		n.log.ErrorContext(ctx, "build auth url", "err", uErr)
		_, err = n.out.TrySend(ctx, chatID, text)
	} else {
		_, err = n.out.TrySend(ctx, chatID, text, reconnectKeyboard(url))
	}
	if err = n.out.IgnoreBlocked(ctx, err); err != nil {
		return err
	}
	return n.history.MarkReconnectPrompt(ctx, user)
}
