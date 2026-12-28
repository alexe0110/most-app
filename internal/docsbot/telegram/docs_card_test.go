package telegram_test

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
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

func TestSetCategory_backedUpCard(t *testing.T) {
	tests := []struct {
		name      string
		connected bool
		want      string
	}{
		{"connected: file follows via sync", true, "Обновляю на Google Диске"},
		{"not connected: file stays in the old folder", false, "Файл остался на Google Диске в прежней папке"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: tt.connected, ExistsRes: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther,
				BackupStatus: docsbot.BackupBackedUp, RemoteID: "file-1", Title: "a",
			})

			b.ProcessUpdate(ctx, dataCallback("d:sc:"+string(doc.ID)+":auto"))

			require.Equal(t, docsbot.CatAuto, repo.Docs[doc.ID].Category)
			require.True(t, has(sent.edits, tt.want), "edits %q", sent.edits)
			require.False(t, has(sent.edits, "прежней папке") && tt.connected, "edits %q", sent.edits)
		})
	}
}

// A change of a document whose copy the bot never touches says what is known of
// the copy: a separate one is there, under its old name and folder; one of an
// unclear upload may be there.
func TestEdit_copyOutOfReach(t *testing.T) {
	const (
		stays = "Изменение сохранено в Telegram. Копия на Яндекс Диске осталась с прежним именем и в прежней папке."
		maybe = "Изменение сохранено в Telegram. Если копия есть на Яндекс Диске, измени её вручную."
	)
	tests := []struct {
		name     string
		reason   docsbot.BackupReason
		remoteID string
		want     string
	}{
		{"separate copy", docsbot.BackupReasonIndependent, "app:/Другое/a.pdf", stays},
		{"separate copy without a recorded path", docsbot.BackupReasonIndependent, "", stays},
		{"unclear upload", docsbot.BackupReasonManual, "app:/Другое/a.pdf", maybe},
		{"unclear upload without a recorded path", docsbot.BackupReasonManual, "", maybe},
		{"plain failure", docsbot.BackupReasonQuota, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for edit, act := range map[string]func(ctx context.Context, b *bot.Bot, id string){
				"category": func(ctx context.Context, b *bot.Bot, id string) {
					b.ProcessUpdate(ctx, dataCallback("d:sc:"+id+":auto"))
				},
				"title": func(ctx context.Context, b *bot.Bot, id string) {
					b.ProcessUpdate(ctx, dataCallback("d:rn:"+id))
					b.ProcessUpdate(ctx, textUpdate("Полис"))
				},
			} {
				b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true})
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				d := docsbot.Document{
					UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatOther, Title: "a",
					BackupStatus: docsbot.BackupFailed, BackupReason: tt.reason, RemoteID: tt.remoteID,
				}
				if tt.remoteID != "" {
					d.BackupProvider = docsbot.ProviderYandex
				}
				doc := repo.Seed(d)

				act(ctx, b, string(doc.ID))

				if tt.want == "" {
					require.NotContains(t, last(sent.edits), "Изменение сохранено", edit)
					continue
				}
				require.True(t, strings.HasSuffix(last(sent.edits), "\n\n"+tt.want), "%s: %q", edit, last(sent.edits))
			}
		})
	}
}

func TestOpenCard_backedUpShowsFileButNoFolder(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	repo.Folders = map[docsbot.Category]string{docsbot.CatAuto: "folder-1"}
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatAuto,
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "file-1", Title: "a",
	})

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":s"))

	require.NotEmpty(t, sent.edits)
	require.False(t, has(sent.edits, "прежней папке"), "the note is one-shot")
}

func TestOpenCard_editsMessageWithBack(t *testing.T) {
	tests := []struct {
		name     string
		suffix   string
		wantBack string
	}{
		{"from list", ":l:" + string(docsbot.CatPassport) + ":1", "d:lc:" + string(docsbot.CatPassport) + ":1"},
		{"from search", ":s", "d:sb"},
		{"from a search page", ":s:2", "d:sb:2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
				Category: docsbot.CatPassport, Title: "Паспорт РК", TgFileID: "f", TgFileUniqueID: "u",
			})

			b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+tt.suffix))

			require.Equal(t, "🪪 <b>Паспорт РК</b>\nПаспорт и ID\n\n☁️ Telegram", telegram.Glyphs(last(sent.edits)))
			require.Contains(t, last(sent.editMarkups), telegram.BtnToList)
			require.Contains(t, last(sent.editMarkups), `"`+tt.wantBack+`"`)
			require.Empty(t, sent.texts, "no file or message is sent")
		})
	}
}

