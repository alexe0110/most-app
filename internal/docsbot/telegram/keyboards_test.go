package telegram

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/emoji"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestCategoryKeyboard_twoPerRowOtherAlone(t *testing.T) {
	tests := []struct {
		action string
		inbox  bool // a new document may go to «Входящие»; a card is sorted out of it
	}{
		{actCategory, true},
		{actCategoryGroup, true},
		{actSetCategory, false},
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			rows := categoryKeyboard(tt.action, "d1").InlineKeyboard
			if tt.inbox {
				require.Len(t, rows[0], 1)
				require.Equal(t, emoji.Inbox.On(models.InlineKeyboardButton{Text: btnToInbox, CallbackData: "d:" + tt.action + ":d1:inbox"}), rows[0][0])
				rows = rows[1:]
			}
			require.Len(t, rows, 6)
			for _, row := range rows[:5] {
				require.Len(t, row, 2)
			}
			for _, row := range rows {
				for _, b := range row {
					require.NotContains(t, b.CallbackData, "inbox")
				}
			}
			require.Len(t, rows[5], 1)
			require.Equal(t, "Другое", rows[5][0].Text)
			require.Equal(t, "d:"+tt.action+":d1:other", rows[5][0].CallbackData)
			require.Equal(t, "Паспорт и ID", rows[0][0].Text)
			require.Equal(t, "Справки", rows[0][1].Text)
		})
	}
}

// keyboardList collects the keyboards of screens; nil is a keyboard with nothing
// to offer, like a file link the cloud cannot give.
type keyboardList []*models.InlineKeyboardMarkup

func (l *keyboardList) add(kb *models.InlineKeyboardMarkup) {
	if kb != nil {
		*l = append(*l, kb)
	}
}

func (l *keyboardList) addRender(_ string, kb *models.InlineKeyboardMarkup) { l.add(kb) }

// cardKeyboards is every keyboard of a document's card and its actions.
func cardKeyboards() keyboardList {
	var kbs keyboardList
	slug := docsbot.Category(longestSlug())
	for _, doc := range []docsbot.Document{
		{ID: uuidDoc, Kind: docsbot.KindPhoto, Category: slug},
		{ID: uuidDoc, Kind: docsbot.KindPhoto, Category: docsbot.CatInbox},
		{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "application/pdf", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed},
		{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "image/webp", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing},
		{ID: uuidDoc, Kind: docsbot.KindDocument, BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, SyncStatus: docsbot.SyncFailed, SyncReason: docsbot.SyncReasonRevoked},
		{ID: uuidDoc, Kind: docsbot.KindDocument, BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "f1"},
	} {
		for _, orig := range []string{"", "s", "l:" + string(slug) + ":999", "l:" + string(docsbot.CatInbox) + ":999"} {
			kbs.add(cardView{card: googleCard(doc, "folder"), orig: orig}.keyboard())
			kbs.add(cardView{card: googleCard(doc, "folder"), orig: orig, reconnectURL: "https://example.com/connect"}.keyboard())
		}
		kbs.addRender(renderMore(googleCard(doc, "")))
		kbs.addRender(renderDeleteConfirm(googleCard(doc, ""), cloudState{}, ""))
	}
	failed := googleCard(docsbot.Document{ID: uuidDoc, BackupStatus: docsbot.BackupFailed}, "")
	kbs.add(cardView{card: failed, status: docsbot.StatusMessageID(uuidDoc)}.keyboard())
	yandexCopy := docsbot.Card{Doc: docsbot.Document{ID: uuidDoc, BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderYandex, RemoteID: "app:/Авто/a.pdf"}}
	kbs.add(cardView{card: yandexCopy, yandexFolder: "Most Files"}.keyboard())
	kbs.addRender(renderMore(yandexCopy))
	for _, fromCard := range []bool{true, false} {
		text, kb, _ := renderCopy(yandexCopy, "Most Files", fromCard)
		kbs.addRender(text, kb)
	}
	unverified := yandexCopy
	unverified.Unverified = true
	kbs.add(cardView{card: unverified, yandexFolder: "Most Files"}.keyboard())
	kbs.addRender(renderDeleteConfirm(yandexCopy, cloudState{}, "Most Files"))
	kbs.add(renameCancelKeyboard(uuidDoc))
	kbs.add(categoryPickerKeyboard(uuidDoc))
	kbs.add(retryKeyboard(uuidDoc))
	kbs.add(openFileKeyboard(yandexCopy.Doc))
	kbs.add(myDocsKeyboard())

	reminded := googleCard(docsbot.Document{ID: uuidDoc}, "")
	reminded.Reminder = &docsbot.Reminder{DocID: uuidDoc, ExpiresOn: docsbot.Date{Year: 2027, Month: 12, Day: 31}, LeadDays: 30}
	kbs.add(cardView{card: reminded, orig: "u"}.keyboard())
	kbs.addRender(renderMore(reminded))
	kbs.addRender(renderReminder(reminded))
	kbs.addRender(renderLeads(uuidDoc, reminded.Reminder.ExpiresOn, []docsbot.ReminderOption{{LeadDays: 30}, {LeadDays: 0}}))
	kbs.add(reminderDueKeyboard(uuidDoc))
	return kbs
}

