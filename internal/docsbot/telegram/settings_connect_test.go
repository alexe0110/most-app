package telegram_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

type failingSettings struct{}

func (failingSettings) Settings(context.Context, docsbot.UserID) (docsbot.SettingsView, error) {
	return docsbot.SettingsView{}, errors.New("boom")
}

// After OAuth the /settings message the user came from becomes the connected
// screen; a message the bot does not remember (restart, expired) is left alone.
func TestNotifyConnected_settingsMessage(t *testing.T) {
	tests := []struct {
		name     string
		openFrom bool // the user opened /settings before connecting
		wantEdit bool
	}{
		{"known settings message is edited", true, true},
		{"unknown settings message is skipped silently", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := telegram.NewSettingsMessages()
			if tt.openFrom {
				b, _, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithSettingsMessages(msgs))
				b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), commandUpdate("settings"))
			}
			e := newNotifierEnv(t)
			var logs lockedBuffer
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.NewJSONHandler(&logs, nil)),
				telegram.WithConnectSettings(msgs, e.svc, docsbottest.FakeAuth{}))

			require.NoError(t, notify(t.Context(), docsbottest.TestUserID, "google"))
			require.Regexp(t, `"msg":"storage connected"[^\n]*"provider":"google"`, logs.String(), "the connected cloud is named")

			sends := e.api.callsOf("sendMessage")
			require.Len(t, sends, 1)
			require.Equal(t, "Google Диск подключён ✅", sends[0].text)
			edits := e.api.callsOf("editMessageText")
			if !tt.wantEdit {
				require.Empty(t, edits)
				return
			}
			require.Len(t, edits, 1)
			require.Equal(t, "777", edits[0].messageID)
			require.Contains(t, edits[0].text, fmt.Sprintf(telegram.TextSettingsOn, telegram.CloudGoogleNom))
			require.Contains(t, edits[0].markup, fmt.Sprintf(telegram.BtnDisconnect, telegram.CloudGoogleNom))
		})
	}
}

func TestNotifyConnected_settingsFailuresDoNotFailTheCallback(t *testing.T) {
	remember := func(t *testing.T) *telegram.SettingsMessages {
		msgs := telegram.NewSettingsMessages()
		b, _, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithSettingsMessages(msgs))
		b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), commandUpdate("settings"))
		return msgs
	}

	t.Run("edit fails", func(t *testing.T) {
		msgs := remember(t)
		e := newNotifierEnv(t)
		e.api.editErr = "Bad Request: message to edit not found"
		notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler),
			telegram.WithConnectSettings(msgs, e.svc, docsbottest.FakeAuth{}))

		require.NoError(t, notify(t.Context(), docsbottest.TestUserID, "google"))
		require.Len(t, e.api.callsOf("editMessageText"), 1)
	})

	t.Run("settings cannot be loaded", func(t *testing.T) {
		msgs := remember(t)
		e := newNotifierEnv(t)
		notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler),
			telegram.WithConnectSettings(msgs, failingSettings{}, docsbottest.FakeAuth{}))

		require.NoError(t, notify(t.Context(), docsbottest.TestUserID, "google"))
		require.Empty(t, e.api.callsOf("editMessageText"))
	})
}

func TestNotifyConnected_transferOfferAgreesWithTheCount(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{0, ""},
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
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler))

			require.NoError(t, notify(t.Context(), docsbottest.TestUserID, "google"))

			sends := e.api.callsOf("sendMessage")
			if tt.want == "" {
				require.Len(t, sends, 1, "only the connected note when everything is already in Drive")
				return
			}
			require.Len(t, sends, 2)
			require.Equal(t, tt.want, sends[1].text)
			require.Contains(t, sends[1].markup, "d:try")
			require.Contains(t, sends[1].markup, "d:trn")
		})
	}
}

// clearedChoice is the service after the user disconnected the chosen cloud
// between the refusal and its message: there is no cloud to name.
type clearedChoice struct{ *docsbot.Service }

func (clearedChoice) ChosenStorage(context.Context, docsbot.UserID) (docsbot.Provider, error) {
	return "", nil
}

// failingAuth is a consent-page builder that is down.
type failingAuth struct{}

