package telegram_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/oauth"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

type failingSettings struct{}

func (failingSettings) Settings(context.Context, docsbot.UserID) (docsbot.SettingsView, error) {
	return docsbot.SettingsView{}, errors.New("boom")
}

// openSettings is what the bot remembers of the settings after presses on
// message 777, the one /settings sends.
func openSettings(t *testing.T, presses ...string) *telegram.SettingsMessages {
	t.Helper()
	msgs := telegram.NewSettingsMessages()
	b, _, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithSettingsMessages(msgs))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	b.ProcessUpdate(ctx, commandUpdate("settings"))
	for _, data := range presses {
		b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, data))
	}
	return msgs
}

// After OAuth the settings message the user came from shows its section again; a
// message the bot does not remember (restart, expired) is left alone.
func TestNotifyConnected_settingsMessage(t *testing.T) {
	const connected = "☁️ <b>Google Диск подключён</b>"
	tests := []struct {
		name     string
		msgs     func(*testing.T) *telegram.SettingsMessages
		want     string // in the redrawn message; "" for none
		wantData []string
	}{
		{"main screen", func(t *testing.T) *telegram.SettingsMessages { return openSettings(t) },
			"⚙️ <b>Настройки</b>\n\n" + connected, []string{"d:st:c", "d:st:d", "d:st:i", "d:fb:s"}},
		{"cloud section", func(t *testing.T) *telegram.SettingsMessages { return openSettings(t, "d:st:c") },
			connected, []string{"d:dca", "d:st"}},
		{"data section", func(t *testing.T) *telegram.SettingsMessages { return openSettings(t, "d:st:d") },
			"📁 <b>Мои данные</b>", []string{"d:dd", "d:st"}},
		{"inline section", func(t *testing.T) *telegram.SettingsMessages { return openSettings(t, "d:st:i") },
			"📤 <b>Отправка в другие чаты выключена</b>", []string{"d:inl:1", "d:st"}},
		{"back on the main screen", func(t *testing.T) *telegram.SettingsMessages { return openSettings(t, "d:st:c", "d:st") },
			"⚙️ <b>Настройки</b>\n\n" + connected, []string{"d:st:c", "d:st:d", "d:st:i", "d:fb:s"}},
		{"cloud section after a press that started nothing", func(t *testing.T) *telegram.SettingsMessages { return openSettings(t, "d:st:c", "d:tr") },
			connected, []string{"d:dca", "d:st"}},
		{"the message is not the settings any more", func(t *testing.T) *telegram.SettingsMessages { return openSettings(t, "d:dc") }, "", nil},
		{"unknown message is skipped silently", func(*testing.T) *telegram.SettingsMessages { return telegram.NewSettingsMessages() }, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := tt.msgs(t)
			e := newNotifierEnv(t)
			var logs lockedBuffer
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.NewJSONHandler(&logs, nil)),
				telegram.WithConnectSettings(msgs, e.svc))

			require.NoError(t, notify(t.Context(), currentNotice("google")))
			require.Regexp(t, `"msg":"storage connected"[^\n]*"provider":"google"`, logs.String(), "the connected cloud is named")

			sends := e.api.callsOf("sendMessage")
			require.Len(t, sends, 1)
			require.Equal(t, connected, telegram.Glyphs(sends[0].text))
			edits := e.api.callsOf("editMessageText")
			if tt.want == "" {
				require.Empty(t, edits)
				return
			}
			require.Len(t, edits, 1)
			require.Equal(t, "777", edits[0].messageID)
			require.True(t, strings.HasPrefix(telegram.Glyphs(edits[0].text), tt.want), edits[0].text)
			require.Equal(t, tt.wantData, buttonDatas(t, edits[0].markup))
		})
	}
}

