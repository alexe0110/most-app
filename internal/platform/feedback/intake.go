package feedback

import (
	"context"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Owns matches a message that is feedback: any non-command message of a user in
// the mode, and the later parts of an album that started it. The bot registers
// it before the handlers that would save or search a message.
func (d *Desk) Owns(u *models.Update) bool {
	m := u.Message
	if m == nil || m.From == nil || m.Chat.Type != models.ChatTypePrivate || strings.HasPrefix(m.Text, "/") {
		return false
	}
	if _, ok := d.pending.Get(m.From.ID); ok {
		return true
	}
	if m.MediaGroupID == "" {
		return false
	}
	_, ok := d.groups.Get(groupKey(m.From.ID, m.MediaGroupID))
	return ok
}

// OnMessage takes a message Owns matched as feedback. Media the team can't take
// gets a refusal and keeps the mode, so the user can write again.
func (d *Desk) OnMessage(ctx context.Context, b *bot.Bot, u *models.Update) {
	m := u.Message
	user, ok := tg.UserIDFromContext(ctx)
	if !ok {
		return
	}
	if m.MediaGroupID != "" {
		d.onAlbumPart(ctx, b, m, user)
		return
	}
	if !accepts(m) {
		d.out(b).Send(ctx, m.Chat.ID, d.texts.Unsupported)
		return
	}
	entry, ok := d.pending.Take(m.From.ID)
	if !ok {
		return // the mode ended while the update was on its way
	}
	d.send(ctx, b, request{user: user, from: m.From, chatID: m.Chat.ID, ids: []int{m.ID}, entry: entry})
}

// accepts reports a message the team can read: text, a photo or a file.
func accepts(m *models.Message) bool {
	return !otherMedia(m) && (m.Text != "" || len(m.Photo) > 0 || m.Document != nil)
}

// otherMedia reports media the desk does not take. An animation also carries a
// document, so it must be refused by name. Most Files refuses to store the same
// list (docsbot/telegram unsupportedMedia); platform never imports a bot, hence
// the copy.
func otherMedia(m *models.Message) bool {
	return m.Voice != nil || m.Video != nil || m.VideoNote != nil || m.Audio != nil ||
		m.Sticker != nil || m.Animation != nil || m.Contact != nil || m.Location != nil || m.Poll != nil
}

// groupKey identifies an album of one user.
func groupKey(tgUser int64, group string) string {
	return strconv.FormatInt(tgUser, 10) + ":" + group
}

// claimGroup finds the mode of an album. The first part moves the mode from the
// user to the album; the group is set before the user's entry goes, so a part
// arriving in between still finds one of them. ok is false when the user is in
// no mode.
func (d *Desk) claimGroup(tgUser int64, group string) (entry Entry, ok bool) {
	d.claim.Lock()
	defer d.claim.Unlock()
	key := groupKey(tgUser, group)
	if e, known := d.groups.Get(key); known {
		return e, true
	}
	e, armed := d.pending.Get(tgUser)
	if !armed {
		return Entry{}, false
	}
	d.groups.Set(key, e)
	d.pending.Delete(tgUser)
	return e, true
}

// onAlbumPart collects the parts of an album; the whole album is sent as one
// request once the parts stop coming.
func (d *Desk) onAlbumPart(ctx context.Context, b *bot.Bot, m *models.Message, user string) {
	entry, ok := d.claimGroup(m.From.ID, m.MediaGroupID)
	if !ok {
		return
	}
	req := request{user: user, from: m.From, chatID: m.Chat.ID, entry: entry}
	accepted := accepts(m)
	detached := context.WithoutCancel(ctx) // the flush outlives this update
	d.albums.add(groupKey(m.From.ID, m.MediaGroupID), func(a *album) {
		a.req = req
		if len(a.ids) < maxParts {
			a.ids = append(a.ids, m.ID)
		}
		if !accepted {
			a.unsupported = true
		}
	}, func(a album) { d.flushAlbum(detached, b, a) })
}

// flushAlbum sends a collected album, or refuses it whole when a part is media
// the desk does not take; the mode is then given back to the user.
func (d *Desk) flushAlbum(ctx context.Context, b *bot.Bot, a album) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout) // the flush is outside any update deadline
	defer cancel()
	if a.unsupported {
		d.pending.Set(a.req.from.ID, a.req.entry)
		d.out(b).Send(ctx, a.req.chatID, d.texts.Unsupported)
		return
	}
	req := a.req
	req.ids = a.ids
	d.send(ctx, b, req)
}
