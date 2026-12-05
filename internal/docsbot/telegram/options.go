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

// WithYandexAuth enables the Yandex Disk connect button of /settings, shown
// while no cloud is chosen; without it (Yandex not configured) there is none.
func WithYandexAuth(a Authorizer) Option {
	return func(d *docs) { d.yandexAuth = a }
}

// WithDriveFolder sets the Drive root folder name shown in /start and /settings;
// an empty name keeps the default.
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
