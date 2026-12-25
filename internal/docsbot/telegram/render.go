package telegram

import (
	"cmp"
	"fmt"
	"html"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// screenInfo is what the settings texts name that depends on the deployment.
type screenInfo struct {
	botUsername string // without @; empty leaves the inline hint out
	privacyURL  string // empty leaves the privacy line out
	// clouds are the clouds the user can connect, one button each; more than one
	// adds the hint on how to switch.
	clouds []docsbot.Provider
}

// renderSettings draws the /settings screen: storage state, document counts, and
// the available actions. connectURL is the consent link of the chosen cloud for
// the reconnect button; haveURL is false when it could not be built (then that
// button is left out).
func renderSettings(v docsbot.SettingsView, connectURL string, haveURL bool, info screenInfo) (string, *models.InlineKeyboardMarkup) {
	return settingsText(v, info), settingsKeyboard(v, connectURL, haveURL, info)
}

// settingsText is the /settings text for the three states: no cloud chosen,
// the chosen cloud connected, or the chosen cloud without access.
func settingsText(v docsbot.SettingsView, info screenInfo) string {
	b := &strings.Builder{}
	switch {
	case v.Storage != "":
		fmt.Fprintf(b, textSettingsOn, cloudOf(v.Storage).Title)
	case v.Chosen != "":
		fmt.Fprintf(b, textSettingsRevoked, cloudOf(v.Chosen).Nom)
	default:
		b.WriteString(textSettingsOff)
	}
	if v.AccountUnknown {
		b.WriteString("\n" + textSettingsUnknownAccount)
	}
	if v.Chosen != "" && len(info.clouds) > 1 {
		b.WriteString("\n" + textSettingsSwitch)
	}
	fmt.Fprintf(b, "\n\n"+textSettingsTotal, v.Total)
	if v.Storage != "" {
		fmt.Fprintf(b, "\n"+textSettingsInDrive, v.InDrive)
		if v.OtherAccount > 0 {
			fmt.Fprintf(b, "\n"+textSettingsInOtherAccount, cloudOf(v.Storage).Loc, v.OtherAccount)
		}
		for _, c := range v.OtherClouds {
			fmt.Fprintf(b, "\n"+textSettingsInOtherCloud, cloudOf(c.Provider).Loc, c.Count)
		}
		fmt.Fprintf(b, "\n"+textSettingsTelegram, v.OnlyTelegram)
	}
	if v.Unknown > 0 {
		fmt.Fprintf(b, "\n"+textSettingsUnknownCopies, v.Unknown)
	}
	if v.Failed > 0 {
		fmt.Fprintf(b, "\n"+textSettingsFailed, v.Failed)
	}
	if info.botUsername != "" {
		fmt.Fprintf(b, "\n\n"+textSettingsInline, html.EscapeString(info.botUsername))
	}
	if info.privacyURL != "" {
		fmt.Fprintf(b, "\n\n"+textPrivacy, html.EscapeString(info.privacyURL))
	}
	return b.String()
}

// settingsKeyboard offers a cloud to connect while none is chosen; otherwise
// disconnecting and, below it, reconnecting the chosen one, connected or not:
// another cloud is connected after a disconnect.
func settingsKeyboard(v docsbot.SettingsView, connectURL string, haveURL bool, info screenInfo) *models.InlineKeyboardMarkup {
	var rows [][]models.InlineKeyboardButton
	if chosen := cmp.Or(v.Storage, v.Chosen); chosen != "" {
		rows = append(rows, []models.InlineKeyboardButton{disconnectButton(chosen)})
		if haveURL {
			rows = append(rows, []models.InlineKeyboardButton{{Text: btnReconnect, URL: connectURL}})
		}
	} else {
		// The consent link is built when the user presses a cloud's button.
		rows = append(rows, connectAskKeyboard(info.clouds).InlineKeyboard...)
	}
	// Retry only makes sense while cloud storage is connected; a disconnected retry would
	// re-fail every document and spam reconnect prompts.
	if v.Storage != "" && v.Retryable > 0 && !v.AccountUnknown {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text: fmt.Sprintf("%s (%d)", btnRetryAll, v.Retryable), CallbackData: docCB(actRetryAll, ""),
		}})
	}
	if v.Storage != "" && v.InDrive > 0 {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnCheckCopies, CallbackData: docCB(actCheckCopies, "")}})
	}
	rows = append(rows, inlineToggleRow(v.InlineEnabled))
	rows = append(rows, []models.InlineKeyboardButton{iconChat.on(models.InlineKeyboardButton{Text: btnFeedback, CallbackData: docCB(actFeedback, "", fbSettings)})})
	rows = append(rows, []models.InlineKeyboardButton{{Text: btnDeleteData, CallbackData: docCB(actDeleteData, "")}})
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// renderInline turns an inline answer into Telegram results and, for the states
// that have nothing to show, the button above them that opens the bot. Results
// carry no caption: the file is sent as it is stored.
func renderInline(res docsbot.InlineResult) ([]models.InlineQueryResult, *models.InlineQueryResultsButton) {
	results := make([]models.InlineQueryResult, 0, len(res.Docs))
	for _, doc := range res.Docs {
		desc := inlineDescription(doc)
		if doc.Kind == docsbot.KindPhoto {
			results = append(results, &models.InlineQueryResultCachedPhoto{
				ID: string(doc.ID), PhotoFileID: doc.TgFileID, Title: doc.Title, Description: desc,
			})
			continue
		}
		results = append(results, &models.InlineQueryResultCachedDocument{
			ID: string(doc.ID), DocumentFileID: doc.TgFileID, Title: doc.Title, Description: desc,
		})
	}
	var text string
	switch res.State {
	case docsbot.InlineUnknown:
		text = btnInlineUnknown
	case docsbot.InlineEmpty:
		text = btnInlineEmpty
	case docsbot.InlineDisabled:
		text = btnInlineDisabled
	default:
		return results, nil
	}
	return results, &models.InlineQueryResultsButton{Text: text, StartParameter: startInline}
}

// inlineDescription is the grey line under a result: «Category · type · size».
func inlineDescription(doc docsbot.Document) string {
	parts := []string{doc.Category.Label()}
	if t := fileType(doc); t != "" {
		parts = append(parts, t)
	}
	if sz := humanSize(doc.FileSize); sz != "" {
		parts = append(parts, sz)
	}
	return strings.Join(parts, " · ")
}

// typeIcon says what a document is: 🖼 an image, 📄 anything else.
func typeIcon(doc docsbot.Document) string {
	if doc.Kind == docsbot.KindPhoto || strings.HasPrefix(doc.MIME, "image/") {
		return "🖼"
	}
	return "📄"
}

// truncateMiddle shortens s to n runes by cutting the middle, so both the start
// and the end (often a number or a year) stay visible: "Договор аренды…2026".
func truncateMiddle(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	tail := (n - 1) / 2
	head := n - 1 - tail
	return strings.TrimRight(string(r[:head]), " ") + "…" + strings.TrimLeft(string(r[len(r)-tail:]), " ")
}

// truncate shortens s to n runes, adding an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// plural picks the Russian noun form for n: one (1, 21), few (2-4, 22-24) or
// many (0, 5-20, 25-30...).
func plural(n int, one, few, many string) string {
	if n < 0 {
		n = -n
	}
	switch {
	case n%100 >= 11 && n%100 <= 14:
		return many
	case n%10 == 1:
		return one
	case n%10 >= 2 && n%10 <= 4:
		return few
	default:
		return many
	}
}
