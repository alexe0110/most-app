package telegram

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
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
				require.Equal(t, btnToInbox, rows[0][0].Text)
				require.Equal(t, "d:"+tt.action+":d1:inbox", rows[0][0].CallbackData)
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
		{ID: uuidDoc, Kind: docsbot.KindDocument, BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed, SyncReason: docsbot.SyncReasonRevoked},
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

// builtKeyboards is every inline keyboard the bot renders, with the worst-case
// values the limits care about.
func builtKeyboards() keyboardList {
	slug := docsbot.Category(longestSlug())
	token := tg.NewToken()
	kbs := cardKeyboards()

	for _, action := range []string{actCategory, actCategoryGroup, actSetCategory} {
		kbs.add(categoryKeyboard(action, uuidDoc))
	}
	kbs.add(pickerKeyboard(docsbot.Document{ID: uuidDoc, Kind: docsbot.KindPhoto}))
	kbs.add(pickerKeyboard(docsbot.Document{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "image/heic"}))
	kbs.add(connectAskKeyboard([]docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex}))
	kbs.add(albumChoiceKeyboard(token, uuidDoc))
	kbs.add(transferOfferKeyboard())
	kbs.add(deleteDataKeyboard())
	// The feedback desk draws the prompt's cancel button from this data.
	kbs.add(&models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: btnCancel, CallbackData: feedbackCancelData}}}})
	kbs.add((&docs{}).problemKeyboard("choose_album_category")) // the longest scenario a docs error names
	kbs.add(statusKeyboard(docsbot.StatusMessageID(uuidDoc), statusTally{total: 3, done: 3, failed: 1}))
	kbs.add(&models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{inlineToggleRow(true), inlineToggleRow(false)}})

	kbs.addRender(renderCatalog(docsbot.Catalog{
		Storage: docsbot.ProviderGoogle, NotInDrive: 1, Inbox: 1,
		Counts: []docsbot.CategoryCount{{Category: slug, Count: 1}},
	}))
	kbs.addRender(renderCatalog(docsbot.Catalog{Inbox: 1, Expiries: 99}))
	kbs.addRender(renderSettings(docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Failed: 2, Retryable: 2, InlineEnabled: true}, "https://example.com/connect", true, screenInfo{}))
	kbs.addRender(renderSettings(docsbot.SettingsView{}, "", false, screenInfo{clouds: []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex}}))
	kbs.addRender(renderSettings(docsbot.SettingsView{Chosen: docsbot.ProviderYandex}, "https://example.com/connect", true, screenInfo{}))
	kbs.addRender(renderCategoryPage(docsbot.CategoryPage{
		Category: slug, Page: 500, Pages: 999, Total: 1, Docs: []docsbot.Document{{ID: uuidDoc, Title: "t"}},
	}))
	kbs.addRender(renderFound(docsbot.Found{Query: "q", Docs: []docsbot.Document{{ID: uuidDoc, Title: "t"}}}))
	kbs.addRender(renderUpcoming([]docsbot.UpcomingReminder{{Reminder: docsbot.Reminder{DocID: uuidDoc}, Title: "t"}}))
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

// Labels fit their row (docs/texts.md); an icon is not part of a label.
func TestCardKeyboards_labelsFitTheirRow(t *testing.T) {
	limits := map[int]int{1: 25, 2: 15, 3: 10}
	for _, kb := range cardKeyboards() {
		for _, row := range labels(kb) {
			for _, label := range row {
				require.LessOrEqual(t, utf8.RuneCountInString(label), limits[len(row)], "%q in a row of %d", label, len(row))
			}
		}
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
