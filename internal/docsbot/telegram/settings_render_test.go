package telegram

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

const consentURL = "https://auth.example/consent"

// bothClouds is a deployment with everything configured.
func bothClouds() screenInfo {
	return screenInfo{botUsername: "most_files_bot", privacyURL: "https://most.example/privacy", clouds: ConnectClouds(true)}
}

func TestRenderSettings_mainScreen(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	copies := func(p docsbot.Provider, n int) docsbot.CloudCount { return docsbot.CloudCount{Provider: p, Count: n} }
	tests := []struct {
		name string
		view docsbot.SettingsView
		want string // after the title and before the privacy link
	}{
		{
			"no cloud, no documents", docsbot.SettingsView{},
			"☁️ <b>Облако не подключено</b>\nОтправка в другие чаты выключена\n\n<b>Документов пока нет</b>",
		},
		{
			"no cloud: that all are in Telegram goes without saying", docsbot.SettingsView{Total: 21, OnlyTelegram: 21, InlineEnabled: true},
			"☁️ <b>Облако не подключено</b>\nОтправка в другие чаты включена\n\n<b>21 документ</b>",
		},
		{
			"no cloud, copies in both", docsbot.SettingsView{Total: 6, OnlyTelegram: 1, OtherClouds: []docsbot.CloudCount{copies(google, 3), copies(yandex, 2)}},
			"☁️ <b>Облако не подключено</b>\nОтправка в другие чаты выключена\n\n" +
				"<b>6 документов</b>\n• На Google Диске — 3\n• На Яндекс Диске — 2\n• Только в Telegram — 1",
		},
		{
			"every document in the cloud", docsbot.SettingsView{Storage: google, Chosen: google, Total: 1, InDrive: 1},
			"☁️ <b>Google Диск подключён</b>\nОтправка в другие чаты выключена\n\n<b>1 документ</b>\n• На Google Диске — 1",
		},
		{
			"the connected cloud goes first", docsbot.SettingsView{Storage: yandex, Chosen: yandex, Total: 30, InDrive: 28, OtherClouds: []docsbot.CloudCount{copies(google, 2)}, InlineEnabled: true},
			"☁️ <b>Яндекс Диск подключён</b>\nОтправка в другие чаты включена\n\n<b>30 документов</b>\n• На Яндекс Диске — 28\n• На Google Диске — 2",
		},
		{
			"every kind of place", docsbot.SettingsView{
				Storage: google, Chosen: google, Total: 5004, InDrive: 4000, OtherAccount: 500, Missing: 5, Restorable: 4, Unknown: 9, OnlyTelegram: 390,
				Pending: 20, Failed: 300, Retryable: 300, Uploadable: 370, OtherClouds: []docsbot.CloudCount{copies(yandex, 100)},
			},
			"☁️ <b>Google Диск подключён</b>\nОтправка в другие чаты выключена\n\n" +
				"<b>5004 документа</b>\n• На Google Диске — 4000\n• На Google Диске, в другом аккаунте — 500\n• На Яндекс Диске — 100\n" +
				"• Файла больше нет в облаке — 5\n• Результат загрузки неизвестен — 9\n• Только в Telegram — 390\n\n" +
				textSettingsRestore + "\n\n" +
				"В очереди на загрузку — 20\n⚠️ Не загрузились — 300\nПовторить загрузку можно в разделе «Облако».",
		},
		{
			"access lost", docsbot.SettingsView{Chosen: yandex, Total: 3, OnlyTelegram: 1, Failed: 1, OtherClouds: []docsbot.CloudCount{copies(yandex, 1), copies(google, 1)}},
			"⚠️ <b>Нет доступа к Яндекс Диску</b>\nОтправка в другие чаты выключена\n\n" +
				"<b>3 документа</b>\n• На Яндекс Диске — 1\n• На Google Диске — 1\n• Только в Telegram — 1\n\n⚠️ Не загрузились — 1",
		},
		{
			"account unknown", docsbot.SettingsView{Storage: google, Chosen: google, AccountUnknown: true, Total: 2, InDrive: 2},
			"⚠️ <b>Не удалось проверить аккаунт Google Диска</b>\nОтправка в другие чаты выключена\n\n<b>2 документа</b>\n• На Google Диске — 2",
		},
		{
			"gone files of a cloud that cannot take them back: no advice", docsbot.SettingsView{Total: 3, Missing: 1, OnlyTelegram: 2},
			"☁️ <b>Облако не подключено</b>\nОтправка в другие чаты выключена\n\n<b>3 документа</b>\n• Файла больше нет в облаке — 1\n• Только в Telegram — 2",
		},
		{
			"unknown outcomes that can be repeated", docsbot.SettingsView{Storage: google, Chosen: google, Total: 2, Unknown: 2, Retryable: 2, Uploadable: 2},
			"☁️ <b>Google Диск подключён</b>\nОтправка в другие чаты выключена\n\n" +
				"<b>2 документа</b>\n• Результат загрузки неизвестен — 2\n\nПовторить загрузку можно в разделе «Облако».",
		},
		{
			"only unknown outcomes: nothing is said to be in Telegram alone", docsbot.SettingsView{Storage: yandex, Chosen: yandex, Total: 2, Unknown: 2},
			"☁️ <b>Яндекс Диск подключён</b>\nОтправка в другие чаты выключена\n\n<b>2 документа</b>\n• Результат загрузки неизвестен — 2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderSettings(settingsMain, tt.view, "", bothClouds())
			require.Equal(t, "⚙️ <b>Настройки</b>\n\n"+tt.want+"\n\n<a href=\"https://most.example/privacy\">Как я храню данные</a>", glyphs(text))
			require.Equal(t, [][]string{{"Облако", "Мои данные"}, {"Отправка в другие чаты"}, {"💬 Написать разработчикам"}}, labels(kb))
			require.Equal(t, [][]string{{"d:st:c", "d:st:d"}, {"d:st:i"}, {"d:fb:s"}}, buttonTargets(kb))

			noPrivacy, _ := renderSettings(settingsMain, tt.view, "", screenInfo{})
			require.Equal(t, "⚙️ <b>Настройки</b>\n\n"+tt.want, glyphs(noPrivacy))
		})
	}
}

