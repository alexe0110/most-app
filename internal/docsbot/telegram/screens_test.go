package telegram_test

import (
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// Telegram's refusals of a message because of a custom emoji.
var (
	badEmojiInText   = apiFault(http.StatusBadRequest, "Bad Request: invalid custom emoji identifier specified")
	badEmojiOnButton = apiFault(http.StatusBadRequest, `Bad Request: can't parse inline keyboard button: field "icon_custom_emoji_id" must be a valid Number`)
)

// iconButton is a keyboard with one button under a custom emoji.
func iconButton() *models.InlineKeyboardMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{
		{Text: "Написать", CallbackData: "d:fb:s", IconCustomEmojiID: telegram.IconChatID},
	}}}
}

// Only a definite refusal because of a custom emoji is worth a second call, and
// only one; after any other error the message may be delivered already.
func TestScreens_plainRetry(t *testing.T) {
	const plainText, plainLabel = "🔔 Полис", "💬 Написать"
	tests := []struct {
		name      string
		faults    []string
		noEmoji   bool // the screen carries no custom emoji
		wantTries int
		wantErr   func(error) bool // nil: success
		wantLogs  []string         // levels of what Send and Edit log
	}{
		{name: "accepted", wantTries: 1},
		{name: "bad id in the text", faults: []string{badEmojiInText}, wantTries: 2, wantLogs: []string{"WARN"}},
		{name: "bad id on a button", faults: []string{badEmojiOnButton}, wantTries: 2, wantLogs: []string{"WARN"}},
		{name: "emoji document refused", faults: []string{apiFault(400, "Bad Request: DOCUMENT_INVALID")}, wantTries: 2, wantLogs: []string{"WARN"}},
		{name: "the plain form is refused too", faults: []string{badEmojiInText, badEmojiInText, badEmojiInText}, wantTries: 2,
			wantErr: isBadRequest, wantLogs: []string{"WARN", "ERROR"}},
		{name: "blocked before the plain form", faults: []string{badEmojiInText, apiFault(403, "Forbidden: bot was blocked by the user")}, wantTries: 2,
			wantErr: tg.IsBlocked, wantLogs: []string{"WARN", "INFO"}},
		{name: "no custom emoji to blame", faults: []string{apiFault(400, "Bad Request: DOCUMENT_INVALID")}, noEmoji: true, wantTries: 1,
			wantErr: isBadRequest, wantLogs: []string{"ERROR"}},
		{name: "another bad request", faults: []string{apiFault(400, "Bad Request: can't parse entities: unclosed start tag")}, wantTries: 1,
			wantErr: isBadRequest, wantLogs: []string{"ERROR"}},
		{name: "message gone", faults: []string{apiFault(400, "Bad Request: message to edit not found")}, wantTries: 1,
			wantErr: tg.IsMessageGone, wantLogs: []string{"ERROR"}},
		{name: "blocked", faults: []string{apiFault(403, "Forbidden: invalid custom emoji identifier")}, wantTries: 1,
			wantErr: tg.IsBlocked, wantLogs: []string{"INFO"}},
		{name: "rate limit", faults: []string{apiFault(429, "Too Many Requests: invalid custom emoji identifier")}, wantTries: 1,
			wantErr: isRateLimit, wantLogs: []string{"ERROR"}},
		{name: "server error", faults: []string{apiFault(500, "Internal Server Error: invalid custom emoji identifier")}, wantTries: 1,
			wantErr: isUnknownOutcome, wantLogs: []string{"ERROR"}},
		{name: "answer that is no JSON", faults: []string{"invalid custom emoji identifier"}, wantTries: 1,
			wantErr: isUnknownOutcome, wantLogs: []string{"ERROR"}},
		{name: "connection lost", faults: []string{faultDropped}, wantTries: 1,
			wantErr: isUnknownOutcome, wantLogs: []string{"ERROR"}},
	}
	calls := []struct {
		name string
		try  func(context.Context, telegram.Screens, string, *models.InlineKeyboardMarkup) error
		do   func(context.Context, telegram.Screens, string, *models.InlineKeyboardMarkup)
	}{
		{"send", func(ctx context.Context, s telegram.Screens, text string, kb *models.InlineKeyboardMarkup) error {
			id, err := s.TrySend(ctx, 100, text, kb)
			if err == nil && id != sentMessageID {
				return errors.New("the message id is lost")
			}
			return err
		}, func(ctx context.Context, s telegram.Screens, text string, kb *models.InlineKeyboardMarkup) {
			s.Send(ctx, 100, text, kb)
		}},
		{"edit", func(ctx context.Context, s telegram.Screens, text string, kb *models.InlineKeyboardMarkup) error {
			return s.TryEdit(ctx, 100, 7, text, kb)
		}, func(ctx context.Context, s telegram.Screens, text string, kb *models.InlineKeyboardMarkup) {
			s.Edit(ctx, 100, 7, text, kb)
		}},
	}
	for _, call := range calls {
		for _, tt := range tests {
			t.Run(call.name+"/"+tt.name, func(t *testing.T) {
				b, sent, _ := newBot(t)
				var logs lockedBuffer
				out := telegram.NewScreens(b, slog.New(slog.NewJSONHandler(&logs, nil)), true)
				text, kb := telegram.TagBell+" Полис", iconButton()
				if tt.noEmoji {
					text, kb = "Полис", nil
				}

				sent.script(tt.faults...)
				err := call.try(t.Context(), out, text, kb)

				if tt.wantErr == nil {
					require.NoError(t, err)
				} else {
					require.Error(t, err)
					require.True(t, tt.wantErr(err), err)
				}
				tries := sent.attempts()
				require.Len(t, tries, tt.wantTries)
				require.Equal(t, text, tries[0].Get("text"))
				if tt.wantTries == 2 {
					require.Equal(t, plainText, tries[1].Get("text"))
					require.Equal(t, "HTML", tries[1].Get("parse_mode"))
					require.Contains(t, tries[1].Get("reply_markup"), `"text":"`+plainLabel+`"`)
					require.NotContains(t, tries[1].Get("reply_markup"), "icon_custom_emoji_id")
				}
				require.Equal(t, max(tt.wantTries-1, 0), strings.Count(logs.String(), "\n"), "only the first refusal is logged, the caller owns the error")

				logs = lockedBuffer{}
				sent.script(tt.faults...)
				call.do(t.Context(), out, text, kb)

				require.Len(t, sent.attempts(), 2*tt.wantTries)
				require.Equal(t, len(tt.wantLogs), strings.Count(logs.String(), "\n"), logs.String())
				for _, level := range tt.wantLogs {
					require.Equal(t, 1, strings.Count(logs.String(), `"level":"`+level+`"`), logs.String())
				}
			})
		}
	}
}

