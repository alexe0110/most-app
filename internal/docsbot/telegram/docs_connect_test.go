package telegram_test

import (
	"context"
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

func TestConnect_screenBeforeGoogle(t *testing.T) {
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithDriveFolder("Мои Доки"))
	repo.Chosen = ""
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	// Settings: the button explains first, it is not the consent link itself.
	b.ProcessUpdate(ctx, dataCallback("d:st:c"))
	require.Contains(t, sent.editMarkups[0], `"callback_data":"d:cna:google"`)
	require.NotContains(t, sent.editMarkups[0], "auth.example", "the consent link is built after the user asks")

	b.ProcessUpdate(ctx, dataCallback("d:cna:google"))

	intro := sent.texts[len(sent.texts)-1]
	require.Equal(t, fmt.Sprintf(telegram.TextConnectIntro, "Мои Доки"), intro)
	kb := sent.markups[len(sent.markups)-1]
	require.Contains(t, kb, `"text":"Продолжить","url":"https://auth.example/consent"`, "continue is a link button")
	require.NotContains(t, kb, `"callback_data":"d:cna`)
	require.Contains(t, kb, `"callback_data":"d:cnc"`)
	require.Contains(t, kb, telegram.BtnCancel)
	require.Equal(t, 2, strings.Count(kb, `"text"`), "continue and cancel only")
	require.Len(t, sent.edits, 1, "the settings message stays as it is")

	b.ProcessUpdate(ctx, dataCallbackMsg(8, "d:cnc"))

	require.Equal(t, telegram.TextConnectLater, sent.edits[len(sent.edits)-1])
	require.Equal(t, []int{7, 8}, sent.editIDs, "the intro message itself is edited")
	require.Contains(t, sent.editMarkups[len(sent.editMarkups)-1], `"inline_keyboard":[]`)
}

type cancellableAuth struct {
	cancels [][4]string
}

func (*cancellableAuth) AuthURL(context.Context, string, string) (string, error) {
	return "https://auth.example/consent?state=secret-public-state", nil
}

func (a *cancellableAuth) Cancel(_ context.Context, user, bot, provider, id string) error {
	a.cancels = append(a.cancels, [4]string{user, bot, provider, id})
	return nil
}

func TestConnect_cancelIdentifiesOnlyConsentAttempt(t *testing.T) {
	auth := &cancellableAuth{}
	b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithConnectAuth(auth))
	repo.Chosen = ""
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	b.ProcessUpdate(ctx, dataCallback("d:cna:google"))
	id := oauth.CancellationID("secret-public-state")
	data := "d:cnc:google:" + id
	require.LessOrEqual(t, len(data), 64)
	require.Contains(t, sent.markups[len(sent.markups)-1], `"callback_data":"`+data+`"`)
	require.NotContains(t, data, "secret-public-state")
	b.ProcessUpdate(ctx, dataCallbackMsg(8, "d:cnc"))
	require.Empty(t, auth.cancels, "legacy cancel affects only its message")
	b.ProcessUpdate(ctx, dataCallbackMsg(9, data))
	require.Equal(t, [][4]string{{docsbottest.TestUserID, docsbot.BotName, "google", id}}, auth.cancels)
	require.Equal(t, telegram.TextConnectLater, sent.edits[len(sent.edits)-1])
}

func TestConnect_screenBeforeGoogleDefaultFolder(t *testing.T) {
	b, sent, _ := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:cna"))

	require.Contains(t, sent.texts[0], "папке «Most Docs»", "the default folder name is used when none is configured")
}

// googleAuth is the authorizer of the explicit Google connect button; the
// harness default (docsbottest.FakeAuth) stands for the one that follows the
// chosen cloud.
type googleAuth struct{}

func (googleAuth) AuthURL(context.Context, string, string) (string, error) {
	return "https://accounts.google.test/consent", nil
}

