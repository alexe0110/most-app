package telegram

import (
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/emoji"
)

// settingsSection is a part of the settings screen, the argument of actSettings.
type settingsSection string

const (
	settingsMain   settingsSection = ""
	settingsCloud  settingsSection = "c"
	settingsData   settingsSection = "d"
	settingsInline settingsSection = "i"
)

// screenInfo is what the help and settings texts name that depends on the deployment.
type screenInfo struct {
	botUsername string // without @; empty leaves out what needs it
	privacyURL  string // empty leaves the privacy link out
	// clouds are the clouds the user can connect, one button each; more than one
	// adds the hint on how to switch.
	clouds []docsbot.Provider
}

// renderSettings draws a section of the settings (HTML). connectURL is the
// consent link of the chosen cloud for the reconnect button, "" to leave the
// button out.
func renderSettings(section settingsSection, v docsbot.SettingsView, connectURL string, info screenInfo) (string, *models.InlineKeyboardMarkup) {
	var text string
	var rows [][]models.InlineKeyboardButton
	switch section {
	case settingsCloud:
		text, rows = cloudSectionText(v, info), cloudSectionRows(v, connectURL, info)
	case settingsData:
		text, rows = dataSection(v, info)
	case settingsInline:
		text, rows = inlineSection(v, info)
	default:
		return settingsText(v, info), settingsKeyboard()
	}
	rows = append(rows, []models.InlineKeyboardButton{settingsButton(btnToSettings, settingsMain)})
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// settingsButton opens a section of the settings in place of the message.
func settingsButton(label string, section settingsSection) models.InlineKeyboardButton {
	btn := models.InlineKeyboardButton{Text: label, CallbackData: docCB(actSettings, "")}
	if section != settingsMain {
		btn.CallbackData = docCB(actSettings, "", string(section))
	}
	return btn
}

// settingsText is the first screen: the cloud, inline mode and the documents.
func settingsText(v docsbot.SettingsView, info screenInfo) string {
	b := &strings.Builder{}
	paragraph(b, emoji.Sliders.Tag()+" "+textSettings)
	paragraph(b, cloudHead(v)+"\n"+inlineState(v))
	paragraph(b, documentCounts(v))
	if v.Restorable > 0 {
		paragraph(b, textSettingsRestore)
	}
	uploads := uploadLines(v)
	if v.Retryable > 0 {
		uploads = strings.TrimPrefix(uploads+"\n"+textSettingsRetry, "\n")
	}
	paragraph(b, uploads)
	paragraph(b, privacyLink(info))
	return b.String()
}

func settingsKeyboard() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{
		{settingsButton(btnCloud, settingsCloud), settingsButton(btnMyData, settingsData)},
		{settingsButton(btnInline, settingsInline)},
		{feedbackButton(fbSettings)},
	}}
}

// cloudHead is what is known of the chosen cloud. It is not «подключён» while
// its access is lost or nobody knows whose account it is.
func cloudHead(v docsbot.SettingsView) string {
	switch {
	case v.Chosen == "":
		return placeLine(textCloudOff)
	case v.Storage == "":
		return troubleLine(fmt.Sprintf(textCloudNoAccess, cloudOf(v.Chosen).Dat))
	case v.AccountUnknown:
		return troubleLine(fmt.Sprintf(textCloudAccountUnknown, cloudOf(v.Storage).Gen))
	}
	return placeLine(fmt.Sprintf(textCloudOn, cloudOf(v.Storage).Title))
}

func inlineState(v docsbot.SettingsView) string {
	if v.InlineEnabled {
		return textInlineOn
	}
	return textInlineOff
}

// documentCounts is how many documents there are and where, each counted once;
// places without any are left out. That all of them are in Telegram goes without
// saying until a cloud comes into it.
func documentCounts(v docsbot.SettingsView) string {
	if v.Total == 0 {
		return textSettingsEmpty
	}
	lines := []string{fmt.Sprintf(textSettingsTotal, v.Total, plural(v.Total, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany))}
	if v.InDrive > 0 {
		lines = append(lines, fmt.Sprintf(textSettingsCopies, cloudOf(v.Storage).LocTitle, v.InDrive))
	}
	if v.OtherAccount > 0 {
		lines = append(lines, fmt.Sprintf(textSettingsOtherAccount, cloudOf(v.Storage).LocTitle, v.OtherAccount))
	}
	for _, c := range v.OtherClouds {
		lines = append(lines, fmt.Sprintf(textSettingsCopies, cloudOf(c.Provider).LocTitle, c.Count))
	}
	if v.Missing > 0 {
		lines = append(lines, fmt.Sprintf(textSettingsMissing, v.Missing))
	}
	if v.Unknown > 0 {
		lines = append(lines, fmt.Sprintf(textSettingsUnknown, v.Unknown))
	}
	if v.OnlyTelegram > 0 && (v.Chosen != "" || len(lines) > 1) {
		lines = append(lines, fmt.Sprintf(textSettingsTelegram, v.OnlyTelegram))
	}
	return strings.Join(lines, "\n")
}

