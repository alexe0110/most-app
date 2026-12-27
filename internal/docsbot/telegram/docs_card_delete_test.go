package telegram_test

import (
	"fmt"
	"log/slog"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestDeleteYes_returnsToOrigin(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seed := func(title, uid string) docsbot.Document {
		return repo.Seed(docsbot.Document{
			UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
			Category: docsbot.CatPassport, Title: title, TgFileID: uid, TgFileUniqueID: uid,
		})
	}
	first, second := seed("Первый", "u1"), seed("Второй", "u2")
	open := func(id docsbot.DocumentID) {
		b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(id)+":l:"+string(docsbot.CatPassport)+":1"))
	}

	open(first.ID)
	b.ProcessUpdate(ctx, dataCallback("d:del:"+string(first.ID)))
	require.Contains(t, last(sent.edits), "Удалить «Первый»?")
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(first.ID)))
	require.True(t, has(sent.edits, fmt.Sprintf(telegram.TextCategoryTitle, docsbot.CatPassport.Label(), 1)), "category page: %q", sent.edits)

	open(second.ID)
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(second.ID)))
	require.True(t, has(sent.edits, telegram.TextCatalogEmpty), "catalog when empty: %q", sent.edits)
	require.Empty(t, sent.texts, "everything is edited in place")
}

func TestDeleteYes_withoutOriginClearsKeyboard(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
		Category: docsbot.CatPassport, Title: "Паспорт РК", TgFileID: "f", TgFileUniqueID: "u",
	})

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(doc.ID)))

	require.Equal(t, "🗑️ Документ удалён из каталога.", telegram.Glyphs(last(sent.edits)))
	require.JSONEq(t, `{"inline_keyboard":[[{"text":"`+telegram.BtnMyDocs+`","callback_data":"d:lb"}]]}`, last(sent.editMarkups), "no card buttons remain")
}

func TestDeleteYes_fromSearchReturnsToSearch(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	keep := seedPassport(repo, "Паспорт один", "u1")
	gone := seedPassport(repo, "Паспорт два", "u2")
	b.ProcessUpdate(ctx, textUpdate("паспорт"))

	b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:oc:"+string(gone.ID)+":s"))
	b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:dy:"+string(gone.ID)))

	require.Equal(t, found(telegram.TextFoundTitle, 1, telegram.PluralDocumentOne), telegram.Glyphs(last(sent.edits)))
	require.NotContains(t, repo.Docs, gone.ID)
	require.Contains(t, repo.Docs, keep.ID)
}

func TestDeleteYes_fromDeadlinesReturnsToDeadlines(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	keep, gone := seedPassport(repo, "Первый", "u1"), seedPassport(repo, "Второй", "u2")
	expires := serviceToday().AddDate(1, 0, 0).Format("20060102")
	for _, doc := range []docsbot.Document{keep, gone} {
		b.ProcessUpdate(ctx, dataCallback("d:rms:"+string(doc.ID)+":"+expires+":0"))
	}
	b.ProcessUpdate(ctx, dataCallback("d:rmu"))
	page := last(sent.edits)

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(gone.ID)+":u"))
	b.ProcessUpdate(ctx, dataCallback("d:del:"+string(gone.ID)))
	require.Contains(t, last(sent.edits), "Документ исчезнет из каталога. Напоминание отменю.")
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(gone.ID)))

	require.Equal(t, page, last(sent.edits))
	require.Equal(t, []string{"d:oc:" + string(keep.ID) + ":u"}, listed(last(sent.editMarkups)))
}