// Each cloud's button opens its own screen with its own consent link; an old
// button without a cloud is Google's, and Yandex's does nothing once Yandex is off.
func TestConnect_screenPerCloud(t *testing.T) {
	yandexOn := []telegram.Option{telegram.WithYandex(yandexAuth{}, "Most Files")}
	tests := []struct {
		name     string
		opts     []telegram.Option
		data     string
		want     string // in the consent link; empty: nothing is sent
		wantText string
		notWant  string
	}{
		{"connect authorizer set", []telegram.Option{telegram.WithConnectAuth(googleAuth{})}, "d:cna:google", "accounts.google.test", "папке «Most Docs»", "auth.example"},
		{"falls back to the default authorizer", nil, "d:cna:google", "auth.example", "появится вторая", "accounts.google.test"},
		{"an old button is google's", []telegram.Option{telegram.WithConnectAuth(googleAuth{})}, "d:cna", "accounts.google.test", "Сейчас откроется Google.", "yandex"},
		{"yandex names its app folder", yandexOn, "d:cna:yandex", "oauth.yandex.ru",
			"Сейчас откроется Яндекс. Я попрошу доступ только к своей папке «Приложения/Most Files» — другие файлы на твоём Яндекс Диске я не вижу.", "auth.example"},
		{"yandex turned off", nil, "d:cna:yandex", "", "", ""},
		{"unknown cloud", yandexOn, "d:cna:dropbox", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, tt.opts...)
			repo.Chosen = ""
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, dataCallback(tt.data))

			if tt.want == "" {
				require.Empty(t, sent.snapshot(&sent.texts))
				return
			}
			last := sent.markups[len(sent.markups)-1]
			require.Contains(t, last, tt.want)
			require.NotContains(t, last, tt.notWant)
			require.Contains(t, sent.texts[len(sent.texts)-1], tt.wantText)
			if tt.data == "d:cna:yandex" {
				require.NotContains(t, sent.texts[len(sent.texts)-1], "появится вторая", "Yandex makes the folder itself")
			}
		})
	}
}

func TestConnect_staleCancelOnMessageTelegramNoLongerGives(t *testing.T) {
	b, sent, _ := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, inaccessible(dataCallback("d:cnc")))

	require.Empty(t, sent.edits)
	require.Empty(t, sent.texts)
}

func TestConnect_offerAfterFirstDocumentOpensTheScreen(t *testing.T) {
	tests := []struct {
		name string
		opts []telegram.Option
		want string // the buttons, one per row
	}{
		{"google only", nil, `[[{"text":"Подключить Google Диск","callback_data":"d:cna:google"}]]`},
		{"google and yandex", []telegram.Option{telegram.WithYandex(yandexAuth{}, "Most Files")},
			`[[{"text":"Подключить Google Диск","callback_data":"d:cna:google"}],[{"text":"Подключить Яндекс Диск","callback_data":"d:cna:yandex"}]]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, tt.opts...)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			id := seedPending(repo, 1)[0]

			b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cat:"+string(id)+":"+string(docsbot.CatOther)))

			require.True(t, has(sent.texts, "Куда сохранять копии документов?"), "sent %q", sent.texts)
			last := sent.markups[len(sent.markups)-1]
			require.Contains(t, last, tt.want)
			require.NotContains(t, last, "auth.example")
		})
	}
}

func TestConnect_reconnectStaysADirectLink(t *testing.T) {
	b, sent, _ := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:st:c"))

	require.Contains(t, sent.editMarkups[0], `"url":"https://auth.example/consent"`)
	require.NotContains(t, sent.editMarkups[0], "d:cna")
}

// An old offer keeps its button after a cloud is linked: the press says how the
// connection is instead of explaining a consent that is not needed.
func TestConnect_pressWhenAlreadyConnected(t *testing.T) {
	tests := []struct {
		name    string
		account docsbot.AccountKey
		want    string
	}{
		{"connected", docsbottest.AccountA, "☁️ " + fmt.Sprintf(telegram.TextCloudOn, telegram.CloudGoogleNom)},
		{"account unknown", "", "⚠️ <b>Не удалось проверить аккаунт Google Диска</b>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
			repo.Account = tt.account
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, dataCallback("d:cna"))

			require.Len(t, sent.texts, 1)
			require.Equal(t, tt.want, telegram.Glyphs(sent.texts[0]))
			require.Equal(t, []string{"d:st:c"}, buttonDatas(t, sent.markups[0]), "no consent link")
		})
	}
}

func (googleAuth) Cancel(context.Context, string, string, string, string) error { return nil }
