package telegram_test

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestCategory_missingDocumentSaysGone(t *testing.T) {
	b, sent, _ := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, dataCallback("d:cat:missing:"+string(docsbot.CatOther)))

	require.Contains(t, sent.edits[len(sent.edits)-1], telegram.TextGone)
}

// A new file is named with what is known of it and is not called saved yet.
func TestReceive_asksWhereToSave(t *testing.T) {
	document := func(d models.Document) models.Message {
		d.FileID, d.FileUniqueID = "f1", "u1"
		return models.Message{Document: &d}
	}
	categories := []string{"📥 Во входящие", "Паспорт и ID", "Справки", "Страховки", "Недвижимость", "Чеки и гарантии", "Авто",
		"Медицина", "Путешествия", "Учёба", "Работа", "Другое"}
	tests := []struct {
		name    string
		msg     models.Message
		want    string // before the question
		actions []string
	}{
		{"a PDF", document(models.Document{FileName: "Полис.pdf", MimeType: "application/pdf", FileSize: 340 << 10}),
			"📄 <b>Полис</b>\nPDF · 340\u00a0КБ", []string{"Действия с PDF", "О файле"}},
		{"an image file with a caption", func() models.Message {
			m := document(models.Document{FileName: "scan.png", MimeType: "image/png", FileSize: 1 << 20})
			m.Caption = "Справка <2>\nдля школы"
			return m
		}(), "📄 <b>Справка &lt;2&gt;</b>\nPNG · 1,0\u00a0МБ", []string{"Сжать или в PDF", "О файле"}},
		{"nothing known but the name", document(models.Document{FileName: "Архив.rar"}), "📄 <b>Архив</b>", nil},
		{"nothing known at all", document(models.Document{}), "📄 <b>Файл</b>", nil},
		{"a photo without a caption", models.Message{Photo: []models.PhotoSize{{FileID: "f1", FileUniqueID: "u1", Width: 1280, Height: 960, FileSize: 100 << 10}}},
			"🖼️ <b>Фото</b>\n1280×960 · 100\u00a0КБ", []string{"Сжать или в PDF", "О файле"}},
		{"a photo with a caption", models.Message{Caption: "Чек", Photo: []models.PhotoSize{{FileID: "f1", FileUniqueID: "u1"}}},
			"🖼️ <b>Чек</b>\nФото", []string{"Сжать или в PDF", "О файле"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			tt.msg.From, tt.msg.Chat = &models.User{ID: 100}, models.Chat{ID: 100, Type: models.ChatTypePrivate}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), &models.Update{Message: &tt.msg})

			require.Len(t, sent.texts, 1)
			require.Equal(t, tt.want+"\n\nКуда сохранить документ?", telegram.Glyphs(sent.texts[0]))
			require.Equal(t, append(slices.Clone(categories), tt.actions...), telegram.Labels(t, sent.markups[0]))
			require.Contains(t, sent.markups[0], ":inbox")
			for _, doc := range repo.Docs {
				require.Equal(t, docsbot.StatusPending, doc.Status)
			}
		})
	}
}

// Whatever is pressed right after the first choice, on the same picker or on
// that of the same file sent twice, the document stays where it is and is
// uploaded once. TestChooseCategory_leftPicker has what such a press shows.
func TestChooseCategory_repeatedChoice(t *testing.T) {
	tests := []struct {
		name  string
		again docsbot.Category
		msgID int
	}{
		{"double tap", docsbot.CatWork, 11},
		{"another category", docsbot.CatAuto, 11},
		{"the picker of the same file sent twice", docsbot.CatAuto, 12},
	}
	for _, tt := range tests {
		for _, connected := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/connected %t", tt.name, connected), func(t *testing.T) {
				b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: connected, ExistsRes: true})
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				id := seedPending(repo, 1)[0]
				b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cat:"+string(id)+":"+string(docsbot.CatWork)))
				first, edits, texts := repo.Docs[id], len(sent.edits), len(sent.texts)

				b.ProcessUpdate(ctx, onPicker(dataCallbackMsg(tt.msgID, "d:cat:"+string(id)+":"+string(tt.again))))

				require.Equal(t, map[docsbot.DocumentID]docsbot.Document{id: first}, repo.Docs)
				require.Equal(t, docsbot.CatWork, first.Category)
				if connected && tt.msgID != 11 {
					edits++ // the live card is on the first picker, so this one is left over
				}
				require.Len(t, sent.edits, edits)
				require.Len(t, sent.texts, texts)
				require.LessOrEqual(t, len(repo.Status.Msgs), 1, "one status message at most")
			})
		}
	}
}

