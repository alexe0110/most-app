package telegram_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// fileRenamePrompt is the prompt to rename a file, which also tells what stays.
func fileRenamePrompt(title string) string {
	return fmt.Sprintf(telegram.TextRenamePrompt, title, docsbot.MaxTitleRunes) + "\n\n" + telegram.TextRenameFileName
}

// A status message card can be renamed. The rename ends in the status rendering, so the
// retry row stays, both after «Отмена» and after a successful rename.
func TestRename_onStatusCardKeepsStatusRendering(t *testing.T) {
	for _, finish := range []string{"cancel", "rename"} {
		t.Run(finish, func(t *testing.T) {
			b, sent, repo := newBotWith(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{IsConnected: true, ExistsRes: true})
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			id := seedPending(repo, 1)[0]
			pick(ctx, b, id, 11) // the picker message 11 becomes the live status card
			d := repo.Docs[id]
			d.BackupStatus = docsbot.BackupFailed
			repo.Docs[id] = d

			b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:rn:"+string(id)))
			require.Equal(t, fileRenamePrompt("file0.pdf"), sent.edits[len(sent.edits)-1])

			if finish == "cancel" {
				b.ProcessUpdate(ctx, dataCallbackMsg(11, "d:rnc:"+string(id)))
			} else {
				b.ProcessUpdate(ctx, textUpdateID(50, "Новое имя"))
				require.Equal(t, "Новое имя.pdf", repo.Docs[id].Title, "the file has no content type")
			}

			require.Equal(t, 11, sent.editIDs[len(sent.editIDs)-1])
			require.Contains(t, sent.edits[len(sent.edits)-1], "⚠️", "the status storage line")
			require.Contains(t, sent.editMarkups[len(sent.editMarkups)-1], "d:rsm:", "the retry-batch row is kept")
		})
	}
}

// The worker redraws the status message while a rename prompt sits on it: the
// armed rename must go, or the next text would silently rename the document.
func TestRename_statusRedrawEndsThePrompt(t *testing.T) {
	rn := telegram.NewRenames()
	b, _, repo := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithRenames(rn))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "u1")

	// newNotifierEnv reroutes the default HTTP transport to its own fake Bot API, so
	// from here on that fake sees the calls of both the bot handlers and the notifier.
	e := newNotifierEnv(t)
	n := telegram.NewNotifier(e.bot, e.notifierDeps(), telegram.WithNotifierRenames(rn))
	_, docs := e.batch(t, docsbot.BackupBackedUp)

	// The prompt is armed on the status message (chat 100, message 70).
	b.ProcessUpdate(ctx, dataCallbackMsg(70, "d:rn:"+string(doc.ID)))
	require.NoError(t, n.UploadOutcome(t.Context(), docsbottest.TestUserID, docs[0].ID))

	b.ProcessUpdate(ctx, textUpdateID(51, "Случайный текст"))

	require.Equal(t, "Старое", repo.Docs[doc.ID].Title, "the text is a search, not a rename")
	require.Empty(t, e.api.callsOf("deleteMessage"), "the message is not eaten")
	var texts []string
	for _, c := range e.api.callsOf("sendMessage") {
		texts = append(texts, c.text)
	}
	require.True(t, has(texts, "Ничего не нашёл"), "answered as a search: %q", texts)
}

// Only a file has a name of its own that the prompt has to tell about.
func TestRename_editsCardInPlace(t *testing.T) {
	tests := []struct {
		kind   docsbot.Kind
		prompt string
	}{
		{docsbot.KindDocument, fileRenamePrompt("Старое")},
		{docsbot.KindPhoto, fmt.Sprintf(telegram.TextRenamePrompt, "Старое", docsbot.MaxTitleRunes)},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := seedPassport(repo, "Старое", "u1")
			doc.Kind = tt.kind
			repo.Docs[doc.ID] = doc
			b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":l:"+string(docsbot.CatPassport)+":1"))

			b.ProcessUpdate(ctx, dataCallback("d:rn:"+string(doc.ID)))

			require.Equal(t, tt.prompt, last(sent.edits), "the card message turns into the prompt")
			require.Equal(t, "d:rnc:"+string(doc.ID), cancelData(t, last(sent.editMarkups)))
			require.Empty(t, sent.texts, "no separate prompt message, no force reply")

			b.ProcessUpdate(ctx, textUpdateID(55, "Новое имя"))

			require.Empty(t, sent.texts, "no new message at all")
			require.Equal(t, "Новое имя", repo.Docs[doc.ID].Title)
			require.Equal(t, []int{55}, sent.deleteIDs, "the user's message is removed")
			require.Equal(t, 7, sent.editIDs[len(sent.editIDs)-1], "the same message is edited")
			require.Contains(t, last(sent.edits), "Новое имя")
			require.NotContains(t, last(sent.edits), telegram.TextRenameFileName, "the prompt has told it")
			require.True(t, has(sent.editMarkups, "d:lc:"+string(docsbot.CatPassport)+":1"), "origin kept: %q", sent.editMarkups)
		})
	}
}

