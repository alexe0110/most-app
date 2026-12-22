package telegram

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/google/uuid"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// checkTimeLayout shows when a copy check ran.
const checkTimeLayout = "15:04"

// onCheckCopies runs one page of the explicit copy check in place of the
// message: «Проверяю копии…» with «⏹ Остановить», then the result. A user has
// one check at a time; another press while it runs only answers «Уже
// проверяю». Updates are handled concurrently, so «Остановить» reaches the
// running check through copyChecks.
func (d *docs) onCheckCopies(ctx context.Context, b *bot.Bot, p press) {
	if !p.hasMsg {
		d.out(b).Answer(ctx, p.queryID)
		return
	}
	checkCtx, stop := context.WithCancel(ctx)
	defer stop()
	token, ok := d.claimCopyCheck(p.tgUser, stop)
	if !ok {
		d.out(b).Answer(ctx, p.queryID, tg.WithToast(toastCheckRunning))
		return
	}
	defer d.copyChecks.TakeIf(p.tgUser, func(r copyCheckRun) bool { return r.token == token })
	d.out(b).Answer(ctx, p.queryID)
	forgetSettings(d.settingsMsgs, p.chatID, p.msgID) // the message stops being the settings screen
	after := p.data.copyCursor()
	d.out(b).Edit(ctx, p.chatID, p.msgID, textCheckRunning, tg.WithKeyboard(checkStopKeyboard()))
	res, err := d.svc.CheckCopies(checkCtx, p.user, after)
	if err != nil {
		d.fail(ctx, b, p.chatID, "check copies", err)
		return
	}
	d.log.InfoContext(ctx, "copies checked", "user_id", p.user, "checked", res.Checked(), "present", res.Present,
		"missing", res.Missing, "unknown", res.Unknown, "stop", int(res.Stop), "remaining", res.Remaining)
	url, haveURL := "", false
	if res.Stop == docsbot.CopyCheckRevoked {
		url, haveURL = d.connectURL(ctx, p.user)
	}
	text, kb := renderCopyCheck(res, url, haveURL)
	d.out(b).Edit(ctx, p.chatID, p.msgID, text, tg.WithKeyboard(kb))
}

// Compact the UUID to leave room for the provider and a full int64 generation
// within Telegram's 64 bytes. The button carries no account identifier.
func copyCursorCB(c docsbot.CopyCursor) string {
	id, err := uuid.Parse(string(c.ID))
	if err != nil {
		return docCB(actCheckCopies, "")
	}
	return docCB(actCheckCopies, docsbot.DocumentID(base64.RawURLEncoding.EncodeToString(id[:])),
		strconv.FormatInt(c.CreatedAt.UnixMicro(), 36), string(c.Target.Provider), strconv.FormatInt(c.Target.Generation, 36))
}

// Buttons without a binding (including older buttons) restart at the oldest file.
func (c callbackData) copyCursor() docsbot.CopyCursor {
	if len(c.args) != 3 {
		return docsbot.CopyCursor{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(string(c.docID))
	if err != nil || len(raw) != len(uuid.UUID{}) {
		return docsbot.CopyCursor{}
	}
	gen, err := strconv.ParseInt(c.args[2], 36, 64)
	if err != nil || gen < 0 {
		return docsbot.CopyCursor{}
	}
	target := docsbot.CloudTarget{Provider: docsbot.Provider(c.args[1]), Generation: gen}
	c.docID, c.args = docsbot.DocumentID(uuid.UUID(raw).String()), c.args[:1]
	pos, ok := c.exportCursor()
	if !ok {
		return docsbot.CopyCursor{}
	}
	return docsbot.CopyCursor{ExportCursor: pos, Target: target}
}

// claimCopyCheck records the user's check as running, with its stop; false
// when one already is. The token releases only this check's entry.
func (d *docs) claimCopyCheck(user int64, stop context.CancelFunc) (string, bool) {
	d.copyChecksMu.Lock()
	defer d.copyChecksMu.Unlock()
	if _, running := d.copyChecks.Get(user); running {
		return "", false
	}
	token := tg.NewToken()
	d.copyChecks.Set(user, copyCheckRun{stop: stop, token: token})
	return token, true
}

// onCheckStop stops the user's running copy check; its handler then shows
// what it checked so far. With none running (it ended, or the bot restarted
// and the check died with it), the message goes back to the settings screen.
func (d *docs) onCheckStop(ctx context.Context, b *bot.Bot, p press) {
	if run, ok := d.copyChecks.Get(p.tgUser); ok {
		run.stop()
		return
	}
	d.onSettingsBack(ctx, b, p)
}

func checkStopKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{{Text: btnCheckStop, CallbackData: docCB(actCheckStop, "")}},
	}}
}

