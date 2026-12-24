package converter_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileop"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

const cardDocID = docsbot.DocumentID("card")

// onCard stores data as a saved document and presses a quick operation on it.
func onCard(mime, op string, data []byte) userTurn {
	return func(h *convHarness) *models.Update {
		h.serve("card-file", data)
		h.repo.Seed(docsbot.Document{
			ID: cardDocID, UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindDocument,
			MIME: mime, Category: docsbot.CatPassport, Title: "Файл", TgFileID: "card-file", TgFileUniqueID: "card-uniq",
		})
		return callbackOn("conv:q:"+string(cardDocID)+":"+op, h.lastMsg())
	}
}

func photo(msgID int) userTurn {
	return func(*convHarness) *models.Update { return photoUpdate(msgID) }
}

// saveResult keeps the only result, as a new document or in place of its source,
// and returns what is stored.
func saveResult(t *testing.T, h *convHarness) docsbot.Document {
	t.Helper()
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	require.Len(t, h.docs, 1)
	m := resultToken.FindStringSubmatch(h.docMarkups[0])
	require.NotNil(t, m, "%q", h.docMarkups[0])
	if strings.Contains(h.docMarkups[0], "conv:rp:") {
		h.bot.ProcessUpdate(ctx, callbackUpdate("conv:rp:"+m[1]))
		h.bot.ProcessUpdate(ctx, callbackUpdate("conv:rpy:"+m[1]))
	} else {
		h.bot.ProcessUpdate(ctx, callbackUpdate("conv:sv:"+m[1]))
	}
	for _, doc := range h.repo.Docs {
		if doc.TgFileID == "res-0" {
			return doc
		}
	}
	require.FailNow(t, "the result is not stored")
	return docsbot.Document{}
}

// Whatever made a result, saving it records what is known about the file that
// was sent: the page count of a PDF, the upright size of a picture.
func TestConvertSave_recordsWhatTheResultIs(t *testing.T) {
	t.Parallel()
	const pdf = "application/pdf"
	bigPhoto := func(t *testing.T) []byte { return padJPEG(newConvHarness(t).photo, bigPhotoSize) }
	tests := []struct {
		name                 string
		turns                func(t *testing.T, h *convHarness) []userTurn
		pages, width, height int
	}{
		{"photos to PDF", func(*testing.T, *convHarness) []userTurn {
			return []userTurn{command("convert"), press("conv:pdf"), photo(1), photo(2), press("conv:done")}
		}, 2, 0, 0},
		{"one picture to PDF", func(_ *testing.T, h *convHarness) []userTurn {
			return []userTurn{onCard("image/jpeg", "pdf", h.photo)}
		}, 1, 0, 0},
		{"compressed photo", func(t *testing.T, _ *convHarness) []userTurn {
			return []userTurn{onCard("image/jpeg", "c1", bigPhoto(t))}
		}, 0, 64, 48},
		{"compressed photo taken on its side", func(t *testing.T, _ *convHarness) []userTurn {
			return []userTurn{onCard("image/jpeg", "c1", padJPEG(fixtureFile(t, "gps.jpg"), bigPhotoSize))}
		}, 0, 48, 64},
		{"compressed PNG", func(_ *testing.T, h *convHarness) []userTurn {
			h.servePNG()
			return []userTurn{command("convert"), press("conv:compress"),
				func(*convHarness) *models.Update { return pngDocumentUpdate() }, press("conv:limit2"), press("conv:fmtpng")}
		}, 0, 32, 32},
		{"WEBP to JPG", func(t *testing.T, _ *convHarness) []userTurn {
			return []userTurn{onCard("image/webp", "jpg", tinyWebP(t))}
		}, 0, 1, 1},
		{"rotated PDF", func(t *testing.T, _ *convHarness) []userTurn {
			return []userTurn{onCard(pdf, "rot", testPDF(t, 3))}
		}, 3, 0, 0},
		{"kept pages", func(t *testing.T, _ *convHarness) []userTurn {
			return []userTurn{onCard(pdf, "keep", testPDF(t, 3)), typed("1-2")}
		}, 2, 0, 0},
		{"dropped pages", func(t *testing.T, _ *convHarness) []userTurn {
			return []userTurn{onCard(pdf, "drop", testPDF(t, 3)), typed("1-2")}
		}, 1, 0, 0},
		{"merged PDF", func(t *testing.T, h *convHarness) []userTurn {
			h.serve("add", testPDF(t, 2))
			return []userTurn{onCard(pdf, "merge", testPDF(t, 3)), sendPDF("add"), press("conv:done")}
		}, 5, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for _, turn := range tt.turns(t, h) {
				h.bot.ProcessUpdate(ctx, turn(h))
			}

			got := saveResult(t, h)

			require.Equal(t, []int{tt.pages, tt.width, tt.height}, []int{got.PageCount, got.Width, got.Height})
		})
	}
}

// A result over the input limit can't be read back to count its pages; the count
// the operation knows still makes the caption and is kept for saving.
func TestSendResult_pagesOfAResultOverTheInputLimit(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	c := converter.New(converter.Deps{Log: slog.New(slog.DiscardHandler)})
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	made := fileop.Result{Data: make([]byte, convert.MaxInputBytes+1), Pages: 2}

	require.True(t, c.SendPDF(ctx, h.bot, testUser, made))

	require.Len(t, h.docs, 1)
	require.Equal(t, "Готово: 2 страницы.", h.docs[0].caption)
	token := resultToken.FindStringSubmatch(h.docMarkups[0])
	require.NotNil(t, token, "%q", h.docMarkups[0])
	kept, ok := c.KeptResult(token[1], testUser)
	require.True(t, ok)
	require.Equal(t, 2, kept.PageCount)
}