// cancelData extracts the callback data of the only button of a prompt keyboard.
func cancelData(t *testing.T, markup string) string {
	t.Helper()
	var kb models.InlineKeyboardMarkup
	require.NoError(t, json.Unmarshal([]byte(markup), &kb))
	require.Len(t, kb.InlineKeyboard, 1)
	require.Len(t, kb.InlineKeyboard[0], 1)
	require.Equal(t, telegram.BtnCancel, kb.InlineKeyboard[0][0].Text)
	return kb.InlineKeyboard[0][0].CallbackData
}

func TestRename_invalidTitleKeepsWaiting(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		wantHint string
	}{
		{"blank", " \n\u200b ", "Название пустое"},
		{"too long", strings.Repeat("я", docsbot.MaxTitleRunes+1), "слишком длинное"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := seedPassport(repo, "Старое", "u1")
			b.ProcessUpdate(ctx, dataCallback("d:rn:"+string(doc.ID)))

			b.ProcessUpdate(ctx, textUpdateID(55, tt.text))

			require.Contains(t, sent.edits[len(sent.edits)-1], tt.wantHint, "hint in the same message")
			require.NotContains(t, last(sent.edits), telegram.TextRenameFileName, "the prompt has told it")
			require.Equal(t, 7, sent.editIDs[len(sent.editIDs)-1])
			require.Equal(t, "d:rnc:"+string(doc.ID), cancelData(t, sent.editMarkups[len(sent.editMarkups)-1]))
			require.Empty(t, sent.texts)
			require.Equal(t, "Старое", repo.Docs[doc.ID].Title)

			// The state is kept: the next valid name goes through.
			b.ProcessUpdate(ctx, textUpdateID(56, "Хорошее имя"))
			require.Equal(t, "Хорошее имя", repo.Docs[doc.ID].Title)
			require.Equal(t, []int{55, 56}, sent.deleteIDs)
		})
	}
}

func TestRename_cancelRestoresCardAndIsRepeatable(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "u1")
	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)+":s"))
	b.ProcessUpdate(ctx, dataCallback("d:rn:"+string(doc.ID)))

	b.ProcessUpdate(ctx, dataCallback("d:rnc:"+string(doc.ID)))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Старое", "card is back")
	require.True(t, has(sent.editMarkups[len(sent.editMarkups)-1:], "d:sb"), "with its way back")

	// A repeated tap is harmless: it just redraws the card.
	b.ProcessUpdate(ctx, dataCallback("d:rnc:"+string(doc.ID)))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Старое")

	// The state is gone: a text is a search, not a rename.
	b.ProcessUpdate(ctx, textUpdateID(60, "Новое"))
	require.Equal(t, "Старое", repo.Docs[doc.ID].Title)
	require.Empty(t, sent.deleteIDs)
	require.True(t, has(sent.texts, "Ничего не нашёл") || has(sent.texts, "Нашёл"), "texts %q", sent.texts)
}

func TestRename_staleCancelHasNoSideEffects(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "u1")
	other := seedPassport(repo, "Другое", "u2")
	// B is armed on message 8; a stale cancel of message 7 must not drop it.
	b.ProcessUpdate(ctx, dataCallbackMsg(8, "d:rn:"+string(other.ID)))

	b.ProcessUpdate(ctx, dataCallbackMsg(7, "d:rnc:"+string(doc.ID)))

	require.Equal(t, 7, sent.editIDs[len(sent.editIDs)-1])
	require.Contains(t, sent.edits[len(sent.edits)-1], "Старое")
	b.ProcessUpdate(ctx, textUpdateID(61, "Имя для второго"))
	require.Equal(t, "Имя для второго", repo.Docs[other.ID].Title, "the newer prompt is still armed")
	require.Equal(t, "Старое", repo.Docs[doc.ID].Title)
}