// A picker left over from an earlier choice shows what is saved when pressed. A
// status message is not overwritten, and nothing happens while the first press
// may still be at work on the picker.
func TestChooseCategory_leftPicker(t *testing.T) {
	const pressed, elsewhere, long = 11, 70, time.Hour
	tests := []struct {
		name   string
		backup docsbot.BackupStatus
		saved  time.Duration      // since the first choice
		status docsbot.StatusKind // the document's status message, "" for none
		msgID  int                // where that message is
		gone   bool               // the pressed message has another keyboard since
		shown  bool
	}{
		{name: "saved without a cloud a moment ago", backup: docsbot.BackupNone},
		{name: "saved without a cloud long ago", backup: docsbot.BackupNone, saved: long, shown: true},
		{name: "queued, no status message yet", backup: docsbot.BackupPending},
		{name: "queued long ago, the first press was cut short", backup: docsbot.BackupPending, saved: long, shown: true},
		{name: "becoming the live card", backup: docsbot.BackupPending, status: docsbot.StatusSingle, msgID: pressed},
		{name: "the live card for long", backup: docsbot.BackupPending, saved: long, status: docsbot.StatusSingle, msgID: pressed},
		{name: "the live card is another message", backup: docsbot.BackupPending, status: docsbot.StatusSingle, msgID: elsewhere, shown: true},
		{name: "becoming a batch", backup: docsbot.BackupPending, status: docsbot.StatusBatch, msgID: pressed},
		{name: "a batch for long", backup: docsbot.BackupBackedUp, saved: long, status: docsbot.StatusBatch, msgID: pressed},
		{name: "just joined a batch, the picker is about to go", backup: docsbot.BackupPending, status: docsbot.StatusBatch, msgID: elsewhere},
		{name: "joined a batch long ago", backup: docsbot.BackupBackedUp, saved: long, status: docsbot.StatusBatch, msgID: elsewhere, shown: true},
		{name: "not a picker any more", backup: docsbot.BackupBackedUp, saved: long, status: docsbot.StatusTransfer, msgID: elsewhere, gone: true},
	}
	for _, tt := range tests {
		for action, want := range map[string]struct{ text, button string }{
			"d:cat:": {"Уже есть в твоих документах.\n\n💼 <b>Полис</b>\nРабота\n\n", "📤 " + telegram.BtnCardSend},
			"d:ga:":  {"Уже есть в твоих документах.", telegram.BtnMyDocs},
		} {
			t.Run(tt.name+"/"+action, func(t *testing.T) {
				b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				doc := docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatWork, Title: "Полис", BackupStatus: tt.backup, RemoteID: "f1"}
				if tt.status != "" {
					sm, err := repo.Status.Create(ctx, docsbottest.TestUserID, 100, tt.msgID, tt.status)
					require.NoError(t, err)
					doc.StatusMessageID = sm.ID
				}
				id := repo.Seed(doc).ID
				repo.Updated = map[docsbot.DocumentID]time.Time{id: time.Now().Add(-tt.saved)}
				before, messages := maps.Clone(repo.Docs), len(repo.Status.Msgs)
				press := onPicker(dataCallbackMsg(pressed, action+string(id)+":"+string(docsbot.CatAuto)))
				if tt.gone {
					press.CallbackQuery.Message.Message.ReplyMarkup = nil
				}

				b.ProcessUpdate(ctx, press)

				require.Equal(t, before, repo.Docs, "nothing is moved, uploaded or added")
				require.Len(t, repo.Status.Msgs, messages)
				require.Empty(t, sent.texts)
				if !tt.shown {
					require.Empty(t, sent.edits)
					return
				}
				require.Equal(t, []int{pressed}, sent.editIDs)
				require.True(t, strings.HasPrefix(telegram.Glyphs(sent.edits[0]), want.text), sent.edits[0])
				require.Equal(t, want.button, telegram.Labels(t, sent.editMarkups[0])[0])
			})
		}
	}
}

