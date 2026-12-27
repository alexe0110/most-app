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
)

// exportFromSettings is the argument of actExport on the settings' button.
const exportFromSettings = "s"

// onExport starts a new export. The button of the delete-data prompt works once;
// the one in the settings, d:exp:s, does what /export does and stays.
func (d *docs) onExport(ctx context.Context, b *bot.Bot, p press) {
	chatID := p.chatID
	if !p.hasMsg {
		chatID = p.tgUser
	}
	if !d.claimExport(ctx, b, chatID, p.user) {
		return
	}
	defer d.finishTask(p.user)
	if len(p.data.args) > 0 && p.data.args[0] == exportFromSettings {
		d.export(ctx, b, chatID, p.user, exportProgress{})
		return
	}
	if !p.hasMsg {
		d.restoreExport(ctx, b, chatID, p.user)
		return
	}
	key := originKey{p.chatID, p.msgID}
	if _, spent := d.exportStarts.Get(key); spent {
		d.restoreExport(ctx, b, p.chatID, p.user)
		return
	}
	d.exportStarts.Set(key, struct{}{})
	d.out(b).ClearKeyboard(ctx, p.chatID, p.msgID)
	d.export(ctx, b, p.chatID, p.user, exportProgress{})
}

// onExportMore accepts the existing cursor button after a restart. While a
// checkpoint is live, only its current continuation can advance it.
func (d *docs) onExportMore(ctx context.Context, b *bot.Bot, p press) {
	chatID := p.chatID
	if !p.hasMsg {
		chatID = p.tgUser
	}
	if !d.claimExport(ctx, b, chatID, p.user) {
		return
	}
	defer d.finishTask(p.user)
	after, ok := p.data.exportCursor()
	progress, found := d.exportProgress.Get(p.user)
	if !ok || (found && (progress.done || progress.partial || !sameCursor(progress.after, after))) {
		d.restoreExport(ctx, b, chatID, p.user)
		return
	}
	if !found {
		progress = exportProgress{after: after, started: true}
	}
	if p.hasMsg {
		d.out(b).ClearKeyboard(ctx, chatID, p.msgID)
	}
	d.export(ctx, b, chatID, p.user, progress)
}

// onExportRecovery handles the single-use buttons of a partial export.
func (d *docs) onExportRecovery(ctx context.Context, b *bot.Bot, p press) {
	chatID := p.chatID
	if !p.hasMsg {
		chatID = p.tgUser
	}
	if !d.claimExport(ctx, b, chatID, p.user) {
		return
	}
	defer d.finishTask(p.user)
	progress, ok := d.exportProgress.Get(p.user)
	skip := p.data.action == actExportSkip
	if !ok || progress.done || !progress.partial || len(p.data.args) != 1 || p.data.args[0] != progress.token || (skip && !progress.canSkip()) {
		d.restoreExport(ctx, b, chatID, p.user)
		return
	}
	if skip {
		progress.skip = progress.failed
	}
	if p.hasMsg {
		d.out(b).ClearKeyboard(ctx, chatID, p.msgID)
	}
	d.export(ctx, b, chatID, p.user, progress)
}

// exportCmd starts from the oldest document; resume restores the latest offer.
func (d *docs) exportCmd(ctx context.Context, b *bot.Bot, u *models.Update) {
	user, ok := userID(ctx)
	chatID := u.Message.Chat.ID
	if !ok || !d.claimExport(ctx, b, chatID, user) {
		return
	}
	defer d.finishTask(user)
	_, args, _ := strings.Cut(u.Message.Text, " ")
	if strings.TrimSpace(args) == "resume" {
		d.restoreExport(ctx, b, chatID, user)
		return
	}
	d.export(ctx, b, chatID, user, exportProgress{})
}

// claimExport marks the user's export as running, or says what is in its way and
// returns false. The caller releases it with finishTask.
func (d *docs) claimExport(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID) bool {
	switch d.startTask(user, taskExport) {
	case taskNone:
		return true
	case taskDeletion:
		d.out(b).Send(ctx, chatID, textDeleteRunning)
	default:
		d.out(b).Send(ctx, chatID, textExportRunning)
	}
	return false
}

// export resends a page after the latest confirmed (or explicitly skipped)
// cursor. The per-user claim serializes both sends and continuation offers.
func (d *docs) export(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, progress exportProgress) {
	var exp docsbot.Export
	var err error
	if progress.started {
		exp, err = d.svc.ContinueExport(ctx, user, progress.after)
	} else {
		exp, err = d.svc.ExportAll(ctx, user, progress.after)
	}
	if err != nil {
		d.log.ErrorContext(ctx, "export", "err", err)
		progress.partial = true
		progress.pending = -1
		d.reportExport(ctx, b, chatID, user, progress)
		return
	}
	progress.started = true
	progress.pending = len(exp.Docs) + exp.Remaining
	progress.failed, progress.failedTitle = docsbot.ExportCursor{}, ""
	progress.lastSent = 0
	progress.skipDeferred = false
	progress.limited = false
	if len(exp.Docs) > 0 {
		d.log.InfoContext(ctx, "export started", "user_id", user, "count", len(exp.Docs), "remaining", exp.Remaining)
		d.out(b).Send(ctx, chatID, textExportStart)
		d.deliverExport(ctx, b, chatID, exp.Docs, &progress)
	}
	if len(exp.Docs) == 0 && exp.Remaining > 0 {
		progress.partial = true // Catalog changed between listing and counting.
	}
	progress.done = progress.pending == 0
	if progress.done {
		progress.skip = docsbot.ExportCursor{}
	}
	d.reportExport(ctx, b, chatID, user, progress)
}

