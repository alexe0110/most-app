package telegram_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// /convert says where the work has moved and opens nothing: the next file is saved.
func TestConvert_answersAndOpensNothing(t *testing.T) {
	for _, tools := range []string{"", "most_tools_dev_bot"} {
		t.Run("configured: "+tools, func(t *testing.T) {
			b, sent, repo := newToolsBot(t, tools)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, commandUpdate("convert"))

			require.Len(t, sent.texts, 1)
			requireMoved(t, tools, sent.texts[0], sent.markups[0])
			if tools == "" {
				require.Empty(t, repo.Events)
			} else {
				require.Equal(t, []docsbot.Event{offered(docsbot.ToolsFromConvert)}, repo.Events)
			}
			b.ProcessUpdate(ctx, pdfUpdate("f1", "u1"))
			b.ProcessUpdate(ctx, albumPhoto("", "p1"))
			require.Len(t, repo.Docs, 2)
			require.Contains(t, last(sent.texts), "Куда сохранить документ?")
		})
	}
	for _, c := range telegram.Commands() {
		require.NotContains(t, []string{"convert", "cancel"}, c.Command, "not in the menu")
	}
}

// /cancel left the converter's dialogue; now it is a command the bot does not know.
func TestCancel_isAnUnknownCommand(t *testing.T) {
	b, sent, _ := newBot(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	b.ProcessUpdate(ctx, commandUpdate("nonsense"))
	b.ProcessUpdate(ctx, commandUpdate("cancel"))

	require.Len(t, sent.texts, 2)
	require.Equal(t, sent.texts[0], sent.texts[1])
	require.NotContains(t, sent.texts[1], "/convert")
}

// The buttons of the old converter stay in chats for good. However often they are
// pressed, no document changes and no file is sent. The two that shared a message
// with working buttons leave them there.
func TestRetiredButtons(t *testing.T) {
	own := []string{
		"conv:pdf", "conv:compress", "conv:pdfops", "conv:done", "conv:cancel", "conv:limit1", "conv:limit2", "conv:limit5", "conv:limitcustom",
		"conv:fmtjpeg", "conv:fmtpng", "conv:p:rotate", "conv:p:merge", "conv:q:%s:pdf", "conv:q:%s:c1", "conv:x", "conv:cl:%s",
		"conv:kc:0123456789abcdef", "conv:ko:0123456789abcdef", "conv:save:0123456789abcdef", "conv:rp:0123456789abcdef",
		"conv:rpy:0123456789abcdef", "conv:rpn:0123456789abcdef", "conv:", "conv:q", "conv:nonsense:\x00",
		"conv::", "conv:album:x", "conv:ALB:x", "conv:DOC:%s", "conv:docs:%s",
	}
	shared := []string{"conv:doc:%s", "conv:i:%s", "conv:doc", "conv:i:missing", "conv:i", "conv:doc:%s:extra:parts"}
	for _, tools := range []string{"", "most_tools_dev_bot"} {
		for _, data := range slices.Concat(own, shared) {
			t.Run(fmt.Sprintf("%q, configured: %s", data, tools), func(t *testing.T) {
				b, sent, repo := newToolsBot(t, tools)
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				saved, pending := seedPassport(repo, "Паспорт", "u1"), seedPending(repo, 1)[0]
				before := maps.Clone(repo.Docs)

				for _, id := range []docsbot.DocumentID{saved.ID, pending, pending} {
					b.ProcessUpdate(ctx, dataCallback(strings.ReplaceAll(data, "%s", string(id))))
				}

				require.Equal(t, before, repo.Docs)
				require.Empty(t, sent.files)
				require.Empty(t, sent.edits)
				require.Zero(t, sent.deletes)
				require.Equal(t, []string{"", "", ""}, sent.answers, "every press is answered once")
				require.Len(t, sent.texts, 3)
				requireMoved(t, tools, sent.texts[0], sent.markups[0])
				if slices.Contains(shared, data) {
					require.Empty(t, sent.markupEdits, "the working buttons stay")
				} else {
					require.Len(t, sent.markupEdits, 3)
				}
				b.ProcessUpdate(ctx, dataCallback("d:cat:"+string(pending)+":work"))
				require.Equal(t, docsbot.CatWork, repo.Docs[pending].Category, "the document can still get a category")
			})
		}
	}
	for data, toast := range map[string]string{
		"conv:compress": buttonGone, "conv:sv:x": "Эта кнопка уже не работает", "conv:alb:x": "Эта кнопка уже не работает",
	} {
		t.Run("a message too old to reach, "+data, func(t *testing.T) {
			b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), inaccessible(dataCallback(data)))
			require.Equal(t, []string{toast}, sent.answers)
			require.Empty(t, sent.texts)
			require.Empty(t, repo.Events)
		})
	}
}