func TestReceive_duplicateShowsFolderButton(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	repo.Folders = map[docsbot.Category]string{docsbot.CatOther: "fld-1"}
	repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatOther,
		Title: "Паспорт", TgFileID: "f1", TgFileUniqueID: "u1",
	})
	b.ProcessUpdate(ctx, &models.Update{Message: &models.Message{
		From:     &models.User{ID: 100},
		Chat:     models.Chat{ID: 100, Type: models.ChatTypePrivate},
		Document: &models.Document{FileID: "f1", FileUniqueID: "u1", FileName: "Паспорт.pdf"},
	}})

	require.Len(t, sent.texts, 1)
	require.Equal(t, "Уже есть в твоих документах.\n\n📁 <b>Паспорт</b>\nДругое\n\n☁️ Telegram", telegram.Glyphs(sent.texts[0]))
	require.Len(t, repo.Docs, 1, "no second document")
	require.True(t, has(sent.markups, "https://drive.google.com/drive/folders/fld-1"), "markups %q", sent.markups)
}

func TestReceive_duplicateBackedUpLinksFileOnly(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	repo.Folders = map[docsbot.Category]string{docsbot.CatOther: "fld-1"}
	repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument, Category: docsbot.CatOther,
		Title: "Паспорт", TgFileID: "f1", TgFileUniqueID: "u1",
		BackupStatus: docsbot.BackupBackedUp, RemoteID: "drive-1",
	})
	b.ProcessUpdate(ctx, &models.Update{Message: &models.Message{
		From:     &models.User{ID: 100},
		Chat:     models.Chat{ID: 100, Type: models.ChatTypePrivate},
		Document: &models.Document{FileID: "f1", FileUniqueID: "u1", FileName: "Паспорт.pdf"},
	}})

	require.True(t, has(sent.markups, "https://drive.google.com/file/d/drive-1/view"), "markups %q", sent.markups)
	require.False(t, has(sent.markups, "/drive/folders/"), "markups %q", sent.markups)
}

func TestChooseCategory_savesAndShowsCard(t *testing.T) {
	tests := []struct {
		cat        docsbot.Category
		want       string
		wantPicker bool // the card sorts the document out right away
	}{
		{docsbot.CatOther, "📁 <b>Паспорт</b>\nДругое\n\n☁️ Telegram", false},
		{docsbot.CatInbox, "📥 <b>Паспорт</b>\nВходящие\n\n☁️ Telegram", true},
	}
	for _, tt := range tests {
		t.Run(string(tt.cat), func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			doc := repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, Kind: docsbot.KindDocument,
				Title: "Паспорт", TgFileID: "f1", TgFileUniqueID: "u1", BackupStatus: docsbot.BackupNone,
			})
			update := &models.Update{CallbackQuery: &models.CallbackQuery{
				ID:   "cb1",
				From: models.User{ID: 100},
				Data: "d:cat:" + string(doc.ID) + ":" + string(tt.cat),
				Message: models.MaybeInaccessibleMessage{
					Message: &models.Message{ID: 7, Chat: models.Chat{ID: 100, Type: models.ChatTypePrivate}},
				},
			}}
			b.ProcessUpdate(ctx, update)

			require.Len(t, sent.texts, 2, "the first-document hint and the Drive nudge: %q", sent.texts)
			require.Contains(t, sent.texts[0], "Чтобы найти его потом", "the hint comes before the nudge")
			require.Equal(t, tt.want, telegram.Glyphs(last(sent.edits)))
			require.Equal(t, tt.wantPicker, has(sent.editMarkups, telegram.BtnPickCategory), "markups %q", sent.editMarkups)
			require.True(t, has(sent.editMarkups, telegram.BtnCardMore), "markups %q", sent.editMarkups)
			require.Equal(t, docsbot.StatusSaved, repo.Docs[doc.ID].Status)
			require.Equal(t, tt.cat, repo.Docs[doc.ID].Category)
		})
	}
}

