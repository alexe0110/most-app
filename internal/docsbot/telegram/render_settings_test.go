package telegram

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestRenderSettings_noExportButton(t *testing.T) {
	for _, connected := range []bool{false, true} {
		_, kb := renderSettings(docsbot.SettingsView{Storage: cloudIf(connected), Total: 5}, "https://x", true, screenInfo{})
		for _, row := range kb.InlineKeyboard {
			for _, btn := range row {
				require.NotEqual(t, "d:exp", btn.CallbackData)
				require.NotContains(t, btn.Text, "Прислать все")
			}
		}
	}
}

func TestRenderSettings_screenInfoLines(t *testing.T) {
	tests := []struct {
		name string
		v    docsbot.SettingsView
		info screenInfo
		want []string
		not  []string
	}{
		{
			"not connected names no cloud", docsbot.SettingsView{},
			screenInfo{},
			[]string{"Облако: не подключено", "в отдельную папку в твоём облаке"},
			[]string{"Отправка из любого чата", "Как я обращаюсь"},
		},
		{
			"connected does not repeat the folder", docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Total: 3, InDrive: 2, OnlyTelegram: 1},
			screenInfo{},
			[]string{"Google Диск: подключён ✅", "Документов: 3", "☁️ В облаке: 2", "📥 Только в Telegram: 1"},
			[]string{"Most Docs"},
		},
		{
			"another cloud is counted apart from the active one",
			docsbot.SettingsView{
				Storage: docsbot.ProviderYandex, Total: 81, InDrive: 1, OnlyTelegram: 1,
				OtherClouds: []docsbot.CloudCount{{Provider: docsbot.ProviderGoogle, Count: 79}},
			},
			screenInfo{},
			[]string{"☁️ В облаке: 1\n⛅ Ещё на Google Диске: 79\n📥 Только в Telegram: 1"},
			[]string{"по записям"},
		},
		{
			"another account of the active cloud is counted apart",
			docsbot.SettingsView{
				Storage: docsbot.ProviderGoogle, Total: 6, InDrive: 1, OtherAccount: 3, OnlyTelegram: 1,
				OtherClouds: []docsbot.CloudCount{{Provider: docsbot.ProviderYandex, Count: 1}},
			},
			screenInfo{},
			[]string{"☁️ В облаке: 1\n⛅ Ещё на Google Диске, в другом аккаунте: 3\n⛅ Ещё на Яндекс Диске: 1\n📥 Только в Telegram: 1"},
			nil,
		},
		{
			"no other cloud, no other-cloud line", docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Total: 2, InDrive: 2},
			screenInfo{},
			[]string{"☁️ В облаке: 2"},
			[]string{"⛅"},
		},
		{
			"no active cloud shows no cloud counts", docsbot.SettingsView{Chosen: docsbot.ProviderGoogle, Total: 3, OnlyTelegram: 3},
			screenInfo{},
			[]string{"Документов: 3"},
			[]string{"☁️ В облаке", "⛅", "Только в Telegram"},
		},
		{
			"username and url", docsbot.SettingsView{},
			screenInfo{botUsername: "most_files_bot", privacyURL: "https://x.example/privacy"},
			[]string{"набери @most_files_bot и слово из названия", "Как я обращаюсь с данными: https://x.example/privacy"},
			nil,
		},
		{
			"failed uploads are counted", docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Failed: 4, Retryable: 4},
			screenInfo{},
			[]string{"⚠️ Не загрузились: 4"},
			[]string{textSettingsUnknownAccount},
		},
		{
			"copies of an unknown account are in the cloud count, with no line of their own",
			docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Total: 84, InDrive: 84},
			screenInfo{},
			[]string{"☁️ В облаке: 84"},
			[]string{"неизвестным аккаунтом", "Аккаунт не проверен", "провер"},
		},
		{
			"an unknown account is explained where it blocks a retry",
			docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Total: 3, InDrive: 2, OnlyTelegram: 1, Failed: 1, AccountUnknown: true},
			screenInfo{},
			[]string{textSettingsUnknownAccount, "⚠️ Не загрузились: 1"},
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, _ := renderSettings(tt.v, "https://auth.example", true, tt.info)
			for _, w := range tt.want {
				require.Contains(t, text, w)
			}
			for _, n := range tt.not {
				require.NotContains(t, text, n)
			}
			require.NotContains(t, text, "%!")
		})
	}
}

func TestHelpText_fitsAMessageWithTheLongestOptionalLines(t *testing.T) {
	d := &docs{botUsername: strings.Repeat("a", 32), privacyURL: "https://" + strings.Repeat("a", 2000) + ".example/privacy"}

	require.LessOrEqual(t, utf8.RuneCountInString(d.helpText()), 4096)
}

func TestRenderSettings_retryOnlyEligible(t *testing.T) {
	for _, tt := range []struct {
		name string
		view docsbot.SettingsView
		want string
	}{
		{"acknowledged independent copies", docsbot.SettingsView{Storage: docsbot.ProviderYandex, Total: 6, InDrive: 6}, ""},
		{"manual and eligible mixed", docsbot.SettingsView{Storage: docsbot.ProviderYandex, Total: 6, OnlyTelegram: 3, Unknown: 3, Failed: 3, Retryable: 3}, btnRetryAll + " (3)"},
		{"unknown account", docsbot.SettingsView{Storage: docsbot.ProviderGoogle, AccountUnknown: true, Failed: 1, Retryable: 1}, ""},
		{"no eligible failures", docsbot.SettingsView{Storage: docsbot.ProviderYandex, Total: 6, Unknown: 6}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, kb := renderSettings(tt.view, "", false, screenInfo{})
			var got string
			for _, row := range kb.InlineKeyboard {
				for _, btn := range row {
					if btn.CallbackData == docCB(actRetryAll, "") {
						got = btn.Text
					}
				}
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func TestRenderSettings_checkCopiesButton(t *testing.T) {
	for _, tt := range []struct {
		name string
		view docsbot.SettingsView
		want bool
	}{
		{"active cloud with copies", docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Total: 84, InDrive: 84}, true},
		{"active cloud without copies", docsbot.SettingsView{Storage: docsbot.ProviderGoogle, Total: 2, OnlyTelegram: 2}, false},
		{"copies only in another account or cloud", docsbot.SettingsView{
			Storage: docsbot.ProviderGoogle, Total: 3, OtherAccount: 1,
			OtherClouds: []docsbot.CloudCount{{Provider: docsbot.ProviderYandex, Count: 2}},
		}, false},
		{"cloud without access", docsbot.SettingsView{Chosen: docsbot.ProviderGoogle, Total: 2}, false},
		{"no cloud", docsbot.SettingsView{Total: 2}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, kb := renderSettings(tt.view, "", false, screenInfo{})
			var got bool
			for _, row := range kb.InlineKeyboard {
				for _, btn := range row {
					if btn.CallbackData == docCB(actCheckCopies, "") {
						got = btn.Text == btnCheckCopies
					}
				}
			}
			require.Equal(t, tt.want, got)
		})
	}
}

// cloudIf is the active cloud of a connected user (Google), "" otherwise.
func cloudIf(connected bool) docsbot.Provider {
	if connected {
		return docsbot.ProviderGoogle
	}
	return ""
}