// uploadLines counts the uploads on their way and the failed ones, "" for none.
func uploadLines(v docsbot.SettingsView) string {
	var lines []string
	if v.Pending > 0 {
		lines = append(lines, fmt.Sprintf(textSettingsPending, v.Pending))
	}
	if v.Failed > 0 {
		lines = append(lines, troubleLine(fmt.Sprintf(textSettingsFailed, v.Failed)))
	}
	return strings.Join(lines, "\n")
}

// privacyLink is the link to the privacy page, "" when there is none.
func privacyLink(info screenInfo) string {
	if info.privacyURL == "" {
		return ""
	}
	return fmt.Sprintf(textPrivacy, html.EscapeString(info.privacyURL))
}

func cloudSectionText(v docsbot.SettingsView, info screenInfo) string {
	b := &strings.Builder{}
	b.WriteString(cloudHead(v))
	switch {
	case v.Chosen == "":
		b.WriteString("\n" + textCloudConnect)
	case v.Storage == "":
		b.WriteString("\n" + fmt.Sprintf(textCloudRegain, cloudOf(v.Chosen).Account))
	case v.AccountUnknown:
		b.WriteString("\n" + textCloudRenew)
	}
	another := slices.ContainsFunc(info.clouds, func(p docsbot.Provider) bool { return p != v.Chosen })
	if v.Chosen != "" && !v.AccountUnknown && another {
		paragraph(b, fmt.Sprintf(textCloudSwitch, cloudOf(v.Chosen).Loc))
	}
	paragraph(b, uploadLines(v))
	if v.Unknown > 0 {
		paragraph(b, troubleLine(fmt.Sprintf(textCloudUnknown, v.Unknown)))
	}
	return b.String()
}

// cloudSectionRows offers the clouds to connect while none is chosen; otherwise
// what can be done with the chosen one now. Another cloud is connected after a
// disconnect.
func cloudSectionRows(v docsbot.SettingsView, connectURL string, info screenInfo) [][]models.InlineKeyboardButton {
	if v.Chosen == "" {
		// The consent link is built when the user presses a cloud's button.
		return connectAskKeyboard(info.clouds).InlineKeyboard
	}
	var rows [][]models.InlineKeyboardButton
	add := func(btn models.InlineKeyboardButton) { rows = append(rows, []models.InlineKeyboardButton{btn}) }
	if v.Checkable > 0 {
		add(models.InlineKeyboardButton{Text: btnCheckCopies, CallbackData: docCB(actCheckCopies, "")})
	}
	if v.Uploadable > v.Retryable { // else it is the same as the retry
		add(models.InlineKeyboardButton{Text: fmt.Sprintf("%s (%d)", btnUploadAll, v.Uploadable), CallbackData: docCB(actTransfer, "")})
	}
	if v.Retryable > 0 {
		add(models.InlineKeyboardButton{Text: fmt.Sprintf("%s (%d)", btnRetryUpload, v.Retryable), CallbackData: docCB(actRetryAll, "")})
	}
	// While the account is unknown a new consent is refused, and the link is to
	// Google Drive when the chosen cloud is switched off.
	if connectURL != "" && !v.AccountUnknown && slices.Contains(info.clouds, v.Chosen) {
		btn := models.InlineKeyboardButton{Text: btnReconnect, URL: connectURL}
		if v.Storage == "" { // then nothing goes before it
			btn.Style = stylePrimary
		}
		add(btn)
	}
	add(disconnectButton(v.Chosen))
	return rows
}

func dataSection(v docsbot.SettingsView, info screenInfo) (string, [][]models.InlineKeyboardButton) {
	b := &strings.Builder{}
	paragraph(b, emoji.Folder.Tag()+" "+textMyData)
	paragraph(b, privacyLink(info))
	var rows [][]models.InlineKeyboardButton
	if v.Total > 0 {
		rows = append(rows, []models.InlineKeyboardButton{
			emoji.Send.On(models.InlineKeyboardButton{Text: btnExportAll, CallbackData: docCB(actExport, "", exportFromSettings)}),
		})
	}
	return b.String(), append(rows, []models.InlineKeyboardButton{deleteDataButton()})
}

// inlineSection says who sees what before the user turns the mode on. The
// button names what it does, so a press never depends on the state.
func inlineSection(v docsbot.SettingsView, info screenInfo) (string, [][]models.InlineKeyboardButton) {
	btn := models.InlineKeyboardButton{Text: btnTurnInlineOn, CallbackData: docCB(actInline, "", "1")}
	if v.InlineEnabled {
		btn = models.InlineKeyboardButton{Text: btnTurnInlineOff, CallbackData: docCB(actInline, "", "0")}
	}
	b := &strings.Builder{}
	paragraph(b, emoji.Send.Tag()+" <b>"+inlineState(v)+"</b>")
	paragraph(b, inlineHow(info))
	return b.String(), [][]models.InlineKeyboardButton{{btn}}
}

// inlineHow is who sees what when a document is sent from any chat and, as far as the
// bot knows its own name, how to send one, with or without its title.
func inlineHow(info screenInfo) string {
	if info.botUsername == "" {
		return textInlineWho
	}
	name := html.EscapeString(info.botUsername)
	return fmt.Sprintf(textInlineHow, name) + "\n\n" + textInlineWho + "\n\n" + fmt.Sprintf(textInlineTitleHow, name, titledPrefix)
}