func TestReceive_photoPickerOffersConvert(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, &models.Update{Message: &models.Message{
		ID:    1,
		From:  &models.User{ID: 100},
		Chat:  models.Chat{ID: 100, Type: models.ChatTypePrivate},
		Photo: []models.PhotoSize{{FileID: "large", FileUniqueID: "u1", Width: 1280, Height: 960}},
	}})

	require.Len(t, repo.Docs, 1)
	for id := range repo.Docs {
		require.Contains(t, sent.markups[0], "conv:doc:"+string(id))
		require.Contains(t, sent.markups[0], "d:cat:"+string(id)+":passport", "category buttons stay")
	}
}

func TestReceive_pdfPickerOffersActions(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, &models.Update{Message: &models.Message{
		ID:       9,
		From:     &models.User{ID: 100},
		Chat:     models.Chat{ID: 100, Type: models.ChatTypePrivate},
		Document: &models.Document{FileID: "pdf-x", FileUniqueID: "u-pdf-x", MimeType: "application/pdf", FileSize: 100},
	}})

	require.Len(t, repo.Docs, 1)
	require.Contains(t, sent.markups[0], "conv:doc:")
	require.Contains(t, sent.markups[0], "Действия с PDF")
}

// firstDocHints counts the "how to find it" hints among sent messages.
func firstDocHints(c *capture) int {
	n := 0
	for _, text := range c.snapshot(&c.texts) {
		if strings.Contains(text, "Чтобы найти его потом") {
			n++
		}
	}
	return n
}

func TestChooseCategory_firstDocHint(t *testing.T) {
	tests := []struct {
		name      string
		connected bool
		saved     int // documents saved before the pick
		taps      int
		want      int
	}{
		{"first document, drive off", false, 0, 1, 1},
		{"first document, drive on", true, 0, 1, 1},
		{"second document, drive off", false, 1, 1, 0},
		{"second document, drive on", true, 1, 1, 0},
		{"double tap on the first document", false, 0, 2, 1},
		{"double tap on the first document, drive on", true, 0, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: tt.connected, ExistsRes: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for i := range tt.saved {
				seedPassport(repo, fmt.Sprintf("old%d", i), fmt.Sprintf("old%d", i))
			}
			id := seedPending(repo, 1)[0]

			for range tt.taps {
				b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:cat:"+string(id)+":"+string(docsbot.CatPassport)))
			}

			require.Equal(t, tt.want, firstDocHints(sent), "texts %q", sent.texts)
			if tt.want > 0 {
				want := "Сохранил. Чтобы найти его потом, напиши слово из названия — или открой /list."
				require.Contains(t, sent.texts, want)
			}
		})
	}
}

func TestChooseCategory_firstDocHint_secondDocumentAfterTheFirstOne(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	for i, id := range seedPending(repo, 2) {
		b.ProcessUpdate(ctx, dataCallbackMsg(11+i, "d:cat:"+string(id)+":"+string(docsbot.CatPassport)))
		require.Equal(t, 1, firstDocHints(sent), "after document %d", i+1)
	}
}

func TestAlbum_firstDocHint(t *testing.T) {
	tests := []struct {
		name      string
		connected bool
		saved     int
		want      int
	}{
		{"album is the first documents", false, 0, 1},
		{"album is the first documents, drive on", true, 0, 1},
		{"album after an existing document", false, 1, 0},
		{"album after an existing document, drive on", true, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ft, send, sent, repo := albumBot(t, docsbottest.FakeStorage{IsConnected: tt.connected, ExistsRes: true})
			for i := range tt.saved {
				seedPassport(repo, fmt.Sprintf("old%d", i), fmt.Sprintf("old%d", i))
			}
			for _, uid := range []string{"p1", "p2", "p3"} {
				send(albumPhoto("alb", uid))
			}
			ft.Fire()
			var anchor docsbot.DocumentID
			for id, d := range repo.Docs {
				if d.TgFileUniqueID == "p1" {
					anchor = id
				}
			}
			tap := dataCallback("d:ga:" + string(anchor) + ":" + string(docsbot.CatReceipts))

			send(tap)
			send(tap)

			require.Equal(t, tt.want, firstDocHints(sent), "one hint per album, none for a repeated tap: %q", sent.texts)
		})
	}
}