// A second press of «Да, удалить» finds no document: a toast says so, and what
// the first one left on the message stays.
func TestDeleteYes_twice(t *testing.T) {
	tests := []struct {
		name string
		doc  docsbot.Document
		want string
	}{
		{"nothing in a cloud", docsbot.Document{}, "🗑️ Документ удалён из каталога."},
		{"the cloud file stayed", docsbot.Document{BackupStatus: docsbot.BackupBackedUp, BackupProvider: docsbot.ProviderGoogle, RemoteID: "r1"},
			"Документ удалён. Файл остался на Google Диске — удали его вручную."},
	}
	for _, tt := range tests {
		for name, second := range map[string]func(*models.Update) *models.Update{
			"parallel press": onPicker,
			"late press":     func(u *models.Update) *models.Update { return u },
		} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				b, sent, repo := newBot(t)
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				tt.doc.UserID, tt.doc.Status, tt.doc.Title = docsbottest.TestUserID, docsbot.StatusSaved, "Первый"
				doc, kept := repo.Seed(tt.doc), seedPassport(repo, "Второй", "u2")

				b.ProcessUpdate(ctx, onPicker(dataCallback("d:dy:"+string(doc.ID))))
				b.ProcessUpdate(ctx, second(dataCallback("d:dy:"+string(doc.ID))))

				require.Len(t, sent.edits, 1)
				require.Contains(t, telegram.Glyphs(sent.edits[0]), tt.want)
				require.Equal(t, []string{telegram.ToastDone, telegram.ToastGone}, sent.answers)
				require.Empty(t, sent.texts, "no error message")
				require.Equal(t, map[docsbot.DocumentID]docsbot.Document{kept.ID: kept}, repo.Docs)
			})
		}
	}
}

// An old question about a document that is gone, or is another user's: the toast
// says where the rest is, and «Отмена» still leads out of the message.
func TestDeleteYes_nothingToDelete(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	foreign := repo.Seed(docsbot.Document{UserID: "22222222-2222-2222-2222-222222222222", Status: docsbot.StatusSaved, Title: "Чужой паспорт"})
	for _, id := range []string{"missing", string(foreign.ID)} {
		sent.answers, sent.edits = nil, nil

		b.ProcessUpdate(ctx, onPicker(dataCallback("d:dy:"+id)))

		require.Equal(t, []string{telegram.ToastGone}, sent.answers)
		require.Empty(t, sent.edits)
		require.Equal(t, foreign, repo.Docs[foreign.ID])

		b.ProcessUpdate(ctx, onPicker(dataCallback("d:dn:"+id)))

		require.Equal(t, []string{telegram.TextGone}, sent.edits)
		require.Contains(t, last(sent.editMarkups), telegram.BtnMyDocs)
	}
}

func TestDeleteNo_restoresCardAndStaleIsGone(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Паспорт РК", "u1")

	b.ProcessUpdate(ctx, dataCallback("d:del:"+string(doc.ID)))
	sent.edits = nil
	b.ProcessUpdate(ctx, dataCallback("d:dn:"+string(doc.ID)))
	require.Equal(t, "🪪 <b>Паспорт РК</b>\nПаспорт и ID\n\n☁️ Telegram", telegram.Glyphs(sent.edits[0]))
	require.Equal(t, doc, repo.Docs[doc.ID], "nothing changed")

	b.ProcessUpdate(ctx, dataCallback("d:dn:missing"))
	require.True(t, has(sent.edits, telegram.TextGone), "edits %q", sent.edits)
}

func TestDeleteYes_forgetsTheOriginOfTheMessage(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	gone := seedPassport(repo, "Первый", "u1")
	kept := seedPassport(repo, "Второй", "u2")
	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(gone.ID)+":l:"+string(docsbot.CatPassport)+":1"))
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(gone.ID)))

	// The same message shows another card later (a stale card button pressed on
	// it): it must not inherit the way back of the card that was deleted.
	b.ProcessUpdate(ctx, dataCallback("d:dn:"+string(kept.ID)))

	require.Contains(t, last(sent.editMarkups), "d:snd:"+string(kept.ID), "the card is drawn")
	require.NotContains(t, last(sent.editMarkups), telegram.BtnToList, "no way back to a list the deleted card came from")
}