func (failingAuth) AuthURL(context.Context, string, string) (string, error) {
	return "", errors.New("auth down")
}

// A second cloud connected while Google is chosen is refused in the domain; the
// user is told why and what to do: disconnect Google in /settings while it
// works, or reconnect or disconnect it right here when it lost its access.
func TestNotifyConnected_busyCloud(t *testing.T) {
	const disconnect = `"text":"🔌 Отключить Google Диск","callback_data":"d:dca"`
	// Disconnect first, reconnect in the row below.
	const disconnectThenReconnect = disconnect + `}],[{"text":"☁️ Переподключить облако","url":"https://auth.example/consent"`
	tests := []struct {
		name       string
		google     docsbottest.FakeStorage
		auth       telegram.Authorizer
		cleared    bool
		chosen     docsbot.Provider // the refused cloud is the other one; Google when empty
		blocked    bool
		wantText   string // "" for no message
		wantMarkup []string
		noMarkup   []string
	}{
		{"google works", docsbottest.FakeStorage{IsConnected: true}, docsbottest.FakeAuth{}, false, "", false,
			"Не подключил Яндекс Диск: копии уже сохраняются на Google Диске. " +
				"Одновременно работает только одно облако — сначала отключи Google Диск в /settings.",
			nil, []string{"d:dca", "url"}},
		{"google lost its access", docsbottest.FakeStorage{}, docsbottest.FakeAuth{}, false, "", false,
			"Не подключил Яндекс Диск: выбран Google Диск, а доступ к нему я потерял. " +
				"Подключи его заново или отключи — тогда можно будет подключить Яндекс Диск.",
			[]string{disconnectThenReconnect}, nil},
		{"no consent link: disconnect only", docsbottest.FakeStorage{}, nil, false, "", false,
			"Не подключил Яндекс Диск: выбран Google Диск, а доступ к нему я потерял. " +
				"Отключи его — тогда можно будет подключить Яндекс Диск.",
			[]string{disconnect}, []string{"url"}},
		{"choice cleared in between: only logged", docsbottest.FakeStorage{}, docsbottest.FakeAuth{}, true, "", false, "", nil, nil},
		{"consent link fails: disconnect only", docsbottest.FakeStorage{}, failingAuth{}, false, "", false,
			"Не подключил Яндекс Диск: выбран Google Диск, а доступ к нему я потерял. " +
				"Отключи его — тогда можно будет подключить Яндекс Диск.",
			[]string{disconnect}, []string{"url"}},
		{"user blocked the bot: no error", docsbottest.FakeStorage{}, docsbottest.FakeAuth{}, false, "", true, "", nil, nil},
		{"yandex chosen, google refused", docsbottest.FakeStorage{}, docsbottest.FakeAuth{}, false, docsbot.ProviderYandex, false,
			"Не подключил Google Диск: выбран Яндекс Диск, а доступ к нему я потерял. " +
				"Подключи его заново или отключи — тогда можно будет подключить Google Диск.",
			[]string{`"text":"🔌 Отключить Яндекс Диск","callback_data":"d:dca"`}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newNotifierEnvGoogle(t, tt.google)
			if tt.chosen != "" {
				e.repo.Chosen = tt.chosen
			}
			e.api.blocked = tt.blocked
			var opts []telegram.ConnectOption
			if tt.auth != nil {
				opts = append(opts, telegram.WithConnectSettings(telegram.NewSettingsMessages(), e.svc, tt.auth))
			}
			notify := telegram.NotifyConnected(e.bot, chatLookup{}, e.svc, slog.New(slog.DiscardHandler), opts...)
			refused := docsbot.ProviderYandex
			if tt.chosen == docsbot.ProviderYandex {
				refused = docsbot.ProviderGoogle
			}
			if tt.cleared {
				notify = telegram.NotifyConnected(e.bot, chatLookup{}, clearedChoice{e.svc}, slog.New(slog.DiscardHandler), opts...)
			}

			require.NoError(t, notify(t.Context(), docsbottest.TestUserID, string(refused)))

			require.Empty(t, e.api.callsOf("editMessageText"))
			sends := e.api.callsOf("sendMessage")
			if tt.blocked {
				require.Len(t, sends, 1, "the send was tried")
				return
			}
			if tt.wantText == "" {
				require.Empty(t, sends)
				return
			}
			require.Len(t, sends, 1)
			require.Equal(t, tt.wantText, sends[0].text)
			for _, m := range tt.wantMarkup {
				require.Contains(t, sends[0].markup, m)
			}
			for _, m := range tt.noMarkup {
				require.NotContains(t, sends[0].markup, m)
			}
		})
	}
}