func TestOpenCard_unknownDocumentIsGone(t *testing.T) {
	b, sent, _ := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:oc:missing:s"))

	require.True(t, has(sent.edits, telegram.TextGone), "edits %q", sent.edits)
	require.True(t, has(sent.editMarkups, telegram.BtnMyDocs), "markups %q", sent.editMarkups)
}

func TestSetCategory_editsCardInPlace(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
		Category: docsbot.CatPassport, Title: "Паспорт РК", TgFileID: "f", TgFileUniqueID: "u",
	})
	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":l:"+string(docsbot.CatPassport)+":1"))

	b.ProcessUpdate(ctx, dataCallback("d:sc:"+string(doc.ID)+":"+string(docsbot.CatOther)))

	require.Len(t, sent.edits, 2)
	require.Equal(t, "📁 <b>Паспорт РК</b>\nДругое\n\n☁️ Telegram", telegram.Glyphs(last(sent.edits)))
	require.Contains(t, last(sent.editMarkups), "d:lc:"+string(docsbot.CatPassport)+":1", "origin kept")
	require.Empty(t, sent.texts, "no new card is sent")
}

func TestSend_sendsFileWithCaptionAndStaleIsGone(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Паспорт РК", "u1")

	b.ProcessUpdate(ctx, dataCallback("d:snd:"+string(doc.ID)))
	require.Equal(t, []string{"Паспорт РК · " + docsbot.CatPassport.Label()}, sent.files)

	b.ProcessUpdate(ctx, dataCallback("d:snd:missing"))
	require.True(t, has(sent.texts, telegram.TextGone), "texts %q", sent.texts)
}

func TestOpenCard_detectsFileDeletedInDrive(t *testing.T) {
	tests := []struct {
		name      string
		gone      bool
		wantText  string
		wantRetry bool
		wantOpen  bool
	}{
		{"file deleted", true, "Файла нет на Google Диске. Документ остался в Telegram.", true, false},
		{"file there", false, "Telegram · Google Диск", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: !tt.gone})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatPassport,
				Title: "Паспорт РК", TgFileID: "f", TgFileUniqueID: "u",
				BackupStatus: docsbot.BackupBackedUp, RemoteID: "remote", SyncStatus: docsbot.SyncOK,
			})

			b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":s"))

			require.True(t, has(sent.edits, tt.wantText), "edits %q", sent.edits)
			require.Equal(t, tt.wantRetry, has(sent.editMarkups, "d:rt:"+string(doc.ID)), "markups %q", sent.editMarkups)
			require.Equal(t, tt.wantOpen, has(sent.editMarkups, "drive.google.com/file"), "markups %q", sent.editMarkups)
		})
	}
}