// The buttons that older PDFs of albums have under them saved the PDF or left it alone.
// They say how to save it now, once each, and touch no document.
func TestRetiredButtons_underAPDF(t *testing.T) {
	for _, data := range []string{"conv:sv:0123456789abcdef", "conv:skip:0123456789abcdef", "conv:sv:", "conv:sv", "conv:skip"} {
		t.Run(data, func(t *testing.T) {
			b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
			seedPending(repo, 2)
			before := maps.Clone(repo.Docs)

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), dataCallback(data))

			require.Equal(t, []string{"Эта кнопка уже не работает. Чтобы сохранить файл, перешли его сюда."}, sent.texts)
			require.Equal(t, []string{""}, sent.answers)
			require.Len(t, sent.markupEdits, 1, "the buttons are removed")
			require.Equal(t, before, repo.Docs)
			require.Empty(t, repo.Events, "the other bot is not offered")
		})
	}
}

// /convert with words after it is the same command, and it ends the feedback mode:
// the next file is a document again.
func TestConvert_leavesTheFeedbackMode(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	b.ProcessUpdate(ctx, commandUpdate("feedback"))
	convert := commandUpdate("convert")
	convert.Message.Text += " pdf"

	b.ProcessUpdate(ctx, convert)
	requireMoved(t, "most_tools_dev_bot", last(sent.texts), last(sent.markups))
	b.ProcessUpdate(ctx, pdfUpdate("f1", "u1"))

	require.Len(t, repo.Docs, 1)
	require.Empty(t, sent.copies)
}

// Nothing reaches a user who blocked the bot: no offer is counted and no document
// changes.
func TestRetiredButtons_blocked(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	seedPending(repo, 1)
	before := maps.Clone(repo.Docs)
	sent.forbidden = true

	b.ProcessUpdate(ctx, dataCallback("conv:compress"))
	b.ProcessUpdate(ctx, commandUpdate("convert"))

	require.Empty(t, repo.Events)
	require.Equal(t, before, repo.Docs)
}

// A document that the converter once made or replaced is a document like any other.
func TestConvertedDocument_opensIsSentAndShared(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	doc := repo.Seed(docsbot.Document{
		UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatWork, Kind: docsbot.KindDocument,
		Title: "Договор", TgFileID: "converted", TgFileUniqueID: "converted-unique", MIME: "application/pdf",
		FileSize: 340 << 10, PageCount: 2,
	})
	inlineOn(repo)

	b.ProcessUpdate(ctx, dataCallback("d:oc:"+string(doc.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:m:"+string(doc.ID)))
	b.ProcessUpdate(ctx, dataCallback("d:snd:"+string(doc.ID)))
	b.ProcessUpdate(ctx, inlineUpdate("договор"))

	shown := append(sent.snapshot(&sent.texts), sent.edits...)
	require.True(t, has(shown, "PDF · 2\u00a0стр. · 340\u00a0КБ"), "%q", shown)
	require.Len(t, sent.files, 1)
	require.Len(t, sent.inlines, 1)
	require.Contains(t, sent.inlines[0].Get("results"), "converted")
	require.NotContains(t, strings.Join(append(sent.snapshot(&sent.markups), sent.editMarkups...), "\n"), "conv:")
}
