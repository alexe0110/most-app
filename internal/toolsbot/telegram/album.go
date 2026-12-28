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
	// answeredTTL is how long a late part of an answered album is told from a new
	// album: Telegram redelivers an update that the bot could not take at once.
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

	mu       sync.Mutex                 // makes claim one step
	answered *tg.TTLMap[albumKey, bool] // true: its files went into a draft
}

// newAlbums waits for the parts as long as the support desk does: it fits any
// Telegram album.
func newAlbums(after tg.AfterFunc) *albums {
	return &albums{
		parts: tg.NewGroups[albumKey, received](tg.GroupLimits{
			Quiet: feedback.DefaultAlbumDebounce, Lifetime: albumLifetime, Open: tg.MaxStoreEntries,
		}, after),
		answered: tg.NewTTLMap[albumKey, bool](answeredTTL, tg.MaxStoreEntries, time.Now),
	}
}

// claim reports whether the album is still to be answered, and marks it.
func (a *albums) claim(key albumKey) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, done := a.answered.Get(key); done {
		return false
	}
	a.answered.Set(key, false)
	return true
}

// inDraft reports whether files of the album went into a draft.
func (a *albums) inDraft(key albumKey) bool {
	taken, _ := a.answered.Get(key)
	return taken
}

// drop forgets the albums that are arriving in the chat, with the parts still to
// come, and reports whether there were any.
func (a *albums) drop(chat int64) bool {
	var dropped []albumKey
	a.parts.Drop(func(key albumKey) bool {
		if key.chat != chat {
			return false
		}
		dropped = append(dropped, key)
		return true
	})
	for _, key := range dropped {
		a.answered.Set(key, false)
	}
	return len(dropped) > 0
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
		func(r *received) { r.take(m, h.Svc.Operations()) },
		func(r received) { h.answerAlbum(work, b, key, user, r) },
	)
}

// answerAlbum runs on the timer's goroutine, outside the handlers' deadline. An
// album gets one answer, so its late parts get none; only a late photo or file of
// an album that went into a draft does: it joins the album or, if that is not there any
// more, is handled like one sent on its own.
func (h *handlers) answerAlbum(work context.Context, b *bot.Bot, key albumKey, user int64, r received) {
	ctx, cancel := context.WithTimeout(work, tg.HandlerTimeout)
	defer cancel()
	late := !h.albums.claim(key)
	if late && (!r.any || !h.albums.inDraft(key)) {
		return
	}
	if h.on() && r.any {
		res := h.accept(user, key.chat, r, late)
		if res.taken > 0 {
			h.albums.answered.Set(key, true)
		}
		h.answerReceived(ctx, b, user, key.chat, r, res)
		return
	}
	text := h.texts.otherMedia
	if r.any {
		text = textFile
	}
	h.send(ctx, b, key.chat, text)
}