// Every card view is HTML (the title is escaped in cardText): sent, opened from a
// list, recategorized, and the rename prompt and hint around it.
func TestCard_isAlwaysSentAsHTML(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatPassport,
		Title: "A & <b>B</b>", TgFileID: "f", TgFileUniqueID: "u",
	})

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":s"))
	require.Contains(t, sent.edits[len(sent.edits)-1], "<b>A &amp; &lt;b&gt;B&lt;/b&gt;</b>")
	b.ProcessUpdate(ctx, dataCallback("d:rn:"+string(doc.ID)))
	b.ProcessUpdate(ctx, textUpdateID(5, " "))
	b.ProcessUpdate(ctx, dataCallback("d:rnc:"+string(doc.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:sc:"+string(doc.ID)+":"+string(docsbot.CatAuto)))
	b.ProcessUpdate(ctx, &models.Update{Message: &models.Message{
		From: &models.User{ID: 100}, Chat: models.Chat{ID: 100, Type: models.ChatTypePrivate},
		Document: &models.Document{FileID: "f", FileUniqueID: "u", FileName: "x.pdf"},
	}}) // the same file again: AlreadySaved card

	require.Len(t, sent.editModes, 5)
	for _, mode := range sent.editModes {
		require.Equal(t, "HTML", mode)
	}
	require.Equal(t, []string{"HTML"}, sent.sendModes, "the already-saved card")
}

func TestChangeCategory_pickerAndBack(t *testing.T) {
	tests := []struct {
		name     string
		cat      docsbot.Category
		suffix   string // origin token the card was opened with
		wantBack string // callback of the card's own «К списку», "" for none
		icon     string // the document's category in the picker
	}{
		{"opened from a list", docsbot.CatPassport, ":l:" + string(docsbot.CatPassport) + ":2", "d:lc:" + string(docsbot.CatPassport) + ":2", "🪪"},
		{"opened from a search", docsbot.CatPassport, ":s", "d:sb", "🪪"},
		{"no origin", docsbot.CatPassport, "", "", "🪪"},
		{"Inbox document is sorted out of it", docsbot.CatInbox, ":l:" + string(docsbot.CatInbox) + ":1", "d:lc:" + string(docsbot.CatInbox) + ":1", "📥"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
				Category: tt.cat, Title: "Паспорт <РК> & Ко", TgFileID: "u1", TgFileUniqueID: "u1",
			})
			id := string(doc.ID)

			b.ProcessUpdate(ctx, dataCallback("d:oc:"+id+tt.suffix))
			card := sent.edits[len(sent.edits)-1]
			b.ProcessUpdate(ctx, dataCallback("d:chc:"+id))

			picker := sent.edits[len(sent.edits)-1]
			require.Equal(t, tt.icon+" <b>Паспорт &lt;РК&gt; &amp; Ко</b>\n\nВ какую категорию перенести?", telegram.Glyphs(picker), "the picker names the document")
			require.Equal(t, "HTML", sent.editModes[len(sent.editModes)-1])
			pickerKB := sent.editMarkups[len(sent.editMarkups)-1]
			for _, cat := range docsbot.AllCategories {
				require.Contains(t, pickerKB, "d:sc:"+id+":"+string(cat))
			}
			require.NotContains(t, pickerKB, ":inbox", "a card is sorted out of Inbox, never into it")
			require.Contains(t, pickerKB, "d:cb:"+id, "a way back")
			require.Contains(t, pickerKB, telegram.BtnToCard)

			b.ProcessUpdate(ctx, dataCallback("d:cb:"+id))

			require.Equal(t, card, sent.edits[len(sent.edits)-1], "the card comes back as it was")
			require.Equal(t, "HTML", sent.editModes[len(sent.editModes)-1])
			cardKB := last(sent.editMarkups)
			require.Equal(t, tt.cat == docsbot.CatInbox, strings.Contains(cardKB, "d:chc:"+id), "sorting out is one press away in Inbox only")
			require.Contains(t, cardKB, "d:m:"+id)
			require.NotContains(t, cardKB, "d:sc:", "the category buttons are gone")
			require.Equal(t, tt.wantBack != "", strings.Contains(cardKB, telegram.BtnToList))
			require.Contains(t, cardKB, tt.wantBack, "the card keeps where it was opened from")
			require.Equal(t, tt.cat, repo.Docs[doc.ID].Category, "going back changes nothing")
			require.Empty(t, sent.texts, "everything is edited in place")
		})
	}
}

