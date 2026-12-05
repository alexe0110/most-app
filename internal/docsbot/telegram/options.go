package telegram

import (
	"time"
)

// AfterFunc schedules f to run after d and returns a function that cancels it
// (reporting whether it was cancelled in time), like time.AfterFunc. Injected so
// tests can fire the album debounce deterministically.
type AfterFunc func(d time.Duration, f func()) (stop func() bool)

// Option tunes the docs adapter at Register.
type Option func(*docs)

// WithAlbumTimer replaces the album debounce timer; used by tests.
func WithAlbumTimer(after AfterFunc) Option {
	return func(d *docs) { d.albums.after = after }
}

// WithRenames shares rename state with a Notifier so a status-message redraw can
// end a rename prompt shown on that message.
func WithRenames(r *Renames) Option {
	return func(d *docs) { d.renames = r.m }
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

// WithPrivacyURL sets the link to the privacy page named in /help and /settings;
// without it those lines are left out.
func WithPrivacyURL(url string) Option {
	return func(d *docs) { d.privacyURL = url }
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

// WithYandexAuth offers Yandex Disk next to Google Drive wherever the user
// chooses a cloud to connect; without it (Yandex not configured) there is
// Google Drive only. Set WithYandexFolder with it.
func WithYandexAuth(a Authorizer) Option {
	return func(d *docs) { d.yandexAuth = a }
}

// WithYandexFolder sets the name of the bot's app folder on Yandex Disk
// («Приложения/<name>»), shown on the screen before Yandex's consent page.
func WithYandexFolder(name string) Option {
	return func(d *docs) { d.yandexFolder = name }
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

func realAfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}
