package telegram

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// settings shows the settings: the cloud, the documents and the sections.
func (d *docs) settings(ctx context.Context, b *bot.Bot, u *models.Update) {
	user, ok := userID(ctx)
	if !ok {
		return
	}
	chatID := u.Message.Chat.ID
	view, err := d.svc.Settings(ctx, user)
	if err != nil {
		d.fail(ctx, b, chatID, "settings", err)
		return
	}
	d.sendSettings(ctx, b, chatID, settingsMain, view)
}

// sendSettings sends a section of the settings and remembers the message for the
// OAuth return. It builds no consent link: the cloud section, which needs one, is
// only opened in place (showSettings).
func (d *docs) sendSettings(ctx context.Context, b *bot.Bot, chatID int64, section settingsSection, view docsbot.SettingsView) {
	text, kb := renderSettings(section, view, "", d.screenInfo())
	if id := d.out(b).Send(ctx, chatID, text, kb); id != 0 {
		d.settingsMsgs.Set(chatID, settingsMsg{id: id, section: section})
	}
}

// screenInfo is the deployment-specific part of the help and settings texts.
func (d *docs) screenInfo() screenInfo {
	return screenInfo{botUsername: d.botUsername, privacyURL: d.privacyURL, clouds: d.connectClouds()}
}

// showSettings puts a section of the settings in place of the pressed message
// and remembers it for the OAuth return.
func (d *docs) showSettings(ctx context.Context, b *bot.Bot, p press, section settingsSection) {
	if !p.hasMsg {
		return
	}
	view, err := d.svc.Settings(ctx, p.user)
	if err != nil {
		d.fail(ctx, b, p.chatID, "settings", err)
		return
	}
	url := ""
	if section == settingsCloud && view.Chosen != "" {
		url, _ = d.connectURL(ctx, p.user) // logged there; the button is left out
	}
	text, kb := renderSettings(section, view, url, d.screenInfo())
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, kb)
	d.settingsMsgs.Set(p.chatID, settingsMsg{id: p.msgID, section: section})
}

// onDisconnectAsk turns the settings message into the confirmation of a
// disconnect; an old button with no cloud left to disconnect shows the section.
func (d *docs) onDisconnectAsk(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	chosen, err := d.svc.ChosenStorage(ctx, p.user)
	if err != nil {
		d.fail(ctx, b, p.chatID, "chosen storage", err)
		return
	}
	if chosen == "" {
		d.showSettings(ctx, b, p, settingsCloud)
		return
	}
	d.out(b).Edit(ctx, p.chatID, p.msgID, fmt.Sprintf(textDisconnectConfirm, cloudOf(chosen).Nom), disconnectConfirmKeyboard())
}

// onDisconnect turns cloud storage off and stops pending uploads, leaving stored
// documents (and any Drive links) untouched. A failure is shown to the user:
// the integration is then still connected.
func (d *docs) onDisconnect(ctx context.Context, b *bot.Bot, p press) {
	user := p.user
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	// Read before the disconnect clears the choice.
	provider := d.chosenCloud(ctx, user)
	if err := d.svc.Disconnect(ctx, user); errors.Is(err, docsbot.ErrStorageChanged) {
		return
	} else if err != nil {
		d.fail(ctx, b, chatID, "disconnect", err)
		return
	}
	d.log.InfoContext(ctx, "storage disconnected", "user_id", user, "provider", provider)
	forgetSettings(d.settingsMsgs, chatID, msgID) // the message is no longer the settings screen
	d.out(b).Edit(ctx, chatID, msgID, fmt.Sprintf(textDisconnected, cloudOf(provider).Nom), nil)
}

// onDeleteData arms the "type УДАЛИТЬ" confirmation and explains what is removed.
func (d *docs) onDeleteData(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	chatID := p.chatID
	if p.hasUser {
		d.log.InfoContext(ctx, "delete data requested", "user_id", p.user)
	}
	d.confirms.Set(p.tgUser, struct{}{})
	d.out(b).Send(ctx, chatID, emoji.Trash.Tag()+" "+fmt.Sprintf(textDeleteDataPrompt, confirmWord), deleteDataKeyboard())
}

// onDeleteDataNo drops the armed confirmation and turns its prompt into the cancel
// note. A late press (the data is already deleted, or the confirmation expired)
// only removes the buttons: the note would promise data that may be gone.
func (d *docs) onDeleteDataNo(ctx context.Context, b *bot.Bot, p press) {
	_, armed := d.confirms.Take(p.tgUser)
	if !p.hasMsg {
		return
	}
	if !armed {
		d.out(b).ClearKeyboard(ctx, p.chatID, p.msgID)
		return
	}
	d.out(b).Edit(ctx, p.chatID, p.msgID, textDeleteWrongWord, nil)
}