func TestChangeCategory_staleButtons(t *testing.T) {
	tests := []struct {
		name string
		data string
		msg  func(*models.Update) *models.Update
		want string // text of the last edit, "" for none
	}{
		{"picker for a deleted document", "d:chc:missing", nil, "Этого документа уже нет."},
		{"back to a deleted document", "d:cb:missing", nil, "Этого документа уже нет."},
		{"back without a document id", "d:cb", nil, ""},
		{"picker without a document id", "d:chc", nil, ""},
		{"back on a message Telegram no longer gives", "d:cb:missing", inaccessible, ""},
		{"picker on a message Telegram no longer gives", "d:chc:missing", inaccessible, ""},
		{"«Ещё» of a deleted document", "d:m:missing", nil, "Этого документа уже нет."},
		{"the copy of a deleted document", "d:cp:missing", nil, "Этого документа уже нет."},
		{"the copy of a deleted document, from the card", "d:cp:missing:c", nil, "Этого документа уже нет."},
		{"copy without a document id", "d:cp", nil, ""},
		{"copy on a message Telegram no longer gives", "d:cp:missing", inaccessible, ""},
		{"«Ещё» without a document id", "d:m", nil, ""},
		{"«Ещё» on a message Telegram no longer gives", "d:m:missing", inaccessible, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, _ := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			u := dataCallback(tt.data)
			if tt.msg != nil {
				u = tt.msg(u)
			}

			b.ProcessUpdate(ctx, u)

			if tt.want == "" {
				require.Empty(t, sent.edits)
				require.Empty(t, sent.texts)
				return
			}
			require.Equal(t, tt.want, sent.edits[len(sent.edits)-1])
			require.Contains(t, sent.editMarkups[len(sent.editMarkups)-1], telegram.BtnMyDocs)
		})
	}
}

func TestChangeCategory_backOnLiveStatusMessageKeepsStatus(t *testing.T) {
	b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	id := seedPending(repo, 1)[0]
	pick(ctx, b, id, 11)
	b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:chc:"+string(id)))

	b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cb:"+string(id)))

	require.Contains(t, sent.edits[len(sent.edits)-1], "Загружаю на Google Диск", "the live upload card is restored, not a plain card")
}

// Whatever button carries another user's document id, the message says that there
// is no such document and nothing of it changes or shows.
func TestCard_anotherUsersDocumentIsGone(t *testing.T) {
	for _, data := range []string{"d:oc:%s:s", "d:m:%s", "d:cp:%s", "d:cp:%s:c", "d:chc:%s", "d:cb:%s", "d:sc:%s:auto", "d:rn:%s", "d:rnc:%s", "d:rm:%s", "d:rmx:%s", "d:del:%s", "d:dn:%s"} {
		t.Run(data, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			foreign := repo.Seed(docsbot.Document{
				UserID: "22222222-2222-2222-2222-222222222222", Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
				Category: docsbot.CatPassport, Title: "Чужой паспорт", TgFileID: "f", TgFileUniqueID: "u",
			})

			b.ProcessUpdate(ctx, dataCallback(fmt.Sprintf(data, foreign.ID)))

			require.Equal(t, telegram.TextGone, sent.edits[len(sent.edits)-1])
			require.NotContains(t, strings.Join(sent.snapshot(&sent.edits), "\n"), "Чужой паспорт")
			require.Contains(t, last(sent.editMarkups), telegram.BtnMyDocs)
			require.Equal(t, foreign, repo.Docs[foreign.ID])
		})
	}
}

// The picker on a card never offers Inbox, so a button for it comes from an
// old or forged message; it must not pull a sorted document back into Inbox.
func TestSetCategory_staleInboxButtonKeepsSortedDocument(t *testing.T) {
	b, _, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
		Category: docsbot.CatPassport, Title: "Паспорт РК", TgFileID: "f", TgFileUniqueID: "u",
	})

	b.ProcessUpdate(ctx, dataCallback("d:sc:"+string(doc.ID)+":"+string(docsbot.CatInbox)))

	require.Equal(t, docsbot.CatPassport, repo.Docs[doc.ID].Category)
}

// Without the custom emoji the card says the same with ordinary ones.
func TestCard_iconsOnAndOff(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(strconv.FormatBool(on), func(t *testing.T) {
			b, sent, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithCustomEmoji(on))
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := seedPassport(repo, "Паспорт", "u1")

			b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)))

			require.Equal(t, "🪪 <b>Паспорт</b>\nПаспорт и ID\n\n☁️ Telegram", telegram.Glyphs(last(sent.edits)))
			require.Equal(t, on, strings.Contains(last(sent.edits), "<tg-emoji"))
			require.Equal(t, on, strings.Contains(last(sent.editMarkups), "icon_custom_emoji_id"))
			require.Contains(t, last(sent.editMarkups), telegram.BtnCardSend)
			require.Contains(t, last(sent.editMarkups), `"style":"primary"`)
		})
	}
}