func isBadRequest(err error) bool { return errors.Is(err, bot.ErrorBadRequest) }

func isRateLimit(err error) bool {
	var limited *bot.TooManyRequestsError
	return errors.As(err, &limited)
}

func isUnknownOutcome(err error) bool { return !tg.IsRefusal(err) }

func TestScreens_unchangedEditIsSuccess(t *testing.T) {
	b, sent, _ := newBot(t)
	out := telegram.NewScreens(b, slog.New(slog.DiscardHandler), true)
	unchanged := apiFault(http.StatusBadRequest, "Bad Request: message is not modified")
	for _, faults := range [][]string{{unchanged}, {badEmojiInText, unchanged}} {
		before := len(sent.attempts())
		sent.script(faults...)

		require.NoError(t, out.TryEdit(t.Context(), 100, 7, telegram.TagBell))
		require.Len(t, sent.attempts(), before+len(faults))
	}
}

// An edit without a keyboard says nothing about it, and one with a nil keyboard
// removes it, in both forms of the screen.
func TestScreens_keyboardOfAnEdit(t *testing.T) {
	tests := []struct {
		name string
		kb   []*models.InlineKeyboardMarkup
		want string // reply_markup, "" when the request has none
	}{
		{"none given", nil, ""},
		{"nil removes", []*models.InlineKeyboardMarkup{nil}, `{"inline_keyboard":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, customEmoji := range []bool{true, false} {
				b, sent, _ := newBot(t)
				if customEmoji {
					sent.script(badEmojiInText)
				}

				telegram.NewScreens(b, slog.New(slog.DiscardHandler), customEmoji).Edit(t.Context(), 100, 7, telegram.TagBell, tt.kb...)

				require.NotEmpty(t, sent.attempts())
				for _, try := range sent.attempts() {
					require.Equal(t, tt.want != "", try.Has("reply_markup"))
					require.Equal(t, tt.want, try.Get("reply_markup"))
				}
			}
		})
	}
}

func TestSettings_customEmojiOnAndOff(t *testing.T) {
	const icon = `"icon_custom_emoji_id"`
	tests := []struct {
		name string
		opts []telegram.Option
		want string // the feedback button
	}{
		{"on by default", nil, `{"text":"` + telegram.BtnFeedback + `","icon_custom_emoji_id":"` + telegram.IconChatID + `"`},
		{"on", []telegram.Option{telegram.WithCustomEmoji(true)}, `{"text":"` + telegram.BtnFeedback + `","icon_custom_emoji_id":"` + telegram.IconChatID + `"`},
		{"off", []telegram.Option{telegram.WithCustomEmoji(false)}, `{"text":"💬 ` + telegram.BtnFeedback + `","callback_data"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, tt.opts...)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, commandUpdate("settings"))
			b.ProcessUpdate(ctx, dataCallback("d:st"))

			require.Len(t, sent.attempts(), 2, "one call per screen")
			for _, try := range sent.attempts() {
				require.Contains(t, try.Get("reply_markup"), tt.want)
				require.Equal(t, strings.Contains(tt.want, icon), strings.Contains(try.Get("reply_markup"), icon))
			}
		})
	}
}