// listKeyboards is every keyboard of the catalog and the lists it leads to.
func listKeyboards() keyboardList {
	var kbs keyboardList
	slug := docsbot.Category(longestSlug())
	docs := []docsbot.Document{{ID: uuidDoc, Title: "t"}, {ID: uuidDoc, Title: strings.Repeat("Ж", docsbot.MaxTitleRunes), BackupStatus: docsbot.BackupFailed}}
	docs = append(docs, docs...) // colliding titles, the longest one included
	for _, n := range []int{1, 21, 999, 9999} {
		c := everyCategory(n)
		c.Inbox, c.Expiries = n, n
		kbs.addRender(renderCatalog(c))
	}
	for _, p := range []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex} {
		kbs.addRender(renderCategoryPage(docsbot.CategoryPage{Category: slug, Page: 500, Pages: 999, Total: 9999, Docs: docs, Chosen: p, FolderID: "folder"}))
	}
	kbs.addRender(renderCategoryPage(docsbot.CategoryPage{Category: slug, Page: 1, Pages: 1}))
	kbs.addRender(renderFound(docsbot.Found{Query: "q", Page: 999, More: true, Docs: docs}))
	kbs.addRender(renderFound(docsbot.Found{Query: "q", Page: 1}))
	var upcoming []docsbot.UpcomingReminder
	for _, doc := range docs {
		upcoming = append(upcoming, docsbot.UpcomingReminder{Reminder: docsbot.Reminder{DocID: doc.ID}, Title: doc.Title})
	}
	kbs.addRender(renderUpcoming(upcoming))
	kbs.addRender(renderUpcoming(nil))
	return kbs
}

// settingsKeyboards is every keyboard of the settings and what they lead to.
func settingsKeyboards() keyboardList {
	var kbs keyboardList
	const url = "https://example.com/connect"
	info := screenInfo{botUsername: "most_files_bot", clouds: ConnectClouds(true)}
	for _, p := range info.clouds {
		for _, v := range []docsbot.SettingsView{
			{},
			{Storage: p, Chosen: p, Total: 5000, InDrive: 5000, Failed: 5000, Retryable: 4999, Uploadable: 5000, InlineEnabled: true},
			{Storage: p, Chosen: p, AccountUnknown: true},
			{Chosen: p},
		} {
			for _, section := range []settingsSection{settingsMain, settingsCloud, settingsData, settingsInline} {
				kbs.addRender(renderSettings(section, v, url, info))
			}
		}
		kbs.add(connectIntroKeyboard(url, p, oauth.CancellationID("state")))
		kbs.add(disconnectAskKeyboard(p))
		next := docsbot.CopyCursor{ExportCursor: docsbot.ExportCursor{ID: uuidDoc, CreatedAt: time.UnixMicro(cursorUntil - 1)}, Target: docsbot.CloudTarget{Provider: p, Generation: math.MaxInt64}}
		for _, stop := range []docsbot.CopyCheckStop{docsbot.CopyCheckDone, docsbot.CopyCheckNotConnected, docsbot.CopyCheckUnavailable, docsbot.CopyCheckRevoked, docsbot.CopyCheckChanged} {
			kbs.addRender(renderCopyCheck(docsbot.CopyCheck{Provider: p, Stop: stop, Missing: 1, Next: next, Total: 5000, Remaining: 4999,
				MissingDocs: []docsbot.Document{{ID: uuidDoc, Title: strings.Repeat("Ж", docsbot.MaxTitleRunes)}}}, url, true))
		}
	}
	kbs.add(checkStopKeyboard())
	kbs.add(disconnectConfirmKeyboard())
	kbs.add(deleteDataKeyboard())
	return kbs
}