// exportGap is the pause after a batch of n files. Telegram lets a bot send about
// one message a second into a chat, and an album of n counts as n, so the pause
// grows with the album; a single file only needs the short one.
func (d *docs) exportGap(n int) time.Duration {
	if n <= 1 {
		return d.pauseFile
	}
	return d.pauseAlbum * time.Duration(n)
}

// dataTask is what is being done with all of a user's documents. An export and a
// deletion exclude each other: whichever starts first goes on, the other is
// refused. The handler of a task releases it however it ends, and a restart ends
// the handler and the claim alike, so a dead export never blocks the deletion.
type dataTask int

const (
	taskNone dataTask = iota
	taskExport
	taskExportStale // an export whose checkpoint is about deleted documents
	taskDeletion
)

// startTask claims the user's documents for task; it returns the task that holds
// them, or taskNone when the claim succeeded. The caller releases it with
// finishTask.
func (d *docs) startTask(user docsbot.UserID, task dataTask) (holder dataTask) {
	d.exportsMu.Lock()
	defer d.exportsMu.Unlock()
	if holder = d.exports[user]; holder == taskNone {
		d.exports[user] = task
	}
	return holder
}

func (d *docs) finishTask(user docsbot.UserID) {
	d.exportsMu.Lock()
	defer d.exportsMu.Unlock()
	delete(d.exports, user)
}

// invalidateExport forgets deleted catalog data and keeps a running export's
// claim until its handler exits. That handler can no longer publish a checkpoint.
func (d *docs) invalidateExport(user docsbot.UserID) {
	d.exportsMu.Lock()
	defer d.exportsMu.Unlock()
	d.exportProgress.Delete(user)
	if d.exports[user] == taskExport {
		d.exports[user] = taskExportStale
	}
}

// saveExportProgress serializes checkpoint publication with data deletion.
func (d *docs) saveExportProgress(user docsbot.UserID, progress exportProgress) bool {
	d.exportsMu.Lock()
	defer d.exportsMu.Unlock()
	if d.exports[user] != taskExport {
		return false
	}
	d.exportProgress.Set(user, progress)
	return true
}

// maxRetryAfter is the total rate-limit wait allowed in one page.
const maxRetryAfter = 60 * time.Second

// retryOnRateLimit retries a definitively rejected 429 once, only if the full
// requested wait fits the remaining budget. Transport errors are never retried.
func (d *docs) retryOnRateLimit(ctx context.Context, budget *time.Duration, send func() error) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("send cancelled: %w", err)
	}
	err := send()
	var limited *bot.TooManyRequestsError
	if !errors.As(err, &limited) {
		return err
	}
	d.log.WarnContext(ctx, "telegram rate limit", "retry_after_s", limited.RetryAfter)
	if limited.RetryAfter < 0 || limited.RetryAfter > int(*budget/time.Second) {
		return err
	}
	wait := time.Duration(limited.RetryAfter) * time.Second
	if deadline, ok := ctx.Deadline(); ok && wait >= time.Until(deadline) {
		return err
	}
	*budget -= wait
	if !pause(ctx, wait) {
		return err // Telegram already confirmed that this request was rejected.
	}
	return send()
}

// maxAlbumFiles is the most files Telegram takes in one media group.
const maxAlbumFiles = 10

// exportBatches splits documents, in order, into runs of one kind (photo or
// document: Telegram does not mix them in an album) of at most maxAlbumFiles.
func exportBatches(docs []docsbot.Document) [][]docsbot.Document {
	var out [][]docsbot.Document
	for _, doc := range docs {
		if n := len(out); n > 0 {
			last := out[n-1]
			if len(last) < maxAlbumFiles && (last[0].Kind == docsbot.KindPhoto) == (doc.Kind == docsbot.KindPhoto) {
				out[n-1] = append(last, doc)
				continue
			}
		}
		out = append(out, []docsbot.Document{doc})
	}
	return out
}

// exportPause follows a single resent file; after an album the pause is
// exportPerFilePause per file in it (see exportGap).
const (
	exportPause        = 50 * time.Millisecond
	exportPerFilePause = time.Second
)

// pause waits for d, returning false if ctx is cancelled first.
func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// IsExport reports an update that starts or continues the export of all
// documents. The export is paced under the Bot API rate limit and capped by the
// service, so it can outlast a regular handler budget and runs without one.
func IsExport(u *models.Update) bool {
	if cb := u.CallbackQuery; cb != nil {
		return cb.Data == docCB(actExport, "") || cb.Data == docCB(actExport, "", exportFromSettings) ||
			strings.HasPrefix(cb.Data, docCB(actExportMore, "")+":") ||
			strings.HasPrefix(cb.Data, docCB(actExportRetry, "")+":") || strings.HasPrefix(cb.Data, docCB(actExportSkip, "")+":")
	}
	if m := u.Message; m != nil {
		cmd, _, _ := strings.Cut(m.Text, " ")
		cmd, _, _ = strings.Cut(cmd, "@")
		return cmd == "/export"
	}
	return false
}