// A link in a screen brings no preview of its page; other messages are sent as
// before.
func TestScreens_linkPreviewIsOff(t *testing.T) {
	privacy := telegram.WithPrivacyURL("https://most.example/privacy")
	tests := []struct {
		name string
		opts []telegram.Option
		cmd  string
		want string
	}{
		{"help with a link", []telegram.Option{privacy}, "help", `{"is_disabled":true}`},
		{"settings with a link", []telegram.Option{privacy}, "settings", `{"is_disabled":true}`},
		{"no custom emoji", []telegram.Option{privacy, telegram.WithCustomEmoji(false)}, "help", `{"is_disabled":true}`},
		{"no link", nil, "help", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, tt.opts...)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, commandUpdate(tt.cmd))
			b.ProcessUpdate(ctx, dataCallback(map[string]string{"help": "d:h", "settings": "d:st"}[tt.cmd]))

			require.Len(t, sent.attempts(), 2)
			for _, try := range sent.attempts() {
				require.Equal(t, tt.want, try.Get("link_preview_options"))
			}
		})
	}
}

// The second call repeats the message only, never what the user asked for.
func TestScreens_plainRetryDoesNotRepeatTheAction(t *testing.T) {
	type docID = docsbot.DocumentID
	actions := []struct {
		name  string
		doc   docsbot.Document
		press func(docID) string
		log   string // what the handler logs once per performed action, if it does
		toast string // the answer to the press; a repeated upload retry is refused in it
		done  func(*docsbottest.FakeRepo, docID) bool
	}{
		{"inline mode", docsbot.Document{Status: docsbot.StatusSaved}, func(docID) string { return "d:inl:1" }, "inline mode switched", "",
			func(repo *docsbottest.FakeRepo, _ docID) bool { return repo.InlineOn[docsbottest.TestUserID] }},
		{"save", docsbot.Document{Status: docsbot.StatusPending}, func(id docID) string { return "d:cat:" + string(id) + ":auto" }, "document saved", "",
			func(repo *docsbottest.FakeRepo, id docID) bool {
				return repo.Docs[id].Status == docsbot.StatusSaved && repo.Docs[id].Category == docsbot.CatAuto
			}},
		{"delete", docsbot.Document{Status: docsbot.StatusSaved}, func(id docID) string { return "d:dy:" + string(id) }, "document deleted", "Готово",
			func(repo *docsbottest.FakeRepo, id docID) bool {
				_, there := repo.Docs[id]
				return !there && len(repo.Docs) == 1
			}},
		{"upload retry", docsbot.Document{Status: docsbot.StatusSaved, BackupStatus: docsbot.BackupFailed}, func(id docID) string { return "d:rt:" + string(id) }, "", "",
			func(repo *docsbottest.FakeRepo, id docID) bool {
				return repo.Docs[id].BackupStatus == docsbot.BackupPending
			}},
	}
	outcomes := []struct {
		name   string
		faults []string
		tries  int
	}{
		{"accepted", nil, 1},
		{"emoji refused", []string{badEmojiOnButton}, 2},
		{"outcome unknown", []string{faultDropped}, 1},
	}
	for _, tt := range actions {
		for _, outcome := range outcomes {
			t.Run(tt.name+"/"+outcome.name, func(t *testing.T) {
				var logs lockedBuffer
				b, sent, repo := newBotOpts(t, slog.New(slog.NewJSONHandler(&logs, nil)), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
				seedPassport(repo, "Прежний", "u0") // not the first document: no hint follows a save
				tt.doc.UserID, tt.doc.Title, tt.doc.Kind = docsbottest.TestUserID, "Полис", docsbot.KindDocument
				doc := repo.Seed(tt.doc)
				sent.script(outcome.faults...)

				b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), dataCallback(tt.press(doc.ID)))

				require.Len(t, sent.attempts(), outcome.tries)
				require.Equal(t, []string{tt.toast}, sent.answers)
				require.True(t, tt.done(repo, doc.ID))
				if tt.log != "" {
					require.Equal(t, 1, strings.Count(logs.String(), tt.log), logs.String())
				}
			})
		}
	}
}