// helpKeyboards is every keyboard of the greeting and the help.
func helpKeyboards() keyboardList {
	var kbs keyboardList
	info := screenInfo{botUsername: "most_files_bot", clouds: ConnectClouds(true)}
	kbs.addRender(renderStart())
	kbs.addRender(renderHelp(info))
	kbs.addRender(renderHelp(screenInfo{}))
	kbs.addRender(renderHelpExpiry(docsbot.Date{}, []docsbot.ReminderOption{{LeadDays: 0}}))
	kbs.addRender(renderHelpCloud(info))
	kbs.addRender(renderHelpPDF())
	offers := &docs{toolsBot: "most_tools_bot"}
	for _, entry := range []docsbot.EventEntry{docsbot.ToolsFromConvert, docsbot.ToolsFromHelp} {
		kbs.addRender(renderHelpPDF(offers.toolsButton(entry)...))
		kbs.addRender(renderTools(offers.toolsBot, entry))
	}
	kbs.addRender(renderHelpChats(info))
	return kbs
}

// builtKeyboards is every inline keyboard the bot renders, with the worst-case
// values the limits care about.
func builtKeyboards() keyboardList {
	token := tg.NewToken()
	kbs := slices.Concat(cardKeyboards(), listKeyboards(), settingsKeyboards(), helpKeyboards())

	for _, action := range []string{actCategory, actCategoryGroup, actSetCategory} {
		kbs.add(categoryKeyboard(action, uuidDoc))
	}
	kbs.add(pickerKeyboard(docsbot.Document{ID: uuidDoc, Kind: docsbot.KindPhoto}))
	kbs.add(pickerKeyboard(docsbot.Document{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "image/heic"}))
	kbs.add(pickerKeyboard(docsbot.Document{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "application/pdf"}))
	kbs.add(albumChoiceKeyboard(token, uuidDoc))
	kbs.add(transferOfferKeyboard())
	kbs.add(exportMoreKeyboard(docsbot.Export{Next: docsbot.ExportCursor{ID: uuidDoc, CreatedAt: time.UnixMicro(cursorUntil - 1)}, Remaining: 5000}))
	// The feedback desk draws the prompt's cancel button from this data.
	kbs.add(&models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: btnCancel, CallbackData: feedbackCancelData}}}})
	kbs.add((&docs{}).problemKeyboard("choose_album_category")) // the longest scenario a docs error names
	kbs.add(statusKeyboard(docsbot.StatusMessageID(uuidDoc), statusTally{total: 5000, finished: 5000, retryable: 5000}))
	return kbs
}

// builtButtons is the callback data of builtKeyboards.
func builtButtons() []string {
	var data []string
	for _, kb := range builtKeyboards() {
		for _, row := range kb.InlineKeyboard {
			for _, b := range row {
				if b.CallbackData != "" { // link buttons carry a URL instead
					data = append(data, b.CallbackData)
				}
			}
		}
	}
	return data
}

func TestBuiltButtons_everyOneParsesFitsAndIsKnown(t *testing.T) {
	known := map[string]bool{}
	for _, tt := range callbackCases() {
		known[tt.want.action] = true
	}

	data := builtButtons()
	require.NotEmpty(t, data)
	for _, d := range data {
		require.LessOrEqual(t, len(d), 64, d)
		if strings.HasPrefix(d, "conv:") {
			continue // the converter package pins its own data
		}
		cd, ok := parseCallback(d)
		require.True(t, ok, d)
		require.True(t, known[cd.action], "%s: an action with no round-trip case", d)
		require.Equal(t, d, cd.String(), "String inverts parse")
	}
}

