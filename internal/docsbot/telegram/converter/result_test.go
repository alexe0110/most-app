package converter_test

import (
	"fmt"
	"log/slog"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// resultToken finds the token of the save button under a PDF.
var resultToken = regexp.MustCompile(`conv:sv:([0-9a-f]+)`)

// madePDF makes a PDF of a two-photo album and returns the token of its buttons.
func madePDF(t *testing.T) (*convHarness, string) {
	t.Helper()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	h.bot.ProcessUpdate(ctx, onOffer(albumToken.FindString(h.albumMarkup())))
	require.Len(t, h.docs, 1)
	require.Empty(t, h.repo.Docs)
	require.Contains(t, h.docMarkups[0], converter.BtnSavePDF)
	require.Contains(t, h.docMarkups[0], converter.BtnSkipResult)
	token := resultToken.FindStringSubmatch(h.docMarkups[0])
	require.NotNil(t, token, "%q", h.docMarkups[0])
	return h, token[1]
}

// The saved PDF is a new document that gets its category the usual way, «Во
// входящие» included; a double tap saves it once.
func TestSave_asksForACategory(t *testing.T) {
	t.Parallel()
	for _, category := range []docsbot.Category{docsbot.CatInbox, docsbot.CatWork} {
		t.Run(string(category), func(t *testing.T) {
			t.Parallel()
			h, token := madePDF(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token, 7))
			require.Contains(t, h.lastText(), "Куда сохранить документ?")
			h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token, 7))
			require.Equal(t, converter.TextResultOld, h.lastText())

			require.Len(t, h.repo.Docs, 1)
			require.Equal(t, 2, h.edits, "the buttons are removed")
			for id, doc := range h.repo.Docs {
				require.Equal(t, docsbot.StatusPending, doc.Status)
				require.Equal(t, []any{"res-0", "res-uniq-0", 2, "application/pdf"}, []any{doc.TgFileID, doc.TgFileUniqueID, doc.PageCount, doc.MIME})
				require.Regexp(t, `^Скан \d{2}\.\d{2}\.\d{4}$`, doc.Title)

				choice := "d:cat:" + string(id) + ":" + string(category)
				require.Contains(t, h.allMarkups(), choice)
				h.bot.ProcessUpdate(ctx, callbackOn(choice, 101))
				require.Equal(t, docsbot.StatusSaved, h.repo.Docs[id].Status)
				require.Equal(t, category, h.repo.Docs[id].Category)
			}
		})
	}
}

func TestSave_refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(h *convHarness)
		says  string
	}{
		{"the limit of files without a category", func(h *convHarness) {
			for i := range 20 {
				h.repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusPending, TgFileUniqueID: fmt.Sprintf("p%d", i)})
			}
		}, "Этот файл я не сохранил: сначала выбери категорию"},
		{"the quota of documents", func(h *convHarness) {
			for i := range docsbot.MaxDocumentsPerUser {
				h.repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, TgFileUniqueID: fmt.Sprintf("q%d", i)})
			}
		}, "это максимум"},
		{"too many files within a minute", func(h *convHarness) {
			for i := range 30 {
				h.repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, TgFileUniqueID: fmt.Sprintf("r%d", i), CreatedAt: time.Now()})
			}
		}, "слишком много сразу"},
		{"the account is deleted", func(h *convHarness) {
			h.repo.GoneUsers = map[docsbot.UserID]bool{docsbottest.TestUserID: true}
		}, "Что-то пошло не так"},
		{"already a document", func(h *convHarness) {
			h.repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatWork, TgFileUniqueID: "res-uniq-0"})
		}, "Уже есть в твоих документах."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, token := madePDF(t)
			tt.setup(h)
			before := len(h.repo.Docs)

			h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), callbackOn("conv:sv:"+token, 7))

			require.Contains(t, h.lastText(), tt.says)
			require.Len(t, h.repo.Docs, before)
		})
	}
}

// The database failed: the buttons stay, and the next tap saves the PDF, once. A
// second tap during the failed one does not take the buttons away.
func TestSave_retryAfterAFailure(t *testing.T) {
	t.Parallel()
	h, token := madePDF(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	h.repo.GoneUsers = map[docsbot.UserID]bool{docsbottest.TestUserID: true}

	h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token, 7))

	require.Contains(t, h.lastText(), "Попробуй ещё раз")
	require.Empty(t, h.repo.Docs)
	require.Contains(t, h.keyboards[len(h.keyboards)-1], "conv:sv:"+token)

	h.repo.GoneUsers = nil
	h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token, 7))
	require.Contains(t, h.lastText(), "Куда сохранить документ?")
	require.NotContains(t, h.keyboards[len(h.keyboards)-1], "conv:sv:", "the buttons are removed")
	h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token, 7))
	require.Equal(t, converter.TextResultOld, h.lastText())
	require.Len(t, h.repo.Docs, 1)
}

// A press of another Telegram user neither saves the PDF nor drops the choice of its
// owner.
func TestSave_anotherUsersPress(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"sv", "skip"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			h, token := madePDF(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			stranger := callbackOn("conv:"+action+":"+token, 7)
			stranger.CallbackQuery.From.ID = testUser + 1

			h.bot.ProcessUpdate(ctx, stranger)

			require.Equal(t, converter.TextResultOld, h.lastText())
			require.Empty(t, h.repo.Docs)
			h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token, 7))
			require.Len(t, h.repo.Docs, 1)
		})
	}
}

// «Ничего не делать» leaves the file in the chat and only there.
func TestSkip(t *testing.T) {
	t.Parallel()
	h, token := madePDF(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	sent := len(h.events)

	h.bot.ProcessUpdate(ctx, callbackOn("conv:skip:"+token, 7))

	require.Len(t, h.events, sent, "nothing is said and the file is not deleted")
	require.Equal(t, 1, h.edits, "the buttons are removed")
	h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token, 7))
	require.Equal(t, converter.TextResultOld, h.lastText())
	require.Empty(t, h.repo.Docs)
}

// A result over the input limit can't be read back to count its pages; the count
// the operation knows still makes the caption and is kept for saving.
func TestSendPDF_pagesOfAResultOverTheInputLimit(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	c := converter.New(converter.Deps{Log: slog.New(slog.DiscardHandler)})
	made := fileop.Result{Data: make([]byte, convert.MaxInputBytes+1), Pages: 2}

	require.NoError(t, c.SendPDF(t.Context(), h.bot, testUser, made))

	require.Len(t, h.docs, 1)
	require.Equal(t, "Готово: 2 страницы.", h.docs[0].caption)
	token := resultToken.FindStringSubmatch(h.docMarkups[0])
	require.NotNil(t, token, "%q", h.docMarkups[0])
	kept, ok := c.KeptResult(token[1], testUser)
	require.True(t, ok)
	require.Equal(t, 2, kept.PageCount)
}

func TestScanName(t *testing.T) {
	t.Parallel()
	require.Equal(t, "Скан 10.11.2026.pdf", converter.ScanName(time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)))
}