// onDeleteConfirm deletes everything once the user typed the exact word. While the
// documents are being sent it deletes nothing: the user asked for them first, and
// the rest would never come.
func (d *docs) onDeleteConfirm(ctx context.Context, b *bot.Bot, chatID int64, user docsbot.UserID, text string) {
	if !isConfirmWord(text) {
		d.out(b).Send(ctx, chatID, textDeleteWrongWord)
		return
	}
	switch d.startTask(user, taskDeletion) {
	case taskNone:
		defer d.finishTask(user)
	case taskDeletion:
		d.out(b).Send(ctx, chatID, textDeleteRunning)
		return
	default:
		d.log.InfoContext(ctx, "delete data refused: export running", "user_id", user)
		d.out(b).Send(ctx, chatID, textDeleteWaitsForExport, deleteDataAgainKeyboard())
		return
	}
	if err := d.svc.DeleteAllData(ctx, user); errors.Is(err, docsbot.ErrRevokeIncomplete) {
		d.log.WarnContext(ctx, "storage revoke incomplete", "err", err, "user_id", user)
	} else if err != nil {
		d.fail(ctx, b, chatID, "delete all data", err)
		return
	}
	d.log.InfoContext(ctx, "data deleted", "user_id", user)
	d.settingsMsgs.Delete(chatID) // nothing left to refresh after a connect
	d.exportProgress.Delete(user) // it is about documents that are gone
	d.out(b).Send(ctx, chatID, textDataDeleted)
}

// onTransfer uploads every document that is not in the cloud yet; the message
// turns into a transfer status message.
func (d *docs) onTransfer(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		d.out(b).Answer(ctx, p.queryID)
		return
	}
	view, ok, err := d.svc.TransferSaved(ctx, p.user, p.chatID, p.msgID)
	if ok {
		d.log.InfoContext(ctx, "transfer started", "user_id", p.user, "count", len(view.Lines))
	}
	d.showGrouped(ctx, b, p, groupedOutcome{view: view, ok: ok, err: err, what: "transfer", nothing: toastNothingToTransfer})
}

// onRetryAll re-queues every failed cloud upload, as onTransfer does.
func (d *docs) onRetryAll(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		d.out(b).Answer(ctx, p.queryID)
		return
	}
	view, ok, err := d.svc.RetryFailed(ctx, p.user, p.chatID, p.msgID)
	if ok {
		d.log.InfoContext(ctx, "retry all", "user_id", p.user, "count", len(view.Lines))
	}
	d.showGrouped(ctx, b, p, groupedOutcome{view: view, ok: ok, err: err, what: "retry failed", nothing: toastNothingToRetry})
}

// groupedOutcome is what came of starting a grouped upload.
type groupedOutcome struct {
	view    docsbot.StatusView
	ok      bool
	err     error
	what    string // the action in the log and in the problem report
	nothing string // the toast when there was nothing to upload
}

// showGrouped draws the status of a started upload and answers the callback.
// When nothing was queued, a toast says why, and the message shows the cloud
// section: what can be done now. It is left alone when it may be the status of
// the uploads a first press has started: it lost the button, or some are on
// their way. The presses of a double tap are handled in parallel, so the message
// may still have had the button when the second one was made.
func (d *docs) showGrouped(ctx context.Context, b *bot.Bot, p press, res groupedOutcome) {
	toast := ""
	defer func() { d.out(b).Answer(ctx, p.queryID, tg.WithToast(toast)) }()
	switch {
	case errors.Is(res.err, docsbot.ErrCloudNotReady):
		toast = toastCloudNotReady
	case res.err != nil:
		d.fail(ctx, b, p.chatID, res.what, res.err)
		return
	case res.ok:
		forgetSettings(d.settingsMsgs, p.chatID, p.msgID) // the message stops being the settings screen
		d.redrawStatus(ctx, b, p.user, res.view)
		return
	default:
		toast = res.nothing
	}
	if !p.onButton() {
		return
	}
	view, err := d.svc.Settings(ctx, p.user)
	if err != nil {
		d.fail(ctx, b, p.chatID, "settings", err)
		return
	}
	if view.Pending == 0 {
		d.showSettings(ctx, b, p, settingsCloud)
	}
}

func (d *docs) onTransferNo(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		return
	}
	chatID, msgID := p.chatID, p.msgID
	d.out(b).Edit(ctx, chatID, msgID, textTransferDeclined, nil)
}

// isConfirmWord reports whether text is the confirmation word, in any letter case.
func isConfirmWord(text string) bool { return strings.EqualFold(strings.TrimSpace(text), confirmWord) }