// A screen has one main action at most, and red is kept for the press that
// deletes a document.
func TestBuiltKeyboards_styles(t *testing.T) {
	for _, kb := range builtKeyboards() {
		primary := 0
		for _, row := range kb.InlineKeyboard {
			for _, b := range row {
				switch b.Style {
				case "":
				case stylePrimary:
					primary++
				case styleDanger:
					require.Equal(t, docCB(actDeleteYes, uuidDoc), b.CallbackData, "%q", b.Text)
				default:
					t.Errorf("%q: unknown style %q", b.Text, b.Style)
				}
			}
		}
		require.LessOrEqual(t, primary, 1, "%v", labels(kb))
	}
}

// Labels fit their row (docs/texts.md); an icon is not part of a label. The name
// of a document in a list has a limit of its own.
func TestKeyboards_labelsFitTheirRow(t *testing.T) {
	limits := map[int]int{1: 25, 2: pairRunes, 3: 10}
	for _, kb := range builtKeyboards() {
		for _, row := range kb.InlineKeyboard {
			for _, btn := range row {
				limit := limits[len(row)]
				switch data, _ := parseCallback(btn.CallbackData); {
				case data.action != actOpenCard || btn.Text == btnReminderOpenDoc:
				case len(data.args) > 0 && data.args[0] == "u":
					limit = upcomingRunes
				default:
					limit = listTitleRunes
				}
				require.LessOrEqual(t, utf8.RuneCountInString(btn.Text), limit, "%q in a row of %d", btn.Text, len(row))
			}
		}
	}
}

func TestPairRows(t *testing.T) {
	const short, long = "Паспорт и ID · 9", "Паспорт и ID · 10" // 16 and 17 characters
	tests := []struct {
		name string
		in   []string
		want [][]string
	}{
		{"none", nil, [][]string{}},
		{"one", []string{short}, [][]string{{short}}},
		{"even", []string{"1", short, "3", "4"}, [][]string{{"1", short}, {"3", "4"}}},
		{"odd: the last is alone", []string{"1", "2", "3"}, [][]string{{"1", "2"}, {"3"}}},
		{"long first", []string{long, "2", "3"}, [][]string{{long}, {"2", "3"}}},
		{"long second", []string{"1", long, "3", "4"}, [][]string{{"1"}, {long}, {"3", "4"}}},
		{"long last", []string{"1", "2", long}, [][]string{{"1", "2"}, {long}}},
		{"only long", []string{long, long}, [][]string{{long}, {long}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buttons []models.InlineKeyboardButton
			for _, text := range tt.in {
				buttons = append(buttons, models.InlineKeyboardButton{Text: text})
			}
			require.Equal(t, tt.want, buttonTexts(pairRows(buttons)))
		})
	}
}

func TestReportButton_dataFitsWhateverTheScenario(t *testing.T) {
	d := &docs{}
	for _, scenario := range []string{"", "load_card", strings.Repeat("a", 200), "Bad Text", "ключ"} {
		btn := d.ReportButton(scenario)

		require.LessOrEqual(t, len(btn.CallbackData), 64, scenario)
		cd, ok := parseCallback(btn.CallbackData)
		require.True(t, ok)
		require.Equal(t, actFeedback, cd.action)
	}
}

func TestPickerKeyboard_infoButtonJoinsTheLastRow(t *testing.T) {
	base := len(categoryKeyboard(actCategory, uuidDoc).InlineKeyboard)
	tests := []struct {
		name string
		doc  docsbot.Document
		want int // buttons in the last row, 0 when there is no extra row
	}{
		{"jpeg: convert and info", docsbot.Document{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "image/jpeg"}, 2},
		{"heic: info alone", docsbot.Document{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "image/heic"}, 1},
		{"video: neither", docsbot.Document{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "video/mp4"}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := pickerKeyboard(tt.doc).InlineKeyboard

			if tt.want == 0 {
				require.Len(t, rows, base)
				return
			}
			require.Len(t, rows, base+1)
			last := rows[len(rows)-1]
			require.Len(t, last, tt.want)
			require.Equal(t, converter.InfoButton(uuidDoc).CallbackData, last[len(last)-1].CallbackData)
		})
	}
}