// The redrawn screen carries an icon, so it follows the switch and falls back
// once like any other; the notice before it is not sent again.
func TestNotifyConnected_settingsMessageCustomEmoji(t *testing.T) {
	const icon = "icon_custom_emoji_id"
	const accept = "" // the notice goes first
	tests := []struct {
		name  string
		opts  []telegram.ConnectOption
		fault string
		want  []bool // for each edit: it carries the custom emoji
	}{
		{name: "on by default", want: []bool{true}},
		{name: "off", opts: []telegram.ConnectOption{telegram.WithConnectCustomEmoji(false)}, want: []bool{false}},
		{name: "refused", fault: badEmojiOnButton, want: []bool{true, false}},
		{name: "another refusal", fault: apiFault(400, "Bad Request: message to edit not found"), want: []bool{true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := openSettings(t)
			e := newNotifierEnv(t)
			if tt.fault != "" {
				e.api.messageFaults = []string{accept, tt.fault}
			}
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler),
				append(tt.opts, telegram.WithConnectSettings(msgs, e.svc))...)

			require.NoError(t, notify(t.Context(), currentNotice("google")))

			require.Len(t, e.api.callsOf("sendMessage"), 1)
			edits := e.api.callsOf("editMessageText")
			require.Len(t, edits, len(tt.want))
			for i, edit := range edits {
				require.Equal(t, tt.want[i], strings.Contains(edit.markup, icon), edit.markup)
			}
		})
	}
}

func TestNotifyConnected_settingsFailuresDoNotFailTheCallback(t *testing.T) {
	t.Run("edit fails", func(t *testing.T) {
		msgs := openSettings(t)
		e := newNotifierEnv(t)
		e.api.editErr = "Bad Request: message to edit not found"
		notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler),
			telegram.WithConnectSettings(msgs, e.svc))

		require.NoError(t, notify(t.Context(), currentNotice("google")))
		require.Len(t, e.api.callsOf("editMessageText"), 1)
	})

	t.Run("settings cannot be loaded", func(t *testing.T) {
		msgs := openSettings(t)
		e := newNotifierEnv(t)
		notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler),
			telegram.WithConnectSettings(msgs, failingSettings{}))

		require.NoError(t, notify(t.Context(), currentNotice("google")))
		require.Empty(t, e.api.callsOf("editMessageText"))
	})
}

func TestNotifyConnected_transferOfferCountsWhatThePressUploads(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{0, ""}, // the uploads in flight alone are no reason to ask
		{1, "Загрузить на Google Диск 1 документ из Telegram?"},
		{2, "Загрузить на Google Диск 2 документа из Telegram?"},
		{5, "Загрузить на Google Диск 5 документов из Telegram?"},
		{11, "Загрузить на Google Диск 11 документов из Telegram?"},
		{21, "Загрузить на Google Диск 21 документ из Telegram?"},
		{22, "Загрузить на Google Диск 22 документа из Telegram?"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.n), func(t *testing.T) {
			e := newNotifierEnv(t)
			for i := range tt.n {
				e.repo.Seed(docsbot.Document{
					UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: fmt.Sprint("d", i), TgFileUniqueID: fmt.Sprint("u", i),
				})
			}
			for _, s := range []docsbot.BackupStatus{docsbot.BackupPending, docsbot.BackupUploading, docsbot.BackupBackedUp, docsbot.BackupTooLarge} {
				e.repo.Seed(docsbot.Document{
					UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Title: string(s), TgFileUniqueID: string(s), BackupStatus: s,
				})
			}
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler))

			require.NoError(t, notify(t.Context(), currentNotice("google")))

			sends := e.api.callsOf("sendMessage")
			if tt.want == "" {
				require.Len(t, sends, 1, "only the connected note when there is nothing to upload")
				return
			}
			require.Len(t, sends, 2)
			require.Equal(t, tt.want, sends[1].text)
			require.Contains(t, sends[1].markup, "d:try")
			require.Contains(t, sends[1].markup, "d:trn")
		})
	}
}

func currentNotice(provider string) oauth.Notice {
	return oauth.Notice{UserID: docsbottest.TestUserID, Provider: provider, GuardProvider: provider,
		Current: func(context.Context) (bool, error) { return true, nil }}
}

