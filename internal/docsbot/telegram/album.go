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

// albumDBTimeout bounds each database call of a flush: its context is detached from
// the request, so it has no deadline of its own.
const albumDBTimeout = 5 * time.Second

// albumFile is a file of an album that waits for a category.
type albumFile struct {
	msgID int // the user's order: the updates can arrive out of it
	doc   docsbot.Document
}

// albumState is what the adapter has learned about one album so far. Only the
// in-flight picker is held in memory; the documents themselves are in the DB.
type albumState struct {
	chatID int64
	user   docsbot.UserID
	tgUser int64       // owner of the album's PDF token
	fresh  []albumFile // files awaiting a category; a file sent twice is one
	dups   int         // files that were already saved
	// refused counts the files over a limit; reject is the first refusal, shown once.
	refused int
	reject  docsbot.Reply
	failed  int // files not stored because of an error on our side
	group   string
	// caption is the album's one caption (Telegram puts it on a single element);
	// it names every element of the album. Never logged.
	caption  string
	nonImage bool // the album holds a file the PDF can't take
}

// newAlbums collects the parts of albums, by user and media_group_id. The wait
// is that of the support desk's albums: it fits any Telegram album.
func newAlbums(after tg.AfterFunc) *tg.Groups[string, albumState] {
	return tg.NewGroups[string, albumState](tg.GroupLimits{Quiet: feedback.DefaultAlbumDebounce, Open: tg.MaxStoreEntries}, after)
}

