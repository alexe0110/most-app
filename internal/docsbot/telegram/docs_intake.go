package telegram

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// incomingFile reads the file out of a message; ok is false for a non-file one.
func incomingFile(m *models.Message, user docsbot.UserID) (docsbot.IncomingFile, bool) {
	switch {
	case len(m.Photo) > 0:
		p := m.Photo[len(m.Photo)-1] // Telegram sorts sizes ascending
		return docsbot.IncomingFile{
			UserID: user, Kind: docsbot.KindPhoto,
			FileID: p.FileID, FileUniqueID: p.FileUniqueID, Title: photoTitle(m),
			FileSize: int64(p.FileSize), MIME: "", MediaGroupID: m.MediaGroupID,
			Width: p.Width, Height: p.Height,
		}, true
	case m.Document != nil:
		return docsbot.IncomingFile{
			UserID: user, Kind: docsbot.KindDocument,
			FileID: m.Document.FileID, FileUniqueID: m.Document.FileUniqueID, Title: documentTitle(m),
			FileSize: m.Document.FileSize, MIME: m.Document.MimeType, MediaGroupID: m.MediaGroupID,
		}, true
	default:
		return docsbot.IncomingFile{}, false
	}
}

// documentTitle is the first line of the caption, else the file name without its
// extension; "" when neither exists (the domain then assigns a default name).
func documentTitle(m *models.Message) string {
	if t := captionTitle(m.Caption); t != "" {
		return t
	}
	if m.Document.FileName != "" {
		return docsbot.TrimExt(m.Document.FileName)
	}
	return ""
}

// photoTitle is the first line of the caption, "" when absent.
func photoTitle(m *models.Message) string {
	return captionTitle(m.Caption)
}

// captionTitle is the first line of a caption that is visible after the domain's
// own normalization; "" when there is none. Checking with NormalizeTitle, not
// TrimSpace, keeps a line of zero-width characters from hiding the file name.
func captionTitle(caption string) string {
	for line := range strings.SplitSeq(caption, "\n") {
		if title := docsbot.NormalizeTitle(line); title != "" {
			return title
		}
	}
	return ""
}

// receive stores an incoming file and asks for a category (or reports a dup).
func (d *docs) receive(ctx context.Context, b *bot.Bot, u *models.Update) {
	user, ok := userID(ctx)
	if !ok {
		return
	}
	in, ok := incomingFile(u.Message, user)
	if !ok {
		return
	}
	chatID := u.Message.Chat.ID
	rep, err := d.svc.Receive(ctx, in)
	if err != nil {
		d.fail(ctx, b, chatID, "receive document", err)
		return
	}
	if in.MediaGroupID != "" {
		d.logReceived(ctx, user, rep)
		d.collectAlbum(ctx, b, u.Message, rep, in)
		return
	}
	switch r := rep.(type) {
	case docsbot.NeedCategory:
		d.logReceived(ctx, user, rep)
		d.out(b).Send(ctx, chatID, pickerText(r.Doc), pickerKeyboard(r.Doc))
	case docsbot.AlreadySaved:
		d.logReceived(ctx, user, rep)
		d.SendAlreadySaved(ctx, b, chatID, user, r.Doc.ID)
	default:
		d.log.InfoContext(ctx, "document refused", "user_id", user, "reason", fmt.Sprintf("%T", rep))
		if text, ok := rejectionText(rep); ok {
			d.out(b).Send(ctx, chatID, text)
		}
	}
}

// SendAlreadySaved shows the card of a document the user already has.
func (d *docs) SendAlreadySaved(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, id docsbot.DocumentID) {
	card, err := d.svc.Card(ctx, user, id)
	if err != nil {
		d.fail(ctx, b, chatID, "load card", err)
		return
	}
	d.sendCard(ctx, b, chatID, card, textAlreadySaved)
}

// SendCard shows the plain card of a saved document.
func (d *docs) SendCard(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, id docsbot.DocumentID) {
	card, err := d.svc.Card(ctx, user, id)
	if err != nil {
		d.fail(ctx, b, chatID, "load card", err)
		return
	}
	d.sendCard(ctx, b, chatID, card, "")
}

// SendReplaced shows the card of a document whose file the converter replaced.
func (d *docs) SendReplaced(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, id docsbot.DocumentID) {
	card, err := d.svc.Card(ctx, user, id)
	if err != nil {
		d.fail(ctx, b, chatID, "load card", err)
		return
	}
	d.log.InfoContext(ctx, "original replaced", "user_id", user, "doc_id", id)
	caption := textReplacedDone
	if card.Doc.BackupReason.Manual() {
		caption += "\n" + manualEditNote(card.Doc)
	}
	d.sendCard(ctx, b, chatID, card, caption)
}