// hostileTexts are what a title or a query may hold: markup, and our own tag.
var hostileTexts = []string{
	`<b>"Полис" & Ко</b>`,
	`&lt;уже экранировано&gt;`,
	telegram.TagBell,
}

// requireEscapedOnce checks a message that names a user's text: Telegram shows
// it as typed, and no tag of ours comes out of it.
func requireEscapedOnce(t *testing.T, text, parseMode, typed string) {
	t.Helper()
	require.Equal(t, "HTML", parseMode)
	require.Contains(t, text, html.EscapeString(typed))
	require.Contains(t, html.UnescapeString(text), typed)
}

func TestScreens_userTextIsEscapedOnce(t *testing.T) {
	saved := docsbot.Document{Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatPassport}
	inCloud := func(p docsbot.Provider) docsbot.Document {
		doc := saved
		doc.BackupStatus, doc.BackupProvider, doc.RemoteID, doc.SyncStatus = docsbot.BackupBackedUp, p, "F1", docsbot.SyncOK
		return doc
	}
	tests := []struct {
		name       string
		doc        docsbot.Document
		unverified bool
		named      bool   // the text is the name of the copy, not of the document
		press      string // "" searches for the text
		caption    bool   // the text comes as the caption of a new file instead
		want       string // a part of the screen, to know it is the right one
	}{
		{name: "card", doc: saved, press: "d:oc:", want: "Паспорт и ID"},
		{name: "more", doc: saved, press: "d:m:", want: "Сохранён"},
		{name: "copy", doc: inCloud(docsbot.ProviderYandex), named: true, press: "d:cp:", want: "Имя файла"},
		{name: "rename prompt", doc: saved, press: "d:rn:", want: "Сейчас —"},
		{name: "category picker", doc: saved, press: "d:chc:", want: "В какую категорию"},
		{name: "reminder screen", doc: saved, press: "d:rm:", want: "Действует до"},
		{name: "delete, Telegram only", doc: saved, press: "d:del:", want: "Вернуть документ через бота не получится"},
		{name: "delete, in Google Drive", doc: inCloud(docsbot.ProviderGoogle), press: "d:del:", want: "отправить файл в корзину"},
		{name: "delete, unverified account", doc: inCloud(docsbot.ProviderGoogle), unverified: true, press: "d:del:", want: "Если подтвердится аккаунт"},
		{name: "delete, on Yandex Disk", doc: inCloud(docsbot.ProviderYandex), press: "d:del:", want: "Яндекс Диске я не меняю"},
		{name: "nothing found", doc: saved, want: "Ничего не нашёл"},
		{name: "new file", doc: saved, caption: true, want: "Куда сохранить документ?"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, typed := range hostileTexts {
				for _, customEmoji := range []bool{true, false} {
					b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true},
						telegram.WithCustomEmoji(customEmoji))
					ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
					doc := tt.doc
					doc.UserID, doc.Title = docsbottest.TestUserID, typed
					update := textUpdate(typed)
					if tt.press == "" || tt.named {
						doc.Title = "Другой документ"
					}
					if tt.named {
						typed = strings.ReplaceAll(typed, "/", "_") // a slash would end the folder name
						doc.RemoteID = "app:/Работа/" + typed
					}
					if tt.caption {
						update.Message.Text, update.Message.Caption = "", typed
						update.Message.Document = &models.Document{FileID: "f-new", FileUniqueID: "u-new"}
					}
					if tt.unverified {
						doc = repo.SeedUnverified(doc)
					} else {
						doc = repo.Seed(doc)
					}
					if tt.press != "" {
						update = dataCallback(tt.press + string(doc.ID))
					}
					if tt.press == "d:rm:" {
						expires := serviceToday().AddDate(1, 0, 0)
						b.ProcessUpdate(ctx, dataCallback("d:rms:"+string(doc.ID)+":"+expires.Format("20060102")+":0"))
					}

					b.ProcessUpdate(ctx, update)

					tries := sent.attempts()
					try := tries[len(tries)-1]
					require.Contains(t, try.Get("text"), tt.want)
					requireEscapedOnce(t, try.Get("text"), try.Get("parse_mode"), typed)
				}
			}
		})
	}
}

