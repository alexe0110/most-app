package telegram

import (
	"context"
	"errors"

	"github.com/go-telegram/bot"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// onRetryAll re-queues every failed cloud upload; the /settings message turns
// into a transfer status message.
func (d *docs) onRetryAll(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	forgetSettings(d.settingsMsgs, chatID, msgID) // the settings message turns into a status message
	view, ok, err := d.svc.RetryFailed(ctx, user, chatID, msgID)
	if err != nil {
		d.fail(ctx, b, chatID, "retry failed", err)
		return
	}
	if !ok {
		d.out(b).Edit(ctx, chatID, msgID, textNoFailed, nil)
		return
	}
	d.log.InfoContext(ctx, "retry all", "user_id", user, "count", len(view.Lines))
	d.redrawStatus(ctx, b, user, view)
}

// onRetry re-queues a failed or a lost backup and shows the document's card as
// uploading. It answers the callback itself: a quiet toast when there is nothing
// to repeat any more (double tap, stale button), or when the cloud has to be
// seen to first; the card then loses the button.
func (d *docs) onRetry(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	toast := ""
	defer func() { d.out(b).Answer(ctx, p.queryID, tg.WithToast(toast)) }()
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	err := d.svc.RetryBackup(ctx, user, id)
	switch {
	case errors.Is(err, docsbot.ErrNotRetryable):
		toast = toastNotRetryable
		return
	case errors.Is(err, docsbot.ErrCloudNotReady):
		toast = toastCloudNotReady
	case err != nil:
		d.fail(ctx, b, p.chatID, "retry backup", err)
		return
	}
	if card, ok := d.loadCard(ctx, b, p, id); ok {
		d.showCard(ctx, b, p.at(), card, "")
	}
}

// onRetrySync re-queues a failed cloud sync and redraws the card as updating. It
// answers the callback itself, like onRetry.
func (d *docs) onRetrySync(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	toast := ""
	defer func() { d.out(b).Answer(ctx, p.queryID, tg.WithToast(toast)) }()
	id := p.data.docID
	if id == "" {
		return
	}
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	err := d.svc.RetrySync(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotRetryable) {
		toast = toastNotRetryable
		return
	}
	if err != nil {
		d.fail(ctx, b, chatID, "retry sync", err)
		return
	}
	card, err := d.svc.Card(ctx, user, id)
	if errors.Is(err, docsbot.ErrNotFound) {
		d.gone(ctx, b, chatID, msgID)
		return
	}
	if err != nil {
		d.fail(ctx, b, chatID, "load card", err)
		return
	}
	d.showCard(ctx, b, p.at(), card, "")
}

// refreshStatus redraws the status message the document belongs to. Best-effort:
// failures are logged, not shown.
func (d *docs) refreshStatus(ctx context.Context, b *bot.Bot, user docsbot.UserID, doc docsbot.DocumentID) {
	view, err := d.svc.StatusView(ctx, user, doc)
	if err != nil {
		d.log.ErrorContext(ctx, "load status view", "err", err, "user_id", user, "doc_id", doc)
		return
	}
	d.redrawStatus(ctx, b, user, view)
}

func (d *docs) redrawStatus(ctx context.Context, b *bot.Bot, user docsbot.UserID, view docsbot.StatusView) {
	if !view.Grouped {
		return
	}
	text, kb := renderStatusMessage(view, d.yandexFolder)
	// A redraw replaces a rename prompt shown on this message; the armed rename
	// must not outlive it. Dropped on both sides of the edit: a prompt armed while
	// it is in flight is overwritten by it too.
	dropRenamesOn(d.renames, view.Message.ChatID, view.Message.MessageID)
	d.out(b).Edit(ctx, view.Message.ChatID, view.Message.MessageID, text, kb)
	dropRenamesOn(d.renames, view.Message.ChatID, view.Message.MessageID)
	if view.AllTerminal {
		if err := d.svc.CloseStatus(ctx, user, view.Message.ID); err != nil {
			d.log.ErrorContext(ctx, "close status message", "err", err, "user_id", user)
		}
	}
}

// onRetryBatch re-queues the failed uploads of a status message and redraws it.
// It answers the callback itself: a stale button with nothing left to repeat, or
// with no cloud to repeat it to, says so.
func (d *docs) onRetryBatch(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	toast := ""
	defer func() { d.out(b).Answer(ctx, p.queryID, tg.WithToast(toast)) }()
	if len(p.data.args) < 1 || p.data.args[0] == "" || !p.hasMsg {
		return
	}
	smID := docsbot.StatusMessageID(p.data.args[0])
	n, err := d.svc.RetryStatusFailed(ctx, user, smID)
	switch {
	case errors.Is(err, docsbot.ErrNotFound):
		toast = toastNothingToRetry // a finished batch is forgotten after a while
		return
	case errors.Is(err, docsbot.ErrCloudNotReady):
		toast = toastCloudNotReady
	case err != nil:
		d.fail(ctx, b, p.chatID, "retry status failed", err)
		return
	case n == 0:
		toast = toastNothingToRetry
	}
	view, err := d.svc.StatusViewByID(ctx, user, smID)
	if err != nil {
		d.log.ErrorContext(ctx, "load status view", "err", err, "user_id", user)
		return
	}
	d.redrawStatus(ctx, b, user, view)
}
