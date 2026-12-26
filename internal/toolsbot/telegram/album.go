package telegram

import (
	"context"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

const (
	albumLifetime = 10 * time.Second // from the first part to the answer
	// answeredTTL is how long a late part of a refused album stays unanswered:
	// Telegram redelivers an update that the bot could not take at once.
	answeredTTL = 10 * time.Minute
)

// albumKey names one album. Telegram documents no scope for media_group_id, so
// the chat is a part of the key.
type albumKey struct {
	chat  int64
	group string
}

// albums gives each album one answer. Memory only: a restart costs at most the
// answer to an album that was arriving, or a second one.
type albums struct {
	parts *tg.Groups[albumKey, received]

	mu       sync.Mutex // makes claim one step
	answered *tg.TTLMap[albumKey, struct{}]
}

// newAlbums waits for the parts as long as the support desk does: it fits any
// Telegram album.
func newAlbums(after tg.AfterFunc) *albums {
	return &albums{
		parts: tg.NewGroups[albumKey, received](tg.GroupLimits{
			Quiet: feedback.DefaultAlbumDebounce, Lifetime: albumLifetime, Open: tg.MaxStoreEntries,
		}, after),
		answered: tg.NewTTLMap[albumKey, struct{}](answeredTTL, tg.MaxStoreEntries, time.Now),
	}
}

// claim reports whether the album is still to be answered, and marks it.
func (a *albums) claim(key albumKey) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, done := a.answered.Get(key); done {
		return false
	}
	a.answered.Set(key, struct{}{})
	return true
}

func isAlbumPart(m *models.Message) bool { return m.MediaGroupID != "" }

// onAlbumPart takes one message of an album and puts off the answer until no more
// of them come.
func (h *handlers) onAlbumPart(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	key := albumKey{chat: m.Chat.ID, group: m.MediaGroupID}
	user := m.From.ID
	work := tg.AlbumContext(ctx) // the answer outlives this update
	h.albums.parts.Add(key,
		func(r *received) { r.take(m) },
		func(r received) { h.answerAlbum(work, b, key, user, r) },
	)
}

// answerAlbum runs on the timer's goroutine, outside the handlers' deadline. A
// late part of an album the bot works with is taken like any other image; of an
// album that got a refusal, it is not worth another one.
func (h *handlers) answerAlbum(work context.Context, b *bot.Bot, key albumKey, user int64, r received) {
	ctx, cancel := context.WithTimeout(work, tg.HandlerTimeout)
	defer cancel()
	if h.on() && r.files {
		h.onReceived(ctx, b, user, key.chat, r)
		return
	}
	if !h.albums.claim(key) {
		return
	}
	text := h.texts.otherMedia
	if r.files {
		text = textFile
	}
	h.send(ctx, b, key.chat, text)
}
