package telegram

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/feedback"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// albumTitleTimeout bounds the one database write that numbers an album.
const albumTitleTimeout = 5 * time.Second

// albumState is what the adapter has learned about one album so far. Only the
// in-flight picker is held in memory; the documents themselves are in the DB.
type albumState struct {
	chatID int64
	user   docsbot.UserID
	tgUser int64                // owner of the album's PDF token
	pick   docsbot.Document     // document the picker's buttons carry
	fresh  []docsbot.DocumentID // documents awaiting a category; a file sent twice is one
	dups   int                  // files that were already saved
	// refused counts the files over a limit; reject is the first refusal, shown once.
	refused int
	reject  docsbot.Reply
	group   string
	// caption is the album's one caption (Telegram puts it on a single element);
	// it names every element of the album. Never logged.
	caption  string
	images   []converter.AlbumImage // fresh image files, for the PDF offer
	nonImage bool                   // the album holds a file the PDF can't take
}

// newAlbums collects the parts of albums, by user and media_group_id. The wait
// is that of the support desk's albums: it fits any Telegram album.
func newAlbums(after tg.AfterFunc) *tg.Groups[string, albumState] {
	return tg.NewGroups[string, albumState](tg.GroupLimits{Quiet: feedback.DefaultAlbumDebounce, Open: tg.MaxStoreEntries}, after)
}

// collectAlbum records one received album file and schedules the single picker.
func (d *docs) collectAlbum(ctx context.Context, b *bot.Bot, m *models.Message, rep docsbot.Reply, in docsbot.IncomingFile) {
	chatID, msgID, user, group := m.Chat.ID, m.ID, in.UserID, in.MediaGroupID
	var tgUser int64
	if m.From != nil {
		tgUser = m.From.ID
	}
	caption := captionTitle(m.Caption)
	detached := tg.AlbumContext(ctx) // the flush outlives this update's request
	isImage := in.Kind == docsbot.KindPhoto || fileop.SupportedImageMIME(in.MIME)
	d.albums.Add(fmt.Sprintf("%s:%s", user, group), func(st *albumState) {
		st.chatID, st.user, st.tgUser, st.group = chatID, user, tgUser, group
		if st.caption == "" {
			st.caption = caption
		}
		if !isImage {
			st.nonImage = true
		}
		switch r := rep.(type) {
		case docsbot.NeedCategory:
			if slices.Contains(st.fresh, r.Doc.ID) {
				return
			}
			st.fresh = append(st.fresh, r.Doc.ID)
			if isImage {
				st.images = append(st.images, converter.AlbumImage{
					MsgID: msgID, FileID: in.FileID, Size: in.FileSize, DocumentID: r.Doc.ID,
				})
			}
			// Prefer a document of this album: the picker saves the album of its anchor.
			if st.pick.ID == "" || (r.Doc.MediaGroupID == group && st.pick.MediaGroupID != group) {
				st.pick = r.Doc
			}
		case docsbot.AlreadySaved:
			st.dups++
		default:
			st.refused++
			if st.reject == nil {
				st.reject = rep
			}
		}
	}, func(st albumState) { d.flushAlbum(detached, b, st) })
}

// flushAlbum sends the one category picker for an album, or the choice before
// it, and the limit notice if any file was refused. A captioned album is titled
// first, so the picker's documents already have names.
func (d *docs) flushAlbum(ctx context.Context, b *bot.Bot, st albumState) {
	d.titleAlbum(ctx, st)
	switch {
	case d.offersPDF(st):
		token := d.albumPDFs.RegisterAlbum(st.user, st.tgUser, st.group, st.images)
		d.out(b).Send(ctx, st.chatID, albumText(st, textAlbumChoice), albumChoiceKeyboard(token, st.pick.ID))
	case len(st.fresh) > 0:
		question := textChooseCategoryGroup
		switch len(st.fresh) {
		case 1:
			question = textChooseCategory
		case len(st.images):
			question = textChooseCategoryPhotos
		}
		d.out(b).Send(ctx, st.chatID, albumText(st, question), categoryKeyboard(actCategoryGroup, st.pick.ID))
	case st.dups > 0:
		d.out(b).Send(ctx, st.chatID, albumText(st, ""))
	}
	if text, ok := rejectionText(st.reject); ok {
		d.out(b).Send(ctx, st.chatID, text)
	}
}

// albumText (HTML) says what an album brought, telling the new files from the
// already saved and the refused ones, then asks question.
func albumText(st albumState, question string) string {
	var parts, rest []string
	switch n := len(st.fresh); {
	case n == 1:
		parts = append(parts, pickerHead(st.pick))
	case n > 1 && len(st.images) == n:
		parts = append(parts, emoji.Photos.Tag()+" "+fmt.Sprintf(textAlbumHead, n, plural(n, pluralPhotoOne, pluralPhotoFew, pluralPhotoMany)))
	case n > 1:
		parts = append(parts, emoji.File.Tag()+" "+fmt.Sprintf(textAlbumHead, n, plural(n, pluralFileOne, pluralFileFew, pluralFileMany)))
	}
	if st.dups > 0 {
		rest = append(rest, fmt.Sprintf(textAlbumDuplicates, st.dups))
	}
	if st.refused > 0 {
		rest = append(rest, fmt.Sprintf(textAlbumRefused, st.refused))
	}
	if len(rest) > 0 {
		parts = append(parts, strings.Join(rest, "\n"))
	}
	if question != "" {
		parts = append(parts, question)
	}
	return strings.Join(parts, "\n\n")
}

// titleAlbum numbers a captioned album's pending documents after the caption.
// A lone document already carries the caption as its title. A failure leaves the
// automatic titles and must not block the picker.
func (d *docs) titleAlbum(ctx context.Context, st albumState) {
	if st.caption == "" || len(st.fresh) < 2 {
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
	return d.albumPDFs != nil && st.tgUser != 0 && len(st.fresh) >= 2 && len(st.images) == len(st.fresh) &&
		!st.nonImage && st.reject == nil
}

// onGroupPick turns the album choice, offered for photos only, into the category
// picker for the whole album: d:gpk:<docID>.
func (d *docs) onGroupPick(ctx context.Context, b *bot.Bot, p press) {
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	text := emoji.Photos.Tag() + " <b>" + textChooseCategoryPhotos + "</b>"
	d.out(b).Edit(ctx, chatID, msgID, text, categoryKeyboard(actCategoryGroup, id))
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