// What the user reads after a consent the bot refused or accepted for another
// account. A refusal is skipped once its guard is no longer current.
func TestNotifyConnected_outcomeText(t *testing.T) {
	tests := []struct {
		name       string
		provider   string
		notice     func(*oauth.Notice)
		current    bool
		want       string // the first message; "" for none
		wantMarkup string
	}{
		{name: "another cloud is busy", provider: "yandex", current: true,
			notice: func(n *oauth.Notice) { n.GuardProvider, n.Busy = "google", true },
			want: "Не подключил Яндекс Диск: копии уже сохраняются на Google Диске. " +
				"Одновременно работает только одно облако — сначала отключи Google Диск в /settings."},
		{name: "another cloud was busy", provider: "yandex", current: false,
			notice: func(n *oauth.Notice) { n.GuardProvider, n.Busy = "google", true }},
		{name: "another account is connected", provider: "google", current: true,
			notice: func(n *oauth.Notice) { n.Busy, n.OtherAccount = true, true },
			want: "Не подключил Google Диск: не удалось подтвердить, что это тот же аккаунт. " +
				"Чтобы сменить аккаунт, сначала отключи Google Диск — файлы в прежнем аккаунте останутся.",
			wantMarkup: `"text":"Отключить Google Диск","callback_data":"d:dca"`},
		{name: "another account was connected", provider: "google", current: false,
			notice: func(n *oauth.Notice) { n.Busy, n.OtherAccount = true, true }},
		{name: "connected another account", provider: "yandex", current: true,
			notice: func(n *oauth.Notice) { n.AccountChanged = true },
			want: "☁️ <b>Яндекс Диск подключён</b>\n\nЭто другой аккаунт. Копии в прежнем, если они там есть, остаются на месте: " +
				"правки и удаление в боте их не затронут."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newNotifierEnv(t)
			notice := currentNotice(tt.provider)
			tt.notice(&notice)
			notice.Current = func(context.Context) (bool, error) { return tt.current, nil }
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler))
			require.NoError(t, notify(t.Context(), notice))
			sends := e.api.callsOf("sendMessage")
			if tt.want == "" {
				require.Empty(t, sends)
				return
			}
			require.NotEmpty(t, sends)
			if notice.Busy {
				require.Len(t, sends, 1, "a refusal is the only message")
			}
			require.Equal(t, tt.want, telegram.Glyphs(sends[0].text))
			if tt.wantMarkup != "" {
				require.Contains(t, sends[0].markup, tt.wantMarkup)
			}
		})
	}
}

// yandexAuth stands in for the Yandex OAuth service of the connect button.
type yandexAuth struct{}

func (yandexAuth) AuthURL(context.Context, string, string) (string, error) {
	return "https://oauth.yandex.ru/authorize?client_id=y", nil
}