func TestRename_otherButtonRestoresPromptCard(t *testing.T) {
	tests := []struct {
		name     string
		callback func(doc docsbot.Document) string
	}{
		{"open another card", func(docsbot.Document) string { return "d:lb" }},
		{"delete ask", func(d docsbot.Document) string { return "d:del:" + string(d.ID) }},
		{"category", func(d docsbot.Document) string { return "d:chc:" + string(d.ID) }},
		{"the copy, from «Ещё»", func(d docsbot.Document) string { return "d:cp:" + string(d.ID) }},
		{"the copy, from the card", func(d docsbot.Document) string { return "d:cp:" + string(d.ID) + ":c" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newBot(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := seedPassport(repo, "Старое", "u1")
			other := seedPassport(repo, "Другое", "u2")
			b.ProcessUpdate(ctx, dataCallbackMsg(7, "d:rn:"+string(doc.ID)))
			sent.edits, sent.editIDs = nil, nil

			b.ProcessUpdate(ctx, dataCallbackMsg(9, tt.callback(other)))

			require.Equal(t, 7, sent.editIDs[0], "the prompt message is returned to its card first")
			require.Contains(t, sent.edits[0], "Старое")
			// And the text is no longer a rename.
			b.ProcessUpdate(ctx, textUpdateID(62, "Не имя"))
			require.Equal(t, "Старое", repo.Docs[doc.ID].Title)
			require.Empty(t, sent.deleteIDs)
		})
	}
}

func TestRename_newPromptRestoresPreviousCard(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	a := seedPassport(repo, "Первое", "u1")
	c := seedPassport(repo, "Второе", "u2")
	b.ProcessUpdate(ctx, dataCallbackMsg(7, "d:rn:"+string(a.ID)))
	sent.edits, sent.editIDs = nil, nil

	b.ProcessUpdate(ctx, dataCallbackMsg(9, "d:rn:"+string(c.ID)))

	require.Equal(t, []int{7, 9}, sent.editIDs)
	require.Contains(t, sent.edits[0], "Первое", "the first message is a card again")
	require.Equal(t, fileRenamePrompt("Второе"), sent.edits[1])
	b.ProcessUpdate(ctx, textUpdateID(63, "Новое для второго"))
	require.Equal(t, "Новое для второго", repo.Docs[c.ID].Title)
	require.Equal(t, "Первое", repo.Docs[a.ID].Title)
}

func TestRename_expiredStateIsASearch(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "u1")

	// No armed rename (restart or TTL): the text goes to search, nothing is renamed or deleted.
	b.ProcessUpdate(ctx, textUpdateID(64, "Новое имя"))

	require.Equal(t, "Старое", repo.Docs[doc.ID].Title)
	require.Empty(t, sent.deleteIDs)
	require.Len(t, sent.texts, 1)

	// A cancel on the stale prompt only restores the card.
	b.ProcessUpdate(ctx, dataCallback("d:rnc:"+string(doc.ID)))
	require.Contains(t, sent.edits[len(sent.edits)-1], "Старое")
	require.Equal(t, "Старое", repo.Docs[doc.ID].Title)
}

func TestRename_deletedDocumentIsGone(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "u1")
	b.ProcessUpdate(ctx, dataCallback("d:rn:"+string(doc.ID)))
	delete(repo.Docs, doc.ID)

	b.ProcessUpdate(ctx, textUpdateID(65, "Новое"))

	require.True(t, has(sent.edits, telegram.TextGone), "edits %q", sent.edits)
	require.False(t, has(sent.texts, "Что-то пошло не так"))
}

func TestRename_buttonOnAnInaccessibleMessageReleasesThePrompt(t *testing.T) {
	b, sent, repo := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := seedPassport(repo, "Старое", "u1")
	b.ProcessUpdate(ctx, dataCallbackMsg(7, "d:rn:"+string(doc.ID)))
	sent.edits, sent.editIDs = nil, nil

	b.ProcessUpdate(ctx, inaccessible(dataCallbackMsg(9, "d:lb")))

	require.Equal(t, []int{7}, sent.editIDs, "the prompt message is a card again; nothing else is drawn")
	require.Contains(t, sent.edits[0], "Старое")
	b.ProcessUpdate(ctx, textUpdateID(66, "Не имя"))
	require.Equal(t, "Старое", repo.Docs[doc.ID].Title, "the text is no longer a rename")
	require.Empty(t, sent.deleteIDs)
}
