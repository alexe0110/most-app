package telegram

import (
	"cmp"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// renderCatalog lists «Входящие» and the categories with counts, then the
// upcoming expiries when there are any; nil keyboard means an empty list.
func renderCatalog(c docsbot.Catalog) (string, *models.InlineKeyboardMarkup) {
	if len(c.Counts) == 0 && c.Inbox == 0 {
		return textCatalogEmpty, nil
	}
	b := &strings.Builder{}
	b.WriteString(textCatalogTitle)
	if c.Storage != "" && c.NotInDrive > 0 {
		fmt.Fprintf(b, "\n\n"+textNotInDrive, c.NotInDrive, plural(c.NotInDrive, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany), cloudOf(c.Storage).Loc)
	}
	counts := make(map[docsbot.Category]int, len(c.Counts))
	cats := make([]docsbot.Category, 0, len(c.Counts))
	for _, cc := range c.Counts {
		counts[cc.Category] = cc.Count
		cats = append(cats, cc.Category)
	}
	var rows [][]models.InlineKeyboardButton
	if c.Inbox > 0 {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         fmt.Sprintf(textInboxCount, docsbot.CatInbox.Label(), c.Inbox),
			CallbackData: docCB(actListCat, "", string(docsbot.CatInbox), "1"),
		}})
	}
	rows = append(rows, categoryRows(cats, func(cat docsbot.Category) models.InlineKeyboardButton {
		return models.InlineKeyboardButton{
			Text:         fmt.Sprintf("%s (%d)", cat.Label(), counts[cat]),
			CallbackData: docCB(actListCat, "", string(cat), "1"),
		}
	})...)
	if c.Expiries > 0 {
		rows = append(rows, []models.InlineKeyboardButton{{Text: fmt.Sprintf(textUpcomingCount, c.Expiries), CallbackData: docCB(actUpcoming, "")}})
	}
	if c.Storage != "" && c.NotInDrive > 0 {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnTransfer, CallbackData: docCB(actTransfer, "")}})
	}
	return b.String(), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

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

// renderCategoryPage lists one page of a category, a card-opening button per document.
func renderCategoryPage(p docsbot.CategoryPage) (string, *models.InlineKeyboardMarkup) {
	text := fmt.Sprintf(textCategoryTitle, html.EscapeString(p.Category.Label()), p.Total, plural(p.Total, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany))
	var rows [][]models.InlineKeyboardButton
	for _, doc := range p.Docs {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         listLabel(doc, activeCloud(p.Storage, p.Account)),
			CallbackData: docCB(actOpenCard, doc.ID, "l", string(p.Category), strconv.Itoa(p.Page)),
		}})
	}
	if nav := paginationRow(p); nav != nil {
		rows = append(rows, nav)
	}
	if url := folderURL(p.Chosen, p.FolderID); url != "" {
		rows = append(rows, []models.InlineKeyboardButton{{Text: btnOpenCategoryFolder, URL: url}})
	}
	rows = append(rows, []models.InlineKeyboardButton{{Text: btnBackToCats, CallbackData: docCB(actListBack, "")}})
	return text, &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// paginationRow shows ◀ page/pages ▶; arrows appear only where there is a page.
func paginationRow(p docsbot.CategoryPage) []models.InlineKeyboardButton {
	if p.Pages <= 1 {
		return nil
	}
	var prev, next string
	if p.Page > 1 {
		prev = docCB(actListCat, "", string(p.Category), strconv.Itoa(p.Page-1))
	}
	if p.Page < p.Pages {
		next = docCB(actListCat, "", string(p.Category), strconv.Itoa(p.Page+1))
	}
	return pagerRow(fmt.Sprintf("%d/%d", p.Page, p.Pages), prev, next)
}