// The cloud section by the state of the chosen cloud: with none, a button per cloud
// that can be connected; with one, only that cloud (disconnect, reconnect),
// whether it is connected or lost its access.
func TestSettings_cloudChoice(t *testing.T) {
	yandexOn := []telegram.Option{telegram.WithYandex(yandexAuth{}, "Most Files")}
	tests := []struct {
		name      string
		opts      []telegram.Option
		chosen    docsbot.Provider
		connected bool
		want      []string // in the text or the buttons
		not       []string
	}{
		{"no cloud, yandex off: one button", nil, "", false,
			[]string{telegram.TextCloudOff, `"text":"Подключить Google Диск","callback_data":"d:cna:google"`},
			[]string{"Яндекс", "d:dca", "сменить облако"}},
		{"no cloud, yandex on: two buttons", yandexOn, "", false,
			[]string{`"callback_data":"d:cna:google"}],[{"text":"Подключить Яндекс Диск","callback_data":"d:cna:yandex"`},
			[]string{"d:dca", "oauth.yandex.ru"}},
		{"google connected", yandexOn, docsbot.ProviderGoogle, true,
			[]string{"<b>Google Диск подключён</b>", "Чтобы сменить облако, отключи текущее.", "Отключить Google Диск", "https://auth.example/consent"},
			[]string{"d:cna", "Яндекс"}},
		{"yandex connected", yandexOn, docsbot.ProviderYandex, true,
			[]string{"<b>Яндекс Диск подключён</b>", "Отключить Яндекс Диск"},
			[]string{"d:cna", "Google"}},
		{"google connected, yandex off: no switch hint", nil, docsbot.ProviderGoogle, true,
			[]string{"<b>Google Диск подключён</b>"},
			[]string{"сменить облако"}},
		{"chosen yandex revoked: reconnect it, no other cloud", yandexOn, docsbot.ProviderYandex, false,
			[]string{"<b>Нет доступа к Яндекс Диску</b>", `"text":"` + telegram.BtnReconnect + `","style":"primary","url":"https://auth.example/consent"}],[{"text":"Отключить Яндекс Диск","callback_data":"d:dca"`},
			[]string{"d:cna", "Google", "подключён"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := docsbottest.FakeStorage{IsConnected: tt.connected}
			b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.TwoClouds(cloud, cloud), tt.opts...)
			repo.Chosen = tt.chosen
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, dataCallback("d:st:c"))

			require.Len(t, sent.editMarkups, 1)
			screen := sent.edits[0] + "\n" + sent.editMarkups[0]
			for _, w := range tt.want {
				require.Contains(t, screen, w)
			}
			for _, n := range tt.not {
				require.NotContains(t, screen, n)
			}
		})
	}
}

// The scenario «disconnected A, connected B»: A's documents stay named after A,
// with no sync of their edits and their file kept on deletion; the upload goes to
// B, and only for a document that is nowhere but in Telegram.
func TestSettings_switchCloud(t *testing.T) {
	yandex := docsbottest.FakeStorage{IsConnected: true}
	b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.TwoClouds(docsbottest.FakeStorage{}, yandex),
		telegram.WithYandex(yandexAuth{}, "Most Files"))
	repo.Chosen = docsbot.ProviderYandex
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	inGoogle := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatOther,
		Title: "Договор", TgFileID: "f1", TgFileUniqueID: "u1",
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "g1", BackupProvider: docsbot.ProviderGoogle, SyncStatus: docsbot.SyncOK,
	})
	repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatOther,
		Title: "Чек", TgFileID: "f2", TgFileUniqueID: "u2",
	})

	repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatOther,
		Title: "Полис", TgFileID: "f3", TgFileUniqueID: "u3",
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "app:/Другое/Полис.pdf", BackupProvider: docsbot.ProviderYandex, SyncStatus: docsbot.SyncOK,
	})

	// One list holds documents of both clouds and of none; where a copy is does
	// not concern it, the card tells.
	b.ProcessUpdate(ctx, dataCallback("d:lc:other:1"))
	require.Equal(t, []string{"Полис", "Чек", "Договор", "К категориям"}, telegram.Labels(t, last(sent.editMarkups)))

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(inGoogle.ID)+":s"))
	require.Contains(t, telegram.Glyphs(last(sent.edits)), "☁️ Telegram · Google Диск")

	b.ProcessUpdate(ctx, dataCallback("d:sc:"+string(inGoogle.ID)+":auto"))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Файл остался на Google Диске в прежней папке")

	b.ProcessUpdate(ctx, commandUpdate("list"))
	require.NotContains(t, last(sent.markups), "d:tr", "the catalog does not offer the upload")
	b.ProcessUpdate(ctx, dataCallback("d:tr")) // the button of an older catalog
	require.Contains(t, last(sent.edits), fmt.Sprintf(telegram.TextStatusRunning, telegram.CloudYandexAcc)+"\n\n"+fmt.Sprintf(telegram.TextStatusProgress, 0, 1))

	b.ProcessUpdate(ctx, dataCallback("d:del:"+string(inGoogle.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(inGoogle.ID)))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Файл остался на Google Диске — удали его вручную.")
}

func (yandexAuth) Cancel(context.Context, string, string, string, string) error { return nil }
