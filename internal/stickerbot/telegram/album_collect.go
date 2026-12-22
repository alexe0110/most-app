package telegram

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// newAlbumGroups collects the parts of albums. The wait is that of the support
// desk's albums: it fits any Telegram album.
func newAlbumGroups(after tg.AfterFunc) *tg.Groups[albumKey, collected] {
	return tg.NewGroups[albumKey, collected](tg.GroupLimits{
		Quiet: feedback.DefaultAlbumDebounce, Lifetime: albumLifetime, Open: tg.MaxStoreEntries,
	}, after)
}

func ownsAlbum(u *models.Update) bool {
	return u.Message != nil && u.Message.MediaGroupID != "" && u.Message.From != nil
}

// workOf is the context for what outlives the update of ctx, a flush or a batch:
// the same user, no deadline, an end on forced shutdown.
func workOf(ctx context.Context) context.Context {
	work := tg.AlbumContext(ctx)
	if id, ok := tg.UserIDFromContext(ctx); ok {
		work = tg.ContextWithUserID(work, id)
	}
	return work
}

// onAlbumPart collects one message of an album. Late ones go the same way: what
// to do with them is decided once they stop coming, under the dialogue lock.
func (h *handlers) onAlbumPart(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	if _, ok := userOf(ctx, m.From); !ok {
		return
	}
	key := albumKey{user: m.From.ID, chat: m.Chat.ID, group: m.MediaGroupID}
	part, work := partOf(m), workOf(ctx)
	first := false // the first picture of a new album
	h.groups.Add(key, func(c *collected) {
		first = isPicture(part) && !slices.ContainsFunc(c.parts, isPicture)
		c.add(part, h.st.now())
	}, func(c collected) { h.flushAlbum(work, b, key, c) })
	if !first {
		return
	}
	unlock, locked := h.st.lock(ctx, m.From.ID)
	if !locked {
		return
	}
	defer unlock()
	if _, known := h.st.albums.Get(key); !known {
		h.st.titles.Delete(m.From.ID) // like a lone picture, it ends the wait for a title
	}
}

// flushAlbum runs on the timer's goroutine, outside the handlers' deadline.
func (h *handlers) flushAlbum(work context.Context, b *bot.Bot, key albumKey, c collected) {
	ctx, cancel := context.WithTimeout(work, tg.HandlerTimeout)
	defer cancel()
	if then := h.placeAlbum(ctx, work, b, key, c); then != nil {
		then()
	}
}

// placeAlbum decides what the collected parts are, under the dialogue lock: a new
// album, or late parts of one the bot knows. The caller runs what it returns, if
// anything: that part does without the lock.
func (h *handlers) placeAlbum(ctx, work context.Context, b *bot.Bot, key albumKey, c collected) func() {
	unlock, locked := h.st.lock(ctx, key.user)
	if !locked {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) { // not a shutdown: there is someone to tell
			h.show(ctx, b, key.chat, 0, textFailed)
		}
		return nil
	}
	defer unlock()
	if h.st.forgotten(key.user, c) {
		return nil
	}
	a, known := h.st.albums.Get(key)
	a.key = key
	parts := a.fresh(c.parts)
	switch {
	case len(parts) == 0:
		return nil
	case !known || a.stage == albumEmpty:
		return h.openAlbum(ctx, work, b, a, parts)
	case a.stage == albumWaiting || h.reopenSingle(&a, parts):
		skips := a.skips
		a.take(parts)
		a.noted = a.noted && a.skips == skips
		return h.askOrStart(ctx, work, b, a, parts)
	}
	h.tooLate(ctx, b, a, parts)
	return nil
}

// openAlbum starts on a new album. One image goes the ordinary way of a picture.
// It becomes the user's newest picture right here, under the lock, so an image of
// the album that comes a moment later finds it.
func (h *handlers) openAlbum(ctx, work context.Context, b *bot.Bot, a album, parts []albumPart) func() {
	told := a.noted // the parts met before had no image, and the user knows
	a.skips, a.noted = albumSkips{}, false
	a.take(parts)
	switch len(a.images) {
	case 0:
		a.noted = true
		h.st.setAlbum(&a)
		if !told {
			h.show(ctx, b, a.key.chat, 0, noImageText(a.skips))
		}
		return nil
	case 1:
		if notes := skipText(a.skips); notes != "" {
			h.show(ctx, b, a.key.chat, 0, notes)
		}
		img := a.images[0]
		tok, then := h.startPicture(ctx, b, picture{
			owner: a.key.user, chat: a.key.chat, fileID: img.fileID, labelled: img.labelled, emoji: captionEmoji(parts),
		})
		a.stage, a.noted, a.single = albumSingle, true, tok
		h.st.setAlbum(&a)
		return then
	}
	return h.askOrStart(ctx, work, b, a, parts)
}

// askOrStart starts an album whose caption is emoji; otherwise it asks for them,
// or shows the question again with the images that joined.
func (h *handlers) askOrStart(ctx, work context.Context, b *bot.Bot, a album, parts []albumPart) func() {
	if emoji := captionEmoji(parts); emoji != nil {
		a.below = a.msg != 0
		return h.startAlbum(work, b, a, emoji)
	}
	h.askAlbum(ctx, b, a)
	return nil
}

// askAlbum shows the album's question, under the dialogue lock. If the question
// may not have arrived, the album waits all the same: its buttons may be there.
func (h *handlers) askAlbum(ctx context.Context, b *bot.Bot, a album) {
	a.stage = albumWaiting
	h.st.setAlbum(&a)
	text := strings.Join(nonEmpty(a.intro, skipText(a.skips), askText(len(a.images))), "\n\n")
	old := a.msg
	a.msg = h.show(ctx, b, a.key.chat, old, text, tg.WithKeyboard(albumKeyboard(a.tok, packRows(a.packs, h.Svc.ShortTitle))))
	if a.msg == 0 || a.msg != old {
		h.st.askedNow(a.key.user, prompt{album: a.key})
	}
	a.noted = true
	h.st.albums.Set(a.key, a)
}

// reopenSingle turns an album that looked like one image back into an album when
// another image of it comes, if the first one still waits for its first choice,
// or for its question: that one is then never asked (promptImage).
func (h *handlers) reopenSingle(a *album, parts []albumPart) bool {
	if a.stage != albumSingle || !hasImage(parts) {
		return false
	}
	if _, used := h.st.used.Get(a.single); used || !h.st.latest(a.single, a.key.user) {
		return false
	}
	d, _ := h.st.peek(a.single, a.key.user) // none before the question: the zero draft is unchanged
	if d.stage != stageEmoji || d.revision != 0 {
		return false
	}
	h.st.discardImage(a.key.user)
	h.st.askedInstead(a.key.user, prompt{image: a.single}, prompt{album: a.key})
	a.msg = d.msg
	a.skips = albumSkips{} // the user has read about them
	return true
}

// tooLate tells once that parts of an album came after its choice was made.
func (h *handlers) tooLate(ctx context.Context, b *bot.Bot, a album, parts []albumPart) {
	for _, p := range parts {
		a.see(p)
	}
	told := a.late
	text := textAlbumLate
	if !hasImage(parts) {
		var other album
		other.take(parts)
		text = skipText(other.skips)
	} else {
		a.late = true
	}
	h.st.albums.Set(a.key, a)
	if !told {
		h.show(ctx, b, a.key.chat, 0, text)
	}
}