// pagerRow is ◀ label ▶ of a paged list; an arrow appears only with its data.
func pagerRow(label, prev, next string) []models.InlineKeyboardButton {
	var row []models.InlineKeyboardButton
	if prev != "" {
		row = append(row, models.InlineKeyboardButton{Text: "◀", CallbackData: prev})
	}
	row = append(row, models.InlineKeyboardButton{Text: label, CallbackData: docCB(actNoop, "")})
	if next != "" {
		row = append(row, models.InlineKeyboardButton{Text: "▶", CallbackData: next})
	}
	return row
}

// renderFound lists one page of search results; nil keyboard means nothing
// was found. The pages re-run the remembered query (searchCB), and a card
// opened from a page returns to it.
func renderFound(f docsbot.Found) (string, *models.InlineKeyboardMarkup) {
	if f.BlankQuery {
		return textSearchHint, nil
	}
	if len(f.Docs) == 0 {
		return fmt.Sprintf(textNothingFound, html.EscapeString(f.Query)), nil
	}
	page := strconv.Itoa(f.Page)
	var rows [][]models.InlineKeyboardButton
	for _, doc := range f.Docs {
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         listLabel(doc, activeCloud(f.Storage, f.Account)),
			CallbackData: docCB(actOpenCard, doc.ID, "s", page),
		}})
	}
	if f.Page > 1 || f.More {
		var prev, next string
		if f.Page > 1 {
			prev = searchCB(f.Page - 1)
		}
		if f.More {
			next = searchCB(f.Page + 1)
		}
		rows = append(rows, pagerRow(page, prev, next))
	}
	return foundTitle(f), &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// foundTitle heads a search page: the exact count when it is known (a single
// page, or the last one), otherwise how many are shown and that more exist.
func foundTitle(f docsbot.Found) string {
	from, to := f.From(), f.From()+len(f.Docs)-1
	switch {
	case f.More:
		return fmt.Sprintf(textFoundMore, to, from, to)
	case f.Page > 1:
		return fmt.Sprintf(textFoundRange, to, plural(to, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany), from, to)
	}
	return fmt.Sprintf(textFoundTitle, to, plural(to, pluralDocumentOne, pluralDocumentFew, pluralDocumentMany))
}

// listTitleRunes is how many runes of a title one list or search button shows.
const listTitleRunes = 30

// listLabel is a document's button text in a list or search result:
// "<storage> <type> <title>", e.g. "☁️ 📄 ВНЖ". The storage icon says where the
// file lives relative to the active cloud ("" for none): ☁️ in it, ⛅ in another
// cloud or another account of it, 📥 only in Telegram, also when its remote
// file is gone. An unverified copy counts as the active account's. The type icon
// says what it is (🖼 image, 📄 anything else). Without an active cloud any
// cloud copy is ☁️, and 📥 would tell nothing, so it is left out.
func listLabel(doc docsbot.Document, active docsbot.Binding) string {
	label := typeIcon(doc) + " " + truncateMiddle(doc.Title, listTitleRunes)
	if icon := storageIcon(doc, active); icon != "" {
		return icon + " " + label
	}
	return label
}

// activeCloud is the binding a list marks copies against: the active cloud
// ("" for none) and its account ("" unknown).
func activeCloud(p docsbot.Provider, account docsbot.AccountKey) docsbot.Binding {
	return docsbot.Binding{Provider: p, Active: p != "", Account: account}
}

func storageIcon(doc docsbot.Document, active docsbot.Binding) string {
	inCloud := doc.InDrive() && doc.SyncStatus != docsbot.SyncMissing
	switch {
	case doc.BackupReason == docsbot.BackupReasonManual || doc.BackupReason == docsbot.BackupReasonUncertain:
		return "⚠️"
	case doc.BackupReason == docsbot.BackupReasonIndependent:
		if active.Provider != "" && (active.Provider != docsbot.ProviderYandex || active.Classify(docsbot.ProviderYandex, doc.BackupAccount) == docsbot.CopyOtherAccount) {
			return "⛅"
		}
		return "☁️"
	case inCloud && (active.Provider == "" || active.Acts(doc)):
		return "☁️"
	case inCloud: // another cloud, or another account of the active one
		return "⛅"
	case active.Provider != "":
		return "📥"
	}
	return ""
}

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
