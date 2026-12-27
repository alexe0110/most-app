package telegram

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

const exportTTL = 24 * time.Hour

// exportNames is how many skipped documents an export remembers by title.
const exportNames = 10

// exportProgress contains catalog cursors, counts and the titles of documents
// that were not sent, for the summary only: they must not get into the logs. It is
// kept until expiry even on completion so a stale button cannot replay an earlier page.
// Partial offers use a rotating token because the zero cursor and a retry that
// confirms nothing can otherwise generate the same callback twice.
type exportProgress struct {
	after, failed, skip      docsbot.ExportCursor
	token                    string
	sent, lastSent           int
	skipped, pending         int
	failedTitle              string   // of the document failed points at
	skippedTitles            []string // of the first exportNames skipped ones
	started, partial         bool
	skipDeferred             bool
	uncertain, limited, done bool
}

func (p exportProgress) canSkip() bool {
	return !p.failed.IsZero() && p.skip.IsZero()
}

func cursorFor(doc docsbot.Document) docsbot.ExportCursor {
	return docsbot.ExportCursor{ID: doc.ID, CreatedAt: doc.CreatedAt}
}

func sameCursor(a, b docsbot.ExportCursor) bool {
	return a.ID == b.ID && a.CreatedAt.Truncate(time.Microsecond).Equal(b.CreatedAt.Truncate(time.Microsecond))
}

func cursorAfter(a, b docsbot.ExportCursor) bool {
	order := a.CreatedAt.Truncate(time.Microsecond).Compare(b.CreatedAt.Truncate(time.Microsecond))
	return order > 0 || (order == 0 && a.ID > b.ID)
}

// skippedList names the skipped documents (HTML), "" when there are none.
func (p exportProgress) skippedList() string {
	if p.skipped == 0 {
		return ""
	}
	titles := make([]string, 0, len(p.skippedTitles))
	for _, title := range p.skippedTitles {
		titles = append(titles, html.EscapeString(title))
	}
	lines := append([]string{textExportSkipped}, titleLines(titles, false, len(titles))...)
	if hidden := p.skipped - len(titles); hidden > 0 {
		lines = append(lines, fmt.Sprintf(textStatusMore, countText(hidden, false)))
	}
	return strings.Join(lines, "\n")
}

// reportExport publishes a fresh message, independent of editing the spent
// button. Store the checkpoint before attempting delivery of the summary.
func (d *docs) reportExport(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, progress exportProgress) {
	progress.token = tg.NewToken()
	if !d.saveExportProgress(user, progress) {
		return
	}
	// Cancellation must stop document sends, but we can still offer recovery.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	d.sendExportProgress(ctx, b, chatID, progress)
}

func (d *docs) restoreExport(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID) {
	progress, ok := d.exportProgress.Get(user)
	if !ok {
		d.out(b).Send(ctx, chatID, textExportExpired)
		return
	}
	d.sendExportProgress(ctx, b, chatID, progress)
}

func (d *docs) sendExportProgress(ctx context.Context, b *bot.Bot, chatID int64, p exportProgress) {
	if p.partial {
		d.sendPartialExport(ctx, b, chatID, p)
		return
	}
	if p.done && p.lastSent == 0 {
		msg := textExportNoMore
		if p.after.IsZero() {
			msg = textExportEmpty
		}
		d.out(b).Send(ctx, chatID, msg)
		return
	}
	noun := plural(p.sent, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany)
	if p.done {
		d.out(b).Send(ctx, chatID, fmt.Sprintf(textExportDone, p.sent, noun))
		return
	}
	exp := docsbot.Export{Next: p.after, Remaining: p.pending}
	d.out(b).Send(ctx, chatID, fmt.Sprintf(textExportTruncated, p.sent, noun, p.pending), exportMoreKeyboard(exp))
}

func (d *docs) sendPartialExport(ctx context.Context, b *bot.Bot, chatID int64, p exportProgress) {
	pending := fmt.Sprint(p.pending)
	if p.pending < 0 {
		pending = textExportUnknownCount
	}
	counts := fmt.Sprintf(textExportCounts, p.sent, p.skipped, pending)
	if p.done {
		d.out(b).Send(ctx, chatID, textExportFinished+counts+p.skippedList())
		return
	}
	msg := textExportPaused + counts
	if p.failedTitle != "" {
		msg += fmt.Sprintf(textExportRefused, html.EscapeString(p.failedTitle))
	}
	msg += textExportResume
	if p.skipDeferred {
		msg += textExportSkipDeferred
	}
	if p.uncertain {
		msg += textExportUncertain
	}
	if p.limited {
		msg += textExportLimited
	}
	kb := &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{emoji.Send.On(models.InlineKeyboardButton{Text: btnExportRetry, CallbackData: docCB(actExportRetry, "", p.token)})},
	}}
	if p.canSkip() {
		kb.InlineKeyboard = append(kb.InlineKeyboard, []models.InlineKeyboardButton{
			{Text: btnExportSkip, CallbackData: docCB(actExportSkip, "", p.token)},
		})
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, d.problemKeyboard("export_send").InlineKeyboard...)
	d.out(b).Send(ctx, chatID, msg, kb)
}