// SendNotice answers a reply the converter does not own: the category picker of a
// new document, or the notice of an intake limit.
func (d *docs) SendNotice(ctx context.Context, b *bot.Bot, chatID int64, rep docsbot.Reply) {
	if r, ok := rep.(docsbot.NeedCategory); ok {
		d.out(b).Send(ctx, chatID, pickerText(r.Doc), categoryKeyboard(actCategory, r.Doc.ID))
		return
	}
	if text, ok := rejectionText(rep); ok {
		d.out(b).Send(ctx, chatID, text)
	}
}

// logReceived logs an accepted file: ids and kind only, never the title.
func (d *docs) logReceived(ctx context.Context, user docsbot.UserID, rep docsbot.Reply) {
	switch r := rep.(type) {
	case docsbot.NeedCategory:
		d.log.InfoContext(ctx, "document received", "user_id", user, "doc_id", r.Doc.ID, "kind", r.Doc.Kind)
	case docsbot.AlreadySaved:
		d.log.InfoContext(ctx, "document received", "user_id", user, "doc_id", r.Doc.ID, "kind", r.Doc.Kind, "duplicate", true)
	}
}

// onCategory saves a new document under the chosen category. The picker message
// becomes the card (storage off) or a live upload card / batch status (storage on).
func (d *docs) onCategory(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	id := p.data.docID
	cat, ok := p.data.category()
	if !ok {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	saved, err := d.svc.ChooseCategory(ctx, user, id, cat)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, chatID, msgID)
		return
	}
	if err != nil {
		d.fail(ctx, b, chatID, "choose category", err)
		return
	}
	if saved.Already {
		if d.pickerLeft(ctx, p) {
			d.showSavedBefore(ctx, b, p)
		}
		return
	}
	d.RenderSaved(ctx, b, chatID, msgID, user, saved)
}

// pickerLeft reports that the pressed message is a category picker left over
// from an earlier choice, so what was saved can be shown in its place.
//
// The message must still be a picker, not the status or the card that replaced
// it, and no first press may be at work on it: the presses of a double tap are
// handled in parallel, and the first one saves the document before it turns the
// picker into its status message, or removes it once a batch took the document.
func (d *docs) pickerLeft(ctx context.Context, p press) bool {
	if !p.onButton() {
		return false
	}
	view, err := d.svc.StatusView(ctx, p.user, p.data.docID)
	if err != nil {
		d.log.WarnContext(ctx, "load status view", "err", err, "user_id", p.user, "doc_id", p.data.docID)
		return false
	}
	if view.Grouped {
		if (originKey{view.Message.ChatID, view.Message.MessageID}) == p.at() {
			return false
		}
		if view.Message.Kind == docsbot.StatusSingle {
			return true // the first press made its own picker the live card
		}
	}
	// Saving stamps the document, and a handler has HandlerTimeout to finish.
	return time.Since(view.Doc.UpdatedAt) > tg.HandlerTimeout
}

// showSavedBefore turns a picker left over from an earlier choice into the card
// of the saved document.
func (d *docs) showSavedBefore(ctx context.Context, b *bot.Bot, p press) {
	card, ok := d.loadCard(ctx, b, p, p.data.docID)
	if !ok {
		return
	}
	d.out(b).Edit(ctx, p.chatID, p.msgID, textAlreadySaved+"\n\n"+cardText(card), d.cardKeyboard(ctx, cardView{card: card}))
}

// RenderSaved turns the text message msgID into the saved document's card (storage
// off) or a live upload card / batch status (storage on), then offers cloud storage.
func (d *docs) RenderSaved(ctx context.Context, b *bot.Bot, chatID int64, msgID int, user docsbot.UserID, saved docsbot.Saved) {
	d.log.InfoContext(ctx, "document saved", "user_id", user, "doc_id", saved.Doc.ID,
		"category", saved.Doc.Category, "backup_status", saved.Doc.BackupStatus)
	if saved.Doc.BackupStatus == docsbot.BackupPending {
		// Cloud storage is connected: the upload is queued and tracked in a status message.
		d.trackUpload(ctx, b, chatID, user, saved.Doc, msgID)
		if saved.First {
			d.hintFirstDoc(ctx, b, chatID)
		}
		return
	}
	d.showCard(ctx, b, originKey{chatID, msgID}, docsbot.Card{Doc: saved.Doc}, "")
	if saved.First {
		d.hintFirstDoc(ctx, b, chatID)
	}
	if saved.OfferDrive {
		d.offerDrive(ctx, b, chatID)
	}
}

// hintFirstDoc tells a user who just saved the first document how to find it.
func (d *docs) hintFirstDoc(ctx context.Context, b *bot.Bot, chatID int64) {
	d.out(b).Send(ctx, chatID, textFirstDoc)
}