func TestRenderSettings_cloudSection(t *testing.T) {
	const google, yandex = docsbot.ProviderGoogle, docsbot.ProviderYandex
	const back = "d:st"
	googleOnly := screenInfo{clouds: ConnectClouds(false)}
	tests := []struct {
		name        string
		view        docsbot.SettingsView
		info        screenInfo
		url         string
		want        string
		wantLabels  [][]string
		wantTargets [][]string
	}{
		{
			"no cloud: one button per cloud", docsbot.SettingsView{Total: 2, OnlyTelegram: 2}, bothClouds(), "",
			"☁️ <b>Облако не подключено</b>\n" + textCloudConnect,
			[][]string{{"Подключить Google Диск"}, {"Подключить Яндекс Диск"}, {btnToSettings}},
			[][]string{{"d:cna:google"}, {"d:cna:yandex"}, {back}},
		},
		{
			"no cloud, Yandex Disk is not configured", docsbot.SettingsView{}, googleOnly, "",
			"☁️ <b>Облако не подключено</b>\n" + textCloudConnect,
			[][]string{{"Подключить Google Диск"}, {btnToSettings}}, [][]string{{"d:cna:google"}, {back}},
		},
		{
			"connected, nothing to do", docsbot.SettingsView{Storage: google, Chosen: google}, bothClouds(), consentURL,
			"☁️ <b>Google Диск подключён</b>\n\nЧтобы сменить облако, отключи текущее. Файлы на Google Диске останутся.",
			[][]string{{btnReconnect}, {"Отключить Google Диск"}, {btnToSettings}}, [][]string{{consentURL}, {"d:dca"}, {back}},
		},
		{
			"the only cloud there is: nothing to change it for", docsbot.SettingsView{Storage: google, Chosen: google, Total: 1, InDrive: 1, Checkable: 1}, googleOnly, consentURL,
			"☁️ <b>Google Диск подключён</b>",
			[][]string{{btnCheckCopies}, {btnReconnect}, {"Отключить Google Диск"}, {btnToSettings}}, [][]string{{"d:ck"}, {consentURL}, {"d:dca"}, {back}},
		},
		{
			"everything to do", docsbot.SettingsView{
				Storage: yandex, Chosen: yandex, Total: 5000, InDrive: 1, Checkable: 1, OnlyTelegram: 4998, Pending: 3, Failed: 1000, Retryable: 1000, Uploadable: 4995, Unknown: 1,
			}, bothClouds(), consentURL,
			"☁️ <b>Яндекс Диск подключён</b>\n\nЧтобы сменить облако, отключи текущее. Файлы на Яндекс Диске останутся.\n\n" +
				"В очереди на загрузку — 3\n⚠️ Не загрузились — 1000\n\n" +
				"⚠️ Результат загрузки неизвестен — 1. Проверь папку в облаке: копии могут быть уже там.",
			[][]string{{btnCheckCopies}, {"Загрузить в облако (4995)"}, {"Повторить загрузку (1000)"}, {btnReconnect}, {"Отключить Яндекс Диск"}, {btnToSettings}},
			[][]string{{"d:ck"}, {"d:tr"}, {"d:rta"}, {consentURL}, {"d:dca"}, {back}},
		},
		{
			"only failed ones: one button for them", docsbot.SettingsView{Storage: google, Chosen: google, Total: 2, OnlyTelegram: 2, Failed: 2, Retryable: 2, Uploadable: 2}, googleOnly, "",
			"☁️ <b>Google Диск подключён</b>\n\n⚠️ Не загрузились — 2",
			[][]string{{"Повторить загрузку (2)"}, {"Отключить Google Диск"}, {btnToSettings}}, [][]string{{"d:rta"}, {"d:dca"}, {back}},
		},
		{
			"uploads on their way are not offered again", docsbot.SettingsView{Storage: google, Chosen: google, Total: 2, OnlyTelegram: 2, Pending: 2}, googleOnly, "",
			"☁️ <b>Google Диск подключён</b>\n\nВ очереди на загрузку — 2",
			[][]string{{"Отключить Google Диск"}, {btnToSettings}}, [][]string{{"d:dca"}, {back}},
		},
		{
			"copies the check cannot verify are not offered to it", docsbot.SettingsView{Storage: yandex, Chosen: yandex, Total: 4, InDrive: 4}, bothClouds(), "",
			"☁️ <b>Яндекс Диск подключён</b>\n\nЧтобы сменить облако, отключи текущее. Файлы на Яндекс Диске останутся.",
			[][]string{{"Отключить Яндекс Диск"}, {btnToSettings}}, [][]string{{"d:dca"}, {back}},
		},
		{
			"every file is gone: one may be back from the trash", docsbot.SettingsView{Storage: google, Chosen: google, Total: 1, Missing: 1, Restorable: 1, Checkable: 1}, googleOnly, "",
			"☁️ <b>Google Диск подключён</b>",
			[][]string{{btnCheckCopies}, {"Отключить Google Диск"}, {btnToSettings}}, [][]string{{"d:ck"}, {"d:dca"}, {back}},
		},
		{
			"copies elsewhere are not checked", docsbot.SettingsView{Storage: google, Chosen: google, Total: 3, OtherAccount: 1, OtherClouds: []docsbot.CloudCount{{Provider: yandex, Count: 2}}}, googleOnly, "",
			"☁️ <b>Google Диск подключён</b>",
			[][]string{{"Отключить Google Диск"}, {btnToSettings}}, [][]string{{"d:dca"}, {back}},
		},
		{
			"access lost: reconnecting goes first", docsbot.SettingsView{Chosen: google, Total: 3, OnlyTelegram: 1, Failed: 1, OtherClouds: []docsbot.CloudCount{{Provider: google, Count: 2}}}, bothClouds(), consentURL,
			"⚠️ <b>Нет доступа к Google Диску</b>\nДокументы в Telegram на месте. Чтобы загружать и проверять копии, подключи тот же аккаунт Google.\n\n" +
				"Чтобы сменить облако, отключи текущее. Файлы на Google Диске останутся.\n\n⚠️ Не загрузились — 1",
			[][]string{{btnReconnect}, {"Отключить Google Диск"}, {btnToSettings}}, [][]string{{consentURL}, {"d:dca"}, {back}},
		},
		{
			"access lost to a cloud that is switched off since", docsbot.SettingsView{Chosen: yandex}, googleOnly, consentURL,
			"⚠️ <b>Нет доступа к Яндекс Диску</b>\nДокументы в Telegram на месте. Чтобы загружать и проверять копии, подключи тот же аккаунт Яндекса.\n\n" +
				"Чтобы сменить облако, отключи текущее. Файлы на Яндекс Диске останутся.",
			[][]string{{"Отключить Яндекс Диск"}, {btnToSettings}}, [][]string{{"d:dca"}, {back}},
		},
		{
			"account unknown: a new consent would be refused", docsbot.SettingsView{Storage: google, Chosen: google, AccountUnknown: true, Total: 3, InDrive: 2, Checkable: 2, OnlyTelegram: 1, Failed: 1}, bothClouds(), consentURL,
			"⚠️ <b>Не удалось проверить аккаунт Google Диска</b>\n" + textCloudRenew + "\n\n⚠️ Не загрузились — 1",
			[][]string{{btnCheckCopies}, {"Отключить Google Диск"}, {btnToSettings}}, [][]string{{"d:ck"}, {"d:dca"}, {back}},
		},
		{
			"only unknown outcomes: nothing to upload, repeat or check", docsbot.SettingsView{Storage: yandex, Chosen: yandex, Total: 2, Unknown: 2}, bothClouds(), "",
			"☁️ <b>Яндекс Диск подключён</b>\n\nЧтобы сменить облако, отключи текущее. Файлы на Яндекс Диске останутся.\n\n" +
				"⚠️ Результат загрузки неизвестен — 2. Проверь папку в облаке: копии могут быть уже там.",
			[][]string{{"Отключить Яндекс Диск"}, {btnToSettings}}, [][]string{{"d:dca"}, {back}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderSettings(settingsCloud, tt.view, tt.url, tt.info)
			require.Equal(t, tt.want, glyphs(text))
			require.Equal(t, tt.wantLabels, labels(kb))
			require.Equal(t, tt.wantTargets, buttonTargets(kb))
			for i, row := range kb.InlineKeyboard {
				leads := i == 0 && row[0].Text == btnReconnect && tt.view.Storage == ""
				require.Equal(t, leads, row[0].Style == stylePrimary, "%q", row[0].Text)
			}
		})
	}
}

