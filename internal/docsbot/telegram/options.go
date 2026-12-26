package telegram

import (
	"time"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Option tunes the docs adapter at Register.
type Option func(*docs)

// WithAlbumTimer replaces time.AfterFunc as the album debounce timer.
func WithAlbumTimer(after tg.AfterFunc) Option {
	return func(d *docs) { d.albumTimer = after }
}

// WithRenames shares rename state with a Notifier so a status-message redraw can
// end a rename prompt shown on that message.
func WithRenames(r *Renames) Option {
	return func(d *docs) { d.renames = r.m }
}

// WithOrigins shares where cards were opened from with a Notifier, so a card it
// redraws keeps its «К списку».
func WithOrigins(o *Origins) Option {
	return func(d *docs) { d.origins = o.m }
}

// WithExportPace replaces the pauses of an export: file follows a single file,
// perAlbumFile is multiplied by the size of the album before it; used by tests.
func WithExportPace(file, perAlbumFile time.Duration) Option {
	return func(d *docs) { d.pauseFile, d.pauseAlbum = file, perAlbumFile }
}

// WithBotUsername sets the bot's @username named in the texts that explain the
// inline mode; without it those lines are left out.
func WithBotUsername(name string) Option {
	return func(d *docs) { d.botUsername = name }
}

// WithToolsBot sets the username of Most Tools, offered for one-off work on the
// start screen of /convert and in the help on PDFs; without it there is no offer.
func WithToolsBot(username string) Option {
	return func(d *docs) { d.toolsBot = username }
}

// WithPrivacyURL sets the link to the privacy page named in /help and /settings;
// without it those lines are left out.
func WithPrivacyURL(url string) Option {
	return func(d *docs) { d.privacyURL = url }
}

// WithCustomEmoji turns the custom emoji of texts and buttons on (the default)
// or off; ordinary emoji then take their place.
func WithCustomEmoji(on bool) Option {
	return func(d *docs) { d.plainEmoji = !on }
}

// WithFeedbackChat sets the chat that receives user feedback and answers it; zero
// (the default) turns feedback off.
func WithFeedbackChat(chatID int64) Option {
	return func(d *docs) { d.feedbackChat = chatID }
}

// WithConnectAuth sets the authorizer of the explicit Google Drive connect
// button. It differs from the reconnect authorizer when that one follows the
// user's chosen cloud: a revoked Yandex choice must not turn the Google button
// into a Yandex link.
func WithConnectAuth(a Authorizer) Option {
	return func(d *docs) { d.connectAuth = a }
}

// WithYandex offers Yandex Disk next to Google Drive wherever the user chooses
// a cloud to connect; without it (Yandex not configured) there is Google Drive
// only. folder is the bot's app folder on Yandex Disk («Приложения/<folder>»),
// shown on the screen before Yandex's consent page.
func WithYandex(auth Authorizer, folder string) Option {
	return func(d *docs) { d.yandexAuth, d.yandexFolder = auth, folder }
}

// WithDriveFolder sets the Drive root folder name shown before Google's consent
// page; an empty name keeps the default.
func WithDriveFolder(name string) Option {
	return func(d *docs) {
		if name != "" {
			d.driveFolder = name
		}
	}
}
