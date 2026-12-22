package telegram

import (
	"strings"
	"testing"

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

// builtButtons is the callback data of every inline keyboard the bot renders,
// with the worst-case values the limits care about.
func builtButtons() []string {
	slug := docsbot.Category(longestSlug())
	token := tg.NewToken()
	statusID := docsbot.StatusMessageID(uuidDoc)

	var kbs []*models.InlineKeyboardMarkup
	add := func(kb *models.InlineKeyboardMarkup) {
		if kb != nil { // a keyboard with nothing to offer here, like a file link the cloud cannot give
			kbs = append(kbs, kb)
		}
	}
	addRender := func(_ string, kb *models.InlineKeyboardMarkup) { add(kb) }

	for _, action := range []string{actCategory, actCategoryGroup, actSetCategory} {
		add(categoryKeyboard(action, uuidDoc))
	}
	for _, doc := range []docsbot.Document{
		{ID: uuidDoc, Kind: docsbot.KindPhoto, Category: slug},
		{ID: uuidDoc, Kind: docsbot.KindPhoto, Category: docsbot.CatInbox},
		{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "application/pdf", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed},
		{ID: uuidDoc, Kind: docsbot.KindDocument, MIME: "image/webp", BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncMissing},
		{ID: uuidDoc, Kind: docsbot.KindDocument, BackupStatus: docsbot.BackupBackedUp, SyncStatus: docsbot.SyncFailed, SyncReason: docsbot.SyncReasonRevoked},
	} {
		add(pickerKeyboard(doc))
		for _, orig := range []string{"", "s", "l:" + string(slug) + ":999", "l:" + string(docsbot.CatInbox) + ":999"} {
			add(cardKeyboard(googleCard(doc, "folder"), orig, ""))
			add(cardKeyboardWith(googleCard(doc, "folder"), orig, "https://example.com/connect", ""))
		}
		add(openFileKeyboard(doc))
	}
	add(connectAskKeyboard([]docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex}))
	add(albumChoiceKeyboard(token, uuidDoc))
	add(renameCancelKeyboard(uuidDoc))
	add(transferOfferKeyboard())
	add(retryKeyboard(uuidDoc))
	add(deleteDataKeyboard())
	// The feedback desk draws the prompt's cancel button from this data.
	add(&models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: btnCancel, CallbackData: feedbackCancelData}}}})
	add((&docs{}).problemKeyboard("choose_album_category")) // the longest scenario a docs error names
	add(myDocsKeyboard())
	add(retryBatchKeyboard(statusID))
	add(statusKeyboard(statusID, statusTally{total: 3, done: 3, failed: 1}))
	add(&models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{inlineToggleRow(true), inlineToggleRow(false)}})

	addRender(renderCatalog(docsbot.Catalog{
		Storage: docsbot.ProviderGoogle, NotInDrive: 1, Inbox: 1,
		Counts: []docsbot.CategoryCount{{Category: slug, Count: 1}},
	}))
	addRender(renderSettings(docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Failed: 2, Retryable: 2, InlineEnabled: true}, "https://example.com/connect", true, screenInfo{}))
	addRender(renderSettings(docsbot.SettingsView{}, "", false, screenInfo{clouds: []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex}}))
	addRender(renderSettings(docsbot.SettingsView{Chosen: docsbot.ProviderYandex}, "https://example.com/connect", true, screenInfo{}))
	addRender(renderCategoryPage(docsbot.CategoryPage{
		Category: slug, Page: 500, Pages: 999, Total: 1, Docs: []docsbot.Document{{ID: uuidDoc, Title: "t"}},
	}))
	addRender(renderFound(docsbot.Found{Query: "q", Docs: []docsbot.Document{{ID: uuidDoc, Title: "t"}}}))
	addRender(renderCatalog(docsbot.Catalog{Inbox: 1, Expiries: 99}))
	reminded := googleCard(docsbot.Document{ID: uuidDoc}, "")
	reminded.Reminder = &docsbot.Reminder{DocID: uuidDoc, ExpiresOn: docsbot.Date{Year: 2027, Month: 12, Day: 31}, LeadDays: 30}
	add(cardKeyboard(reminded, "u", ""))
	addRender(renderReminder(reminded))
	addRender(renderLeads(uuidDoc, reminded.Reminder.ExpiresOn, []docsbot.ReminderOption{{LeadDays: 30}, {LeadDays: 0}}))
	addRender(renderUpcoming([]docsbot.UpcomingReminder{{Reminder: *reminded.Reminder, Title: "t"}}))
	add(reminderDueKeyboard(uuidDoc))

	var data []string
	for _, kb := range kbs {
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