// What the question promised about the cloud file is what the deletion then does
// (docsbottest.FakeSyncs mirrors the repository). A file that stays is named
// afterwards, too.
func TestDelete_theQuestionMatchesTheOutcome(t *testing.T) {
	const (
		trash   = "Попробую отправить файл в корзину Google Диска. Там он хранится 30\u00a0дней."
		notMine = "Файл на Яндекс Диске я не меняю."
	)
	tests := []struct {
		name      string
		chosen    docsbot.Provider
		connected bool
		provider  docsbot.Provider
		account   docsbot.AccountKey // the copy's account: "" the connection's, "?" unverified
		ask       string
		kept      string // the note after the deletion; empty: back to the card's origin
	}{
		{"in the active cloud", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle, "", trash, ""},
		{"cloud not connected", docsbot.ProviderGoogle, false, docsbot.ProviderGoogle, "",
			"Файл на Google Диске останется: это облако не подключено.", "Файл остался на Google Диске — удали его вручную."},
		{"in another cloud", docsbot.ProviderGoogle, true, docsbot.ProviderYandex, "", notMine, "Файл на Яндекс Диске не менял."},
		{"active Yandex: the job only looks whether the file is there", docsbot.ProviderYandex, true, docsbot.ProviderYandex, "", notMine, ""},
		{"google file after switching to yandex", docsbot.ProviderYandex, true, docsbot.ProviderGoogle, "",
			"Файл на Google Диске останется: это облако не подключено.", "Файл остался на Google Диске — удали его вручную."},
		{"in another account of the active cloud", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle, "account-b",
			"Файл на Google Диске останется: он в другом аккаунте.", "Файл остался на Google Диске в другом аккаунте — удали его вручную."},
		{"unverified copy in the active cloud", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle, "?",
			"Если подтвердится аккаунт копии, попробую отправить файл в корзину Google Диска.", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud := docsbottest.FakeStorage{IsConnected: tt.connected}
			b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.TwoClouds(cloud, cloud))
			repo.Chosen = tt.chosen
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seed := repo.Seed
			if tt.account == "?" {
				seed, tt.account = repo.SeedUnverified, ""
			}
			doc := seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
				Category: docsbot.CatPassport, Title: "Паспорт", TgFileID: "u1", TgFileUniqueID: "u1",
				BackupStatus: docsbot.BackupBackedUp, RemoteID: "r1", BackupProvider: tt.provider, SyncStatus: docsbot.SyncOK,
				BackupAccount: tt.account,
			})

			b.ProcessUpdate(ctx, dataCallback("d:del:"+string(doc.ID)))

			require.Contains(t, last(sent.edits), "<b>Удалить «Паспорт»?</b>")
			require.Contains(t, last(sent.edits), tt.ask)
			require.Contains(t, repo.Docs, doc.ID, "asking deletes nothing")

			b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(doc.ID)))

			require.NotContains(t, repo.Docs, doc.ID)
			if tt.kept == "" {
				require.Contains(t, last(sent.edits), "Документ удалён из каталога.")
				require.NotContains(t, last(sent.edits), "Файл")
				return
			}
			require.Contains(t, last(sent.edits), tt.kept)
		})
	}
}

func TestDeleteYes_linksToYandexAppWhenRemoteCopyNeedsChecking(t *testing.T) {
	cloud := docsbottest.FakeStorage{IsConnected: true}
	b, sent, repo := newBotClouds(t, slog.New(slog.DiscardHandler), docsbottest.TwoClouds(cloud, cloud),
		telegram.WithYandex(yandexAuth{}, "Most Files"))
	repo.Chosen = docsbot.ProviderGoogle
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
		Category: docsbot.CatPassport, Title: "Документ", TgFileID: "f", TgFileUniqueID: "u",
		BackupStatus: docsbot.BackupFailed, BackupReason: docsbot.BackupReasonIndependent,
	})

	b.ProcessUpdate(ctx, dataCallback("d:del:"+string(doc.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(doc.ID)))

	require.NotContains(t, repo.Docs, doc.ID)
	require.Contains(t, sent.edits[len(sent.edits)-1], "Файл на Яндекс Диске не менял")
	require.Contains(t, sent.editMarkups[len(sent.editMarkups)-1], "https://disk.yandex.ru/client/disk/%D0%9F%D1%80%D0%B8%D0%BB%D0%BE%D0%B6%D0%B5%D0%BD%D0%B8%D1%8F/Most%20Files")
}
