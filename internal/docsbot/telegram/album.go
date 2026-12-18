package telegram

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// albumDebounce is how long the adapter waits after the last photo of an album
// before it asks for one category for the whole album.
const albumDebounce = 1500 * time.Millisecond

// albumTitleTimeout bounds the one database write that numbers an album.
const albumTitleTimeout = 5 * time.Second

// albumState is what the adapter has learned about one album so far. Only the
// in-flight picker is held in memory; the documents themselves are in the DB.
type albumState struct {
	chatID  int64
	user    docsbot.UserID
	tgUser  int64              // owner of the album's PDF token
	pickDoc docsbot.DocumentID // document the picker's buttons carry
	// pickDocGroup is that document's own album, to prefer one of this album.
	pickDocGroup string
	fresh        int           // documents awaiting a category
	dups         int           // files that were already saved
	reject       docsbot.Reply // first limit rejection, shown once
	group        string
	// caption is the album's one caption (Telegram puts it on a single element);
	// it names every element of the album. Never logged.
	caption  string
	images   []converter.AlbumImage // fresh image files, for the PDF offer
	nonImage bool                   // the album holds a file the PDF can't take
	stop     func() bool
}

// albumBuffer debounces albums per media_group_id.
type albumBuffer struct {
	mu    sync.Mutex
	after AfterFunc
	m     map[string]*albumState
}

func newAlbumBuffer() *albumBuffer {
	return &albumBuffer{after: realAfterFunc, m: map[string]*albumState{}}
}

// add applies update to the album's state and (re)arms the flush timer; flush
// runs once, albumDebounce after the last add, with a snapshot of the state.
func (a *albumBuffer) add(key string, update func(*albumState), flush func(albumState)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.m[key]
	if st == nil {
		st = &albumState{}
		a.m[key] = st
	}
	update(st)
	if st.stop != nil {
		st.stop()
	}
	st.stop = a.after(albumDebounce, func() {
		a.mu.Lock()
		if a.m[key] != st {
			a.mu.Unlock()
			return
		}
		delete(a.m, key)
		snapshot := *st
		a.mu.Unlock()
		flush(snapshot)
	})
}

// collectAlbum records one received album file and schedules the single picker.
func (d *docs) collectAlbum(ctx context.Context, b *bot.Bot, m *models.Message, rep docsbot.Reply, in docsbot.IncomingFile) {
	chatID, msgID, user, group := m.Chat.ID, m.ID, in.UserID, in.MediaGroupID
	var tgUser int64
	if m.From != nil {
		tgUser = m.From.ID
	}
	caption := captionTitle(m.Caption)
	detached := context.WithoutCancel(ctx) // the flush outlives this update's request
	isImage := in.Kind == docsbot.KindPhoto || converter.SupportedImageMIME(in.MIME)
	d.albums.add(fmt.Sprintf("%s:%s", user, group), func(st *albumState) {
		st.chatID, st.user, st.tgUser, st.group = chatID, user, tgUser, group
		if st.caption == "" {
			st.caption = caption
		}
		if !isImage {
			st.nonImage = true
		}
		switch r := rep.(type) {
		case docsbot.NeedCategory:
			st.fresh++
			if isImage {
				st.images = append(st.images, converter.AlbumImage{
					MsgID: msgID, FileID: in.FileID, Size: in.FileSize, DocumentID: r.Doc.ID,
				})
			}
			// Prefer a document of this album: the picker saves the album of its anchor.
			if st.pickDoc == "" || (r.Doc.MediaGroupID == group && st.pickDocGroup != group) {
				st.pickDoc, st.pickDocGroup = r.Doc.ID, r.Doc.MediaGroupID
			}
		case docsbot.AlreadySaved:
			st.dups++
		default:
			if st.reject == nil {
				st.reject = rep
			}
		}
	}, func(st albumState) { d.flushAlbum(detached, b, st) })
}

// flushAlbum sends the one category picker for an album, with a count of the
// files that were already saved, and the limit notice if any file was refused.
// A captioned album is titled first, so the picker's documents already have names.
func (d *docs) flushAlbum(ctx context.Context, b *bot.Bot, st albumState) {
	d.titleAlbum(ctx, st)
	switch {
	case d.offersPDF(st):
		text := fmt.Sprintf(textAlbumChoice, st.fresh, plural(st.fresh, pluralImageOne, pluralImageFew, pluralImageMany))
		if st.dups > 0 {
			text += "\n\n" + fmt.Sprintf(textAlbumDuplicates, st.dups)
		}
		token := d.albumPDFs.RegisterAlbum(st.user, st.tgUser, st.group, st.images)
		d.out(b).Send(ctx, st.chatID, text, tg.WithKeyboard(albumChoiceKeyboard(token, st.pickDoc)))
	case st.fresh > 0:
		text := textChooseCategory
		if st.fresh > 1 {
			text = fmt.Sprintf(textChooseCategoryGroup, st.fresh, plural(st.fresh, pluralFileOne, pluralFileFew, pluralFileMany))
		}
		if st.dups > 0 {
			text += "\n\n" + fmt.Sprintf(textAlbumDuplicates, st.dups)
		}
		d.out(b).Send(ctx, st.chatID, text, tg.WithKeyboard(categoryKeyboard(actCategoryGroup, st.pickDoc)))
	case st.dups > 0:
		d.out(b).Send(ctx, st.chatID, fmt.Sprintf(textAlbumDuplicates, st.dups))
	}
	if text, ok := rejectionText(st.reject); ok {
		d.out(b).Send(ctx, st.chatID, text)
	}
}

// titleAlbum numbers a captioned album's pending documents after the caption.
// A lone document already carries the caption as its title. A failure leaves the
// automatic titles and must not block the picker.
func (d *docs) titleAlbum(ctx context.Context, st albumState) {
	if st.caption == "" || st.fresh < 2 {
		return
	}
	// The flush context is detached from the request, so it has no deadline of its own.
	ctx, cancel := context.WithTimeout(ctx, albumTitleTimeout)
	defer cancel()
	if err := d.svc.TitleAlbum(ctx, st.user, st.group, st.caption); err != nil {
		d.log.ErrorContext(ctx, "title album", "err", err, "user_id", st.user, "group", st.group)
	}
}

// offersPDF reports whether the album gets the "one PDF or one by one" choice:
// two or more fresh files, all of them images, none refused. Without a sender
// (tgUser 0) there is nobody to own the PDF token, so the album is saved one by one.
func (d *docs) offersPDF(st albumState) bool {
	return d.albumPDFs != nil && st.tgUser != 0 && st.fresh >= 2 && len(st.images) == st.fresh &&
		!st.nonImage && st.reject == nil
}

// onGroupPick turns the album choice into the category picker for the whole
// album: d:gpk:<docID>.
func (d *docs) onGroupPick(ctx context.Context, b *bot.Bot, p press) {
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	d.out(b).Edit(ctx, chatID, msgID, textChooseCategoryAlbum, tg.WithKeyboard(categoryKeyboard(actCategoryGroup, id)))
}

// rejectionText is the notice for an intake limit reply.
func rejectionText(rep docsbot.Reply) (string, bool) {
	switch rep.(type) {
	case docsbot.TooManyPending:
		return textTooManyPending, true
	case docsbot.RateLimited:
		return textRateLimited, true
	case docsbot.QuotaExceeded:
		return fmt.Sprintf(textQuotaExceeded, docsbot.MaxDocumentsPerUser), true
	}
	return "", false
}