// renderCopyCheck draws a page of the copy check: how many copies it checked
// and when, the outcomes that occurred, why it stopped, and the ways on: the
// cards of the missing documents, the next page, reconnecting or starting
// over, and back to the settings. reconnectURL is used only when haveURL.
func renderCopyCheck(res docsbot.CopyCheck, reconnectURL string, haveURL bool) (string, *models.InlineKeyboardMarkup) {
	return copyCheckText(res), copyCheckKeyboard(res, reconnectURL, haveURL)
}

func copyCheckText(res docsbot.CopyCheck) string {
	if res.Stop == docsbot.CopyCheckNotConnected {
		return textCheckNotConnected
	}
	cloud := cloudOf(res.Provider)
	b := &strings.Builder{}
	n := res.Checked()
	switch {
	case n > 0:
		fmt.Fprintf(b, textCheckHead, n, plural(n, pluralCopyOne, pluralCopyFew, pluralCopyMany), cloud.Loc, res.CheckedAt.Format(checkTimeLayout))
		for _, line := range []struct {
			text  string
			count int
		}{
			{textCheckPresent, res.Present}, {textCheckMissing, res.Missing}, {textCheckUnknown, res.Unknown},
			{textCheckOtherAccount, res.OtherAccount}, {textCheckSkipped, res.Skipped}, {textCheckRecent, res.Recent},
		} {
			if line.count > 0 {
				fmt.Fprintf(b, "\n"+line.text, line.count)
			}
		}
	case res.Total == 0 && res.Stop == docsbot.CopyCheckDone:
		fmt.Fprintf(b, textCheckNone, cloud.Loc)
	}
	paragraph(b, checkStopText(res.Stop, cloud))
	switch {
	case continues(res.Stop) && res.Remaining > 0:
		paragraph(b, fmt.Sprintf(textCheckLeft, res.Remaining, res.Total))
	case res.Stop == docsbot.CopyCheckDone && res.Total > 0:
		paragraph(b, textCheckAllDone)
	}
	if n > 0 {
		var hints []string
		if res.Missing > 0 {
			hints = append(hints, textCheckMissingHint)
		}
		if res.Unknown > 0 {
			hints = append(hints, textCheckUnknownHint)
		}
		paragraph(b, strings.Join(append(hints, textCheckMoment), " "))
	}
	return b.String()
}

// checkStopText explains an early stop, "" for a page checked to its end.
func checkStopText(stop docsbot.CopyCheckStop, cloud cloudName) string {
	switch stop {
	case docsbot.CopyCheckInterrupted:
		return textCheckInterrupted
	case docsbot.CopyCheckUnavailable:
		return fmt.Sprintf(textCheckUnavailable, cloud.Title)
	case docsbot.CopyCheckRevoked:
		return fmt.Sprintf(textCheckRevoked, cloud.Dat)
	case docsbot.CopyCheckChanged:
		return textCheckChanged
	}
	return ""
}

// continues reports whether the check may go on from where it stopped.
func continues(stop docsbot.CopyCheckStop) bool {
	return stop == docsbot.CopyCheckDone || stop == docsbot.CopyCheckInterrupted || stop == docsbot.CopyCheckUnavailable
}

// paragraph appends s as a new paragraph; "" adds nothing.
func paragraph(b *strings.Builder, s string) {
	if s == "" {
		return
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString(s)
}

func copyCheckKeyboard(res docsbot.CopyCheck, reconnectURL string, haveURL bool) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	for _, doc := range res.MissingDocs {
		// 📥: the file is not in the cloud, the document is in Telegram.
		label := "📥 " + typeIcon(doc) + " " + truncateMiddle(doc.Title, listTitleRunes)
		rows = append(rows, []models.InlineKeyboardButton{{Text: label, CallbackData: docCB(actOpenCard, doc.ID)}})
	}
	switch {
	case continues(res.Stop) && res.Remaining > 0:
		data := docCB(actCheckCopies, "")
		if !res.Next.IsZero() {
			data = copyCursorCB(res.Next)
		}
		label := fmt.Sprintf(btnCheckMore, res.NextPage())
		if res.Stop == docsbot.CopyCheckUnavailable {
			// The page starts again with the copy the cloud did not answer about.
			label = btnCheckAgain
		}
		rows = append(rows, []models.InlineKeyboardButton{{Text: label, CallbackData: data}})
	case res.Stop == docsbot.CopyCheckRevoked && haveURL:
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnReconnect, URL: reconnectURL}})
	case res.Stop == docsbot.CopyCheckChanged:
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnCheckRestart, CallbackData: docCB(actCheckCopies, "")}})
	}
	rows = append(rows, []models.InlineKeyboardButton{{Text: btnBack, CallbackData: docCB(actSettings, "")}})
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}