// onCategoryGroup saves a whole album under the chosen category. The picker
// message becomes the card (one file), a batch status (storage on) or a summary.
func (d *docs) onCategoryGroup(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	id := p.data.docID
	cat, ok := p.data.category()
	if !ok {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	group, err := d.svc.ChooseCategoryGroup(ctx, user, id, cat)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, chatID, msgID)
		return
	}
	if err != nil {
		d.fail(ctx, b, chatID, "choose album category", err)
		return
	}
	if group.Already {
		if d.pickerLeft(ctx, p) {
			d.out(b).Edit(ctx, chatID, msgID, textAlreadySaved, myDocsKeyboard())
		}
		return
	}
	d.log.InfoContext(ctx, "album saved", "user_id", user, "category", cat, "count", len(group.Docs))

	var tracked []docsbot.Document // queued for upload, or kept in Telegram for size
	tooLarge := 0
	for _, doc := range group.Docs {
		switch doc.BackupStatus {
		case docsbot.BackupPending:
			tracked = append(tracked, doc)
		case docsbot.BackupTooLarge:
			tooLarge++
		}
	}
	switch {
	case len(tracked) > 0:
		// Show too-large files as lines of the same status message.
		for _, doc := range group.Docs {
			if doc.BackupStatus == docsbot.BackupTooLarge {
				tracked = append(tracked, doc)
			}
		}
		d.trackGroupUpload(ctx, b, chatID, user, tracked, msgID)
	case len(group.Docs) == 1:
		d.showCard(ctx, b, p.at(), docsbot.Card{Doc: group.Docs[0]}, "")
	default:
		text := savedText(group.Docs)
		if tooLarge > 0 {
			text += "\n" + fmt.Sprintf(textGroupTooLarge, docsbot.MaxDriveBytes>>20, tooLarge)
		}
		d.out(b).Edit(ctx, chatID, msgID, text, myDocsKeyboard())
	}
	if group.First {
		d.hintFirstDoc(ctx, b, chatID)
	}
	if group.OfferDrive {
		d.offerDrive(ctx, b, chatID)
	}
}

// trackGroupUpload turns the album picker into one status message holding every
// document of the album.
func (d *docs) trackGroupUpload(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, docs []docsbot.Document, pickerMsgID int) {
	kind := docsbot.StatusSingle
	if len(docs) > 1 {
		kind = docsbot.StatusBatch
	}
	text, kb := renderStatusMessage(docsbot.StatusView{Message: docsbot.StatusMessage{Kind: kind}, Lines: docs, Chosen: d.chosenCloud(ctx, user)}, d.yandexFolder, "")
	d.out(b).Edit(ctx, chatID, pickerMsgID, text, kb)
	sm, err := d.svc.OpenStatus(ctx, user, chatID, pickerMsgID, docs[0].ID, kind)
	if err != nil {
		d.fail(ctx, b, chatID, "open status", err)
		return
	}
	for _, doc := range docs[1:] {
		if err := d.svc.AttachStatus(ctx, user, doc.ID, sm.ID); err != nil {
			d.fail(ctx, b, chatID, "attach status", err)
			return
		}
	}
}

// trackUpload shows a queued document's upload status. A lone document turns the
// picker message into a live card; further documents inside the grouping window
// share one batch message, and their pickers are retired or become that batch.
func (d *docs) trackUpload(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, doc docsbot.Document, pickerMsgID int) {
	sm, reuse, err := d.svc.StatusTarget(ctx, user)
	if err != nil {
		d.fail(ctx, b, chatID, "status target", err)
		return
	}
	kind := docsbot.StatusSingle
	switch {
	case reuse && sm.Kind == docsbot.StatusBatch:
		if err := d.svc.AttachStatus(ctx, user, doc.ID, sm.ID); err != nil {
			d.fail(ctx, b, chatID, "attach status", err)
			return
		}
		d.out(b).Delete(ctx, chatID, pickerMsgID)
		d.refreshStatus(ctx, b, user, doc.ID)
		return
	case reuse && sm.Kind == docsbot.StatusSingle:
		// The earlier single card stays as is; a new batch starts from this picker.
		kind = docsbot.StatusBatch
	case reuse && sm.Kind == docsbot.StatusTransfer:
		// An open transfer is intentionally not grouped with: this picker becomes
		// its own single card (the default below).
	}
	text, kb := renderStatusMessage(docsbot.StatusView{
		Message: docsbot.StatusMessage{Kind: kind}, Lines: []docsbot.Document{doc}, Chosen: d.chosenCloud(ctx, user),
	}, d.yandexFolder, "")
	d.out(b).Edit(ctx, chatID, pickerMsgID, text, kb)
	if _, err := d.svc.OpenStatus(ctx, user, chatID, pickerMsgID, doc.ID, kind); err != nil {
		d.fail(ctx, b, chatID, "open status", err)
	}
}