// collectAlbum records one received album file and schedules the single picker. rep
// is nil when the file could not be stored.
func (d *docs) collectAlbum(ctx context.Context, b *bot.Bot, m *models.Message, in docsbot.IncomingFile, rep docsbot.Reply) {
	chatID, msgID, user, group := m.Chat.ID, m.ID, in.UserID, in.MediaGroupID
	var tgUser int64
	if m.From != nil {
		tgUser = m.From.ID
	}
	caption := captionTitle(m.Caption)
	detached := tg.AlbumContext(ctx) // the flush outlives this update's request
	d.albums.Add(fmt.Sprintf("%s:%s", user, group), func(st *albumState) {
		st.chatID, st.user, st.tgUser, st.group = chatID, user, tgUser, group
		if st.caption == "" {
			st.caption = caption
		}
		if !isImage(in.Kind, in.MIME) {
			st.nonImage = true
		}
		switch r := rep.(type) {
		case nil:
			st.failed++
		case docsbot.NeedCategory:
			st.addFresh(albumFile{msgID: msgID, doc: r.Doc})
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

// addFresh adds a file awaiting a category; one sent twice keeps its first place.
func (st *albumState) addFresh(f albumFile) {
	i := slices.IndexFunc(st.fresh, func(known albumFile) bool { return known.doc.ID == f.doc.ID })
	if i < 0 {
		st.fresh = append(st.fresh, f)
		return
	}
	st.fresh[i].msgID = min(st.fresh[i].msgID, f.msgID)
}

// isImage reports a file that can be a page of a PDF.
func isImage(kind docsbot.Kind, mime string) bool {
	return kind == docsbot.KindPhoto || fileop.SupportedImageMIME(mime)
}

// allImages reports whether every document can be a page of a PDF.
func allImages(docs []docsbot.Document) bool {
	return !slices.ContainsFunc(docs, func(doc docsbot.Document) bool { return !isImage(doc.Kind, doc.MIME) })
}

// flushAlbum sends the one category picker for an album, or the choice before
// it, and the limit notice if any file was refused. A captioned album is titled
// first, so the picker's documents already have names.
func (d *docs) flushAlbum(ctx context.Context, b *bot.Bot, st albumState) {
	slices.SortStableFunc(st.fresh, func(a, b albumFile) int { return a.msgID - b.msgID })
	d.titleAlbum(ctx, st)
	pending, known := d.albumPending(ctx, st)
	offered := known && d.offersPDF(st, pending)
	var question string
	var kb *models.InlineKeyboardMarkup
	switch {
	case offered:
		question = textAlbumChoice
		if st.dups > 0 {
			question = textAlbumChoiceNew
		}
	case len(pending) > 0:
		question = albumQuestion(pending)
		kb = categoryKeyboard(actCategoryGroup, pending[0].ID)
	case st.failed > 0:
		kb = d.problemKeyboard("receive_document") // as for a single file
	}
	text := albumText(st, pending, question)
	if offered {
		kb = d.offerPDF(st, pending[0].ID, text)
	}
	if text != "" {
		d.out(b).Send(ctx, st.chatID, text, kb)
	}
	if text, ok := rejectionText(st.reject); ok {
		d.out(b).Send(ctx, st.chatID, text)
	}
}

// albumPending is what the album's picker will save: the pending documents of its
// group in the database. They may be more than this album brought (those of an
// earlier album with the same file joined it) or fewer (saved, or gone to a newer
// album, since). When the read fails, known is false and it is what the album brought.
func (d *docs) albumPending(ctx context.Context, st albumState) (pending []docsbot.Document, known bool) {
	if len(st.fresh) == 0 {
		return nil, true
	}
	ctx, cancel := context.WithTimeout(ctx, albumDBTimeout)
	defer cancel()
	pending, err := d.svc.PendingAlbum(ctx, st.user, st.group)
	if err == nil {
		return pending, true
	}
	d.log.ErrorContext(ctx, "list pending album", "err", err, "user_id", st.user, "group", st.group)
	for _, f := range st.fresh {
		pending = append(pending, f.doc)
	}
	return pending, false
}

// albumQuestion asks for the category of what the picker will save.
func albumQuestion(pending []docsbot.Document) string {
	switch {
	case len(pending) == 1:
		return textChooseCategory
	case allImages(pending):
		return textChooseCategoryPhotos
	default:
		return textChooseCategoryGroup
	}
}

// albumText (HTML) says what waits for a category, and what else the album brought:
// files saved before, refused or lost to an error. Then it asks question. It is ""
// when there is nothing to say but the reason of a refusal, a message of its own.
func albumText(st albumState, pending []docsbot.Document, question string) string {
	if len(pending) == 0 && st.dups == 0 && st.failed == 0 {
		return ""
	}
	var parts, rest []string
	switch n := len(pending); {
	case n == 1:
		parts = append(parts, pickerHead(pending[0]))
	case n > 1 && allImages(pending):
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
	if st.failed > 0 {
		rest = append(rest, fmt.Sprintf(textAlbumFailed, st.failed))
	}
	if len(rest) > 0 {
		parts = append(parts, strings.Join(rest, "\n"))
	}
	if question != "" {
		parts = append(parts, askNew(question))
	}
	return strings.Join(parts, "\n\n")
}

// titleAlbum numbers a captioned album's pending documents after the caption, in the
// order of its messages. A lone document already carries the caption as its title. A
// failure leaves the automatic titles and must not block the picker.
func (d *docs) titleAlbum(ctx context.Context, st albumState) {
	if st.caption == "" || len(st.fresh) < 2 {
		return
	}
	ordered := make([]docsbot.Document, len(st.fresh))
	for i, f := range st.fresh {
		ordered[i] = f.doc
	}
	ctx, cancel := context.WithTimeout(ctx, albumDBTimeout)
	defer cancel()
	if err := d.svc.TitleAlbum(ctx, st.user, st.group, st.caption, ordered); err != nil {
		d.log.ErrorContext(ctx, "title album", "err", err, "user_id", st.user, "group", st.group)
	}
}

// offersPDF reports whether the album gets the "one PDF or one by one" choice: two or
// more fresh files, all of them images and stored, and nothing else in the group,
// since the second answer saves all of it. Without a sender (tgUser 0) there is nobody
// to own the PDF token, so the album is saved one by one.
func (d *docs) offersPDF(st albumState, pending []docsbot.Document) bool {
	return d.albumPDFs != nil && st.tgUser != 0 && len(st.fresh) >= 2 &&
		!st.nonImage && st.refused == 0 && st.failed == 0 && st.broughtAll(pending)
}

// broughtAll reports whether pending is exactly the album's own fresh files.
func (st albumState) broughtAll(pending []docsbot.Document) bool {
	return len(pending) == len(st.fresh) && !slices.ContainsFunc(st.fresh, func(f albumFile) bool {
		return !slices.ContainsFunc(pending, func(doc docsbot.Document) bool { return doc.ID == f.doc.ID })
	})
}

// offerPDF remembers the album for the "one PDF" button and returns the keyboard of
// the choice; photo is any of the album, question the message (HTML) the keyboard is for.
func (d *docs) offerPDF(st albumState, photo docsbot.DocumentID, question string) *models.InlineKeyboardMarkup {
	images := make([]converter.AlbumImage, len(st.fresh))
	for i, f := range st.fresh {
		images[i] = converter.AlbumImage{MsgID: f.msgID, FileID: f.doc.TgFileID, Size: f.doc.FileSize, DocumentID: f.doc.ID}
	}
	token := tg.NewToken()
	return d.albumPDFs.RegisterAlbum(converter.AlbumOffer{
		Token: token, User: st.user, TgUser: st.tgUser, Group: st.group, Caption: st.caption, Images: images,
		Question: question, Naming: docCB(actPDFName, photo, token), Each: docCB(actGroupPick, photo),
	})
}

// onGroupPick turns the album choice, offered for photos only, into the category
// picker for the whole album: d:gpk:<docID>. The picker names no term: the photos have
// been waiting since they were sent.
func (d *docs) onGroupPick(ctx context.Context, b *bot.Bot, p press) {
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	if d.albumPDFs != nil {
		d.albumPDFs.KeepPhotos(p.user, id)
	}
	text := emoji.Photos.Tag() + " <b>" + textChooseCategoryPhotos + "</b>"
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, categoryKeyboard(actCategoryGroup, id))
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