func TestScreens_noticeTextIsEscapedOnce(t *testing.T) {
	yandex := func(reason docsbot.BackupReason) docsbot.Document {
		return docsbot.Document{BackupStatus: docsbot.BackupFailed, BackupReason: reason, BackupProvider: docsbot.ProviderYandex, RemoteID: "app:/Работа/a.pdf"}
	}
	tests := []struct {
		name string
		doc  docsbot.Document
		want string // a part of the notice, to know it is the right one
	}{
		{name: "backed up", doc: docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "F1"}, want: "теперь на Google Диске"},
		{name: "failed", doc: docsbot.Document{BackupStatus: docsbot.BackupFailed}, want: "Не удалось загрузить"},
		{name: "separate Yandex copy", doc: yandex(docsbot.BackupReasonIndependent), want: "Telegram · Яндекс Диск"},
		{name: "unconfirmed Yandex copy", doc: yandex(docsbot.BackupReasonManual), want: "Не удалось проверить загрузку"},
	}
	for _, tt := range tests {
		for _, typed := range hostileTexts {
			t.Run(tt.name+"/"+typed, func(t *testing.T) {
				e := newNotifierEnv(t)
				doc := tt.doc
				doc.UserID, doc.Title = docsbottest.TestUserID, typed
				doc = e.repo.Seed(doc)

				require.NoError(t, e.n.UploadOutcome(t.Context(), docsbottest.TestUserID, doc.ID))

				sends := e.api.callsOf("sendMessage")
				require.Len(t, sends, 1)
				require.Contains(t, sends[0].text, tt.want)
				require.Equal(t, tt.doc.BackupReason == docsbot.BackupReasonManual, strings.Contains(sends[0].markup, `"d:cp:`+string(doc.ID)+`:c"`))
				require.NotContains(t, sends[0].text, "a.pdf", "the copy is named on its own screen")
				requireEscapedOnce(t, sends[0].text, sends[0].parseMode, typed)
			})
		}
	}
}

// What the deployment sets goes into the texts escaped, too.
func TestScreens_configuredTextIsEscapedOnce(t *testing.T) {
	const typed = `A&B "<b>`
	opts := []telegram.Option{
		telegram.WithBotUsername(typed), telegram.WithPrivacyURL(typed), telegram.WithDriveFolder(typed),
		telegram.WithYandex(docsbottest.FakeAuth{}, typed),
	}
	tests := []struct {
		name   string
		update *models.Update
		times  int
	}{
		{"help", commandUpdate("help"), 1},
		{"help about other chats", dataCallback("d:h:chats"), 1},
		{"settings", commandUpdate("settings"), 1},
		{"data section", dataCallback("d:st:d"), 1},
		{"inline section", dataCallback("d:st:i"), 1},
		{"start from the inline mode", textUpdate("/start inline"), 1},
		{"before Google's consent", dataCallback("d:cna:google"), 1},
		{"before Yandex's consent", dataCallback("d:cna:yandex"), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, opts...)
			inlineOn(repo)
			if tt.update.Message != nil {
				tt.update.Message.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Offset: 0, Length: strings.IndexByte(tt.update.Message.Text+" ", ' ')}}
			}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), tt.update)

			tries := sent.attempts()
			require.Len(t, tries, 1)
			requireEscapedOnce(t, tries[0].Get("text"), tries[0].Get("parse_mode"), typed)
			require.Equal(t, tt.times, strings.Count(tries[0].Get("text"), html.EscapeString(typed)))
		})
	}
}
