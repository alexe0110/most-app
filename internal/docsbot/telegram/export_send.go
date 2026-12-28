package telegram

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// A malformed success response provides no reliable mapping to confirmed
// documents. Treat the whole request as uncertain, with no automatic fallback.
var errExportConfirmation = errors.New("missing telegram delivery confirmation")

func (d *docs) deliverExport(ctx context.Context, b *bot.Bot, chatID int64, docs []docsbot.Document, p *exportProgress) {
	budget := maxRetryAfter
	prev := 0
	for _, batch := range exportBatchesWithSkip(docs, p.skip) {
		if len(batch) == 1 && sameCursor(cursorFor(batch[0]), p.skip) {
			p.after = p.skip
			p.skip = docsbot.ExportCursor{}
			p.skipped++
			if len(p.skippedTitles) < exportNames {
				p.skippedTitles = append(slices.Clip(p.skippedTitles), batch[0].Title) // earlier copies of p keep theirs
			}
			p.pending--
			continue
		}
		if ctx.Err() != nil || (prev > 0 && !pause(ctx, d.exportGap(prev))) {
			p.partial = true
			return
		}
		n, err := d.deliverBatch(ctx, b, chatID, batch, &budget)
		if n > 0 {
			p.after = cursorFor(batch[n-1])
			p.sent += n
			p.lastSent += n
			p.pending -= n
		}
		if !p.skip.IsZero() && (cursorAfter(p.after, p.skip) || (err != nil && cursorAfter(cursorFor(batch[n]), p.skip))) {
			p.skip = docsbot.ExportCursor{} // The selected item disappeared from the catalog.
		}
		if err != nil {
			p.partial = true
			if errors.Is(err, bot.ErrorBadRequest) {
				p.failed, p.failedTitle = cursorFor(batch[n]), batch[n].Title
				if !p.skip.IsZero() {
					// An earlier document now blocks the selected one. Let the
					// user decide about that document before selecting another skip.
					p.skip = docsbot.ExportCursor{}
					p.skipDeferred = true
				}
			} else {
				var limited *bot.TooManyRequestsError
				p.limited = errors.As(err, &limited)
				p.uncertain = p.uncertain || !p.limited
			}
			return
		}
		prev = n
	}
}

// Isolate the selected skip target so albums on either side keep their order.
// A concurrent deletion of that target must not skip a different document.
func exportBatchesWithSkip(docs []docsbot.Document, skip docsbot.ExportCursor) [][]docsbot.Document {
	if skip.IsZero() {
		return exportBatches(docs)
	}
	i := slices.IndexFunc(docs, func(doc docsbot.Document) bool { return sameCursor(cursorFor(doc), skip) })
	if i < 0 {
		return exportBatches(docs)
	}
	batches := append(exportBatches(docs[:i]), docs[i:i+1])
	return append(batches, exportBatches(docs[i+1:])...)
}

// deliverBatch returns only the confirmed contiguous prefix. An explicit 400
// for an album permits attempting its members individually in order.
func (d *docs) deliverBatch(ctx context.Context, b *bot.Bot, chatID int64, batch []docsbot.Document, budget *time.Duration) (int, error) {
	if len(batch) > 1 {
		err := d.sendAlbum(ctx, b, chatID, batch, budget)
		if err == nil {
			return len(batch), nil
		}
		if !errors.Is(err, bot.ErrorBadRequest) {
			return 0, err
		}
	}
	for i, doc := range batch {
		if i > 0 && !pause(ctx, d.exportGap(1)) {
			return i, fmt.Errorf("pause between files: %w", ctx.Err())
		}
		if err := d.trySendFile(ctx, b, chatID, doc, budget); err != nil {
			return i, err
		}
	}
	return len(batch), nil
}

func (d *docs) sendAlbum(ctx context.Context, b *bot.Bot, chatID int64, batch []docsbot.Document, budget *time.Duration) error {
	media := make([]models.InputMedia, 0, len(batch))
	for _, doc := range batch {
		caption := doc.Title + " · " + doc.Category.Label()
		if doc.Kind == docsbot.KindPhoto {
			media = append(media, &models.InputMediaPhoto{Media: doc.TgFileID, Caption: caption})
		} else {
			media = append(media, &models.InputMediaDocument{Media: doc.TgFileID, Caption: caption})
		}
	}
	start := time.Now()
	err := d.retryOnRateLimit(ctx, budget, func() error {
		msgs, err := b.SendMediaGroup(ctx, &bot.SendMediaGroupParams{ChatID: chatID, Media: media})
		if err != nil {
			return err
		}
		if len(msgs) != len(batch) || slices.ContainsFunc(msgs, func(m *models.Message) bool { return m == nil || m.ID <= 0 }) {
			return errExportConfirmation
		}
		return nil
	})
	tg.TraceAPI(ctx, d.log, "sendMediaGroup", start)
	if err != nil {
		d.log.ErrorContext(ctx, "send album", "err", tg.PrivateAPIError("sendMediaGroup", err), "user_id", batch[0].UserID, "count", len(batch))
		return err
	}
	d.log.InfoContext(ctx, "album sent", "user_id", batch[0].UserID, "count", len(batch))
	return nil
}