func TestRenderSettings_dataAndInlineSections(t *testing.T) {
	const how = "Когда отправка включена, набери в любом чате <code>@most_files_bot полис</code> и выбери документ.\n\n"
	const title = "\n\nЧтобы добавить под файлом название документа, начни запрос с плюса: <code>@most_files_bot +полис</code>. " +
		"Название тоже увидят все участники чата. К фото его не добавляю."
	const who = "Список документов видишь только ты. Выбранный файл увидят все участники чата."
	const privacy = "\n\n<a href=\"https://most.example/privacy\">Как я храню данные</a>"
	tests := []struct {
		name        string
		section     settingsSection
		view        docsbot.SettingsView
		info        screenInfo
		want        string
		wantLabels  [][]string
		wantTargets [][]string
	}{
		{"data", settingsData, docsbot.SettingsView{Total: 1}, bothClouds(), "📁 " + textMyData + privacy,
			[][]string{{"📤 Прислать все документы"}, {"🗑️ Удалить мои данные"}, {btnToSettings}}, [][]string{{"d:exp:s"}, {"d:dd"}, {"d:st"}}},
		{"data: nothing to send", settingsData, docsbot.SettingsView{}, screenInfo{}, "📁 " + textMyData,
			[][]string{{"🗑️ Удалить мои данные"}, {btnToSettings}}, [][]string{{"d:dd"}, {"d:st"}}},
		{"inline off", settingsInline, docsbot.SettingsView{}, bothClouds(), "📤 <b>Отправка в другие чаты выключена</b>\n\n" + how + who + title,
			[][]string{{"Включить отправку"}, {btnToSettings}}, [][]string{{"d:inl:1"}, {"d:st"}}},
		{"inline on", settingsInline, docsbot.SettingsView{InlineEnabled: true}, bothClouds(), "📤 <b>Отправка в другие чаты включена</b>\n\n" + how + who + title,
			[][]string{{"Выключить отправку"}, {btnToSettings}}, [][]string{{"d:inl:0"}, {"d:st"}}},
		{"inline without a bot name", settingsInline, docsbot.SettingsView{}, screenInfo{}, "📤 <b>Отправка в другие чаты выключена</b>\n\n" + who,
			[][]string{{"Включить отправку"}, {btnToSettings}}, [][]string{{"d:inl:1"}, {"d:st"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kb := renderSettings(tt.section, tt.view, consentURL, tt.info)
			require.Equal(t, tt.want, glyphs(text))
			require.Equal(t, tt.wantLabels, labels(kb))
			require.Equal(t, tt.wantTargets, buttonTargets(kb))
		})
	}
}

// What the deployment names is escaped, and the longest of it fits a message.
func TestSettingsAndHelp_deploymentValues(t *testing.T) {
	long := screenInfo{botUsername: strings.Repeat("a", 32), privacyURL: `https://most.example/privacy?a=1&b="<2>` + strings.Repeat("c", 2000), clouds: ConnectClouds(true)}
	view := docsbot.SettingsView{Total: 1}
	for name, render := range map[string]func() string{
		"settings": func() string { text, _ := renderSettings(settingsMain, view, "", long); return text },
		"data":     func() string { text, _ := renderSettings(settingsData, view, "", long); return text },
		"help":     func() string { text, _ := renderHelp(long); return text },
	} {
		t.Run(name, func(t *testing.T) {
			text := render()
			require.Contains(t, text, `<a href="https://most.example/privacy?a=1&amp;b=&#34;&lt;2&gt;ccc`)
			require.LessOrEqual(t, utf8.RuneCountInString(text), 4096)
		})
	}
}
