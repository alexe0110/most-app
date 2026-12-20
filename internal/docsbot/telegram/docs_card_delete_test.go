package telegram_test

import (
	"fmt"
	"log/slog"
	"testing"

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
	require.True(t, has(sent.edits, "Удалить «Первый»?"), "edits %q", sent.edits)
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(first.ID)))
	require.True(t, has(sent.edits, fmt.Sprintf(telegram.TextCategoryTitle, docsbot.CatPassport.Label(), 1, telegram.PluralDocumentOne)), "category page: %q", sent.edits)

	open(second.ID)
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(second.ID)))
	require.True(t, has(sent.edits, "Пока пусто"), "catalog when empty: %q", sent.edits)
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

	require.True(t, has(sent.edits, "Документ удалён"), "edits %q", sent.edits)
	last := sent.editMarkups[len(sent.editMarkups)-1]
	require.NotEmpty(t, last, "reply_markup must be sent to clear the old keyboard")
	require.Contains(t, last, telegram.BtnMyDocs)
	require.Contains(t, last, `"d:lb"`)
	for _, cbData := range []string{"d:snd", "d:rn", "d:sc", "d:del", "d:oc"} {
		require.NotContains(t, last, cbData, "no card buttons remain")
	}
}

func TestDeleteYes_fromSearchReturnsToSearch(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	keep := seedPassport(repo, "Паспорт один", "u1")
	gone := seedPassport(repo, "Паспорт два", "u2")
	b.ProcessUpdate(ctx, textUpdate("паспорт"))

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(gone.ID)+":s"))
	b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(gone.ID)))

	require.Equal(t, fmt.Sprintf(telegram.TextFoundTitle, 1, telegram.PluralDocumentOne), sent.edits[len(sent.edits)-1])
	require.NotContains(t, repo.Docs, gone.ID)
	require.Contains(t, repo.Docs, keep.ID)
}

func TestDeleteNo_restoresCardAndStaleIsGone(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Паспорт РК", "u1")

	b.ProcessUpdate(ctx, dataCallback("d:dn:"+string(doc.ID)))
	require.Contains(t, sent.edits[0], "🗂 ")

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

	last := sent.editMarkups[len(sent.editMarkups)-1]
	require.Contains(t, last, "d:snd:"+string(kept.ID), "the card is drawn")
	require.NotContains(t, last, telegram.BtnBack, "no way back to a list the deleted card came from")
}

// The confirmation warns that the remote file goes to the trash only when it will:
// the document is in the active cloud and its account (or the copy is
// unverified: the trash job proves its owner first); the 30 days are promised
// only where the trash keeps files that long. A file left in a cloud is named
// after the deletion.
func TestDeleteAsk_warnsAboutTheTrashOnlyForTheActiveCloud(t *testing.T) {
	tests := []struct {
		name      string
		chosen    docsbot.Provider
		connected bool
		provider  docsbot.Provider
		wantTrash bool
		want30    bool
		wantKept  string             // the note after the deletion; empty: back to the card's origin
		account   docsbot.AccountKey // the copy's account: "" the connection's, "?" unverified
	}{
		{"in the active cloud", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle, true, true, "", ""},
		{"cloud not connected", docsbot.ProviderGoogle, false, docsbot.ProviderGoogle, false, false, "Файл остался на Google Диске", ""},
		{"in another cloud", docsbot.ProviderGoogle, true, docsbot.ProviderYandex, false, false, "Файл на Яндекс Диске не менял", ""},
		{"active Yandex promises no remote change", docsbot.ProviderYandex, true, docsbot.ProviderYandex, false, false, "", ""},
		{"google file after switching to yandex", docsbot.ProviderYandex, true, docsbot.ProviderGoogle, false, false, "Файл остался на Google Диске", ""},
		{"in another account of the active cloud", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle, false, false,
			"Файл остался на Google Диске в другом аккаунте", "account-b"},
		{"unverified copy in the active cloud", docsbot.ProviderGoogle, true, docsbot.ProviderGoogle, true, true, "", "?"},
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

			require.True(t, has(sent.edits, "Удалить «Паспорт»"), "edits %q", sent.edits)
			require.Equal(t, tt.wantTrash, has(sent.edits, "попадёт в корзину"), "edits %q", sent.edits)
			require.Equal(t, tt.want30, has(sent.edits, "30 дней"), "edits %q", sent.edits)

			b.ProcessUpdate(ctx, dataCallback("d:dy:"+string(doc.ID)))

			require.Equal(t, tt.wantKept != "", has(sent.edits, "удали его вручную") || has(sent.edits, "Файл на Яндекс Диске не менял"), "edits %q", sent.edits)
			if tt.wantKept != "" {
				require.True(t, has(sent.edits, tt.wantKept), "edits %q", sent.edits)
			}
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