// yandexAuth stands in for the Yandex OAuth service of the connect button.
type yandexAuth struct{}

func (yandexAuth) AuthURL(context.Context, string, string) (string, error) {
	return "https://oauth.yandex.ru/authorize?client_id=y", nil
}

// /settings by the state of the chosen cloud: with none, a button per cloud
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
			[]string{"Облако: не подключено", `"text":"☁️ Подключить Google Диск","callback_data":"d:cna:google"`},
			[]string{"Яндекс", "d:dca", "другое облако"}},
		{"no cloud, yandex on: two buttons", yandexOn, "", false,
			[]string{`"callback_data":"d:cna:google"}],[{"text":"☁️ Подключить Яндекс Диск","callback_data":"d:cna:yandex"`},
			[]string{"d:dca", "oauth.yandex.ru"}},
		{"google connected", yandexOn, docsbot.ProviderGoogle, true,
			[]string{"Google Диск: подключён ✅", "Чтобы перейти на другое облако, отключи текущее.", "🔌 Отключить Google Диск"},
			[]string{"d:cna", "Яндекс"}},
		{"yandex connected", yandexOn, docsbot.ProviderYandex, true,
			[]string{"Яндекс Диск: подключён ✅", "🔌 Отключить Яндекс Диск"},
			[]string{"d:cna", "Google"}},
		{"google connected, yandex off: no switch hint", nil, docsbot.ProviderGoogle, true,
			[]string{"Google Диск: подключён ✅"},
			[]string{"другое облако"}},
		{"chosen yandex revoked: reconnect it, no other cloud", yandexOn, docsbot.ProviderYandex, false,
			[]string{"Яндекс Диск: нет доступа ⚠️", `"text":"🔌 Отключить Яндекс Диск","callback_data":"d:dca"}],[{"text":"` + telegram.BtnReconnect + `","url":"https://auth.example/consent"`},
			[]string{"d:cna", "Google", "подключён"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := docsbottest.FakeStorage{IsConnected: tt.connected}
			b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.TwoClouds(cloud, cloud), tt.opts...)
			repo.Chosen = tt.chosen
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, commandUpdate("settings"))

			require.Len(t, sent.markups, 1)
			screen := sent.texts[0] + "\n" + sent.markups[0]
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
// with no sync of their edits and their file kept on deletion; a document only
// in Telegram is offered for upload to B.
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

	// One list holds documents of both clouds: ☁️ in the active one, ⛅ in the
	// other, the rest 📥.
	b.ProcessUpdate(ctx, dataCallback("d:lc:other:1"))
	list := sent.editMarkups[len(sent.editMarkups)-1]
	require.Contains(t, list, "⛅ 📄 Договор")
	require.Contains(t, list, "☁️ 📄 Полис")
	require.Contains(t, list, "📥 📄 Чек")

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(inGoogle.ID)+":s"))
	require.Contains(t, sent.edits[len(sent.edits)-1], "☁️ Google Диск · копия в Telegram")

	b.ProcessUpdate(ctx, dataCallback("d:sc:"+string(inGoogle.ID)+":auto"))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Файл остался на Google Диске в прежней папке")

	b.ProcessUpdate(ctx, commandUpdate("list"))
	require.True(t, has(sent.markups, "☁️ Загрузить в облако"), "markups %q", sent.markups)
	require.True(t, has(sent.texts, "📥 1 документ ещё не на Яндекс Диске"), "sent %q", sent.texts)

	b.ProcessUpdate(ctx, dataCallback("d:del:"+string(inGoogle.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(inGoogle.ID)))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Файл остался на Google Диске — удали его вручную.")
}
