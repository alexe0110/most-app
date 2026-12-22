package converter_test

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

func TestConvertPDF_photosShowOneAcceptedMessage(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	ctx := t.Context()
	h.bot.ProcessUpdate(ctx, commandUpdate("convert"))
	h.bot.ProcessUpdate(ctx, callbackOn("conv:pdf", h.lastMsg()))

	var live []int // dialogue messages that were not deleted
	for i := 1; i <= 3; i++ {
		h.bot.ProcessUpdate(ctx, photoUpdate(i))
		require.Contains(t, h.lastText(), fmt.Sprintf(converter.TextConvertPDFAccepted, i, []string{converter.PluralPageOne, converter.PluralPageFew, converter.PluralPageFew}[i-1]))
		require.Contains(t, h.lastMarkup(), "conv:done", "Готово is on the same message")
		require.Contains(t, h.lastMarkup(), "conv:cancel")
	}
	for id := 101; id <= h.lastMsg(); id++ {
		if !slices.Contains(h.deleted, id) {
			live = append(live, id)
		}
	}
	require.Equal(t, []int{h.lastMsg()}, live, "exactly one live dialogue message")
}

func TestConvertPDF_fileTipOncePerUser(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	ctx := t.Context()
	h.bot.ProcessUpdate(ctx, commandUpdate("convert"))
	h.bot.ProcessUpdate(ctx, callbackOn("conv:pdf", h.lastMsg()))

	h.bot.ProcessUpdate(ctx, photoUpdate(1))
	require.Contains(t, h.lastText(), "присылай снимки файлом", "the first compressed photo gets the tip")
	h.bot.ProcessUpdate(ctx, photoUpdate(2))
	require.NotContains(t, h.lastText(), "присылай снимки файлом", "the tip is shown once")

	// A file (not a compressed photo) never gets it.
	h2 := newConvHarness(t)
	h2.bot.ProcessUpdate(ctx, commandUpdate("convert"))
	h2.bot.ProcessUpdate(ctx, callbackOn("conv:pdf", h2.lastMsg()))
	h2.bot.ProcessUpdate(ctx, namedDocumentUpdate("doc", "image/jpeg", "a.jpg"))
	require.NotContains(t, h2.lastText(), "присылай снимки файлом")
	require.Contains(t, h2.lastText(), "В PDF уже 1 страница")
}

func TestConvertCompress_formatQuestionOnlyForPNG(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		png      bool
		custom   bool
		wantAsk  bool
		wantFile string
	}{
		{"jpeg, limit button", false, false, false, "фото-сжатый.jpg"},
		{"jpeg, custom limit", false, true, false, "фото-сжатый.jpg"},
		{"png, limit button", true, false, true, "фото-сжатый.png"},
		{"png, custom limit", true, true, true, "фото-сжатый.png"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newConvHarness(t)
			h.serveBig("large")
			if tt.png {
				h.servePNG()
			}
			ctx := t.Context()
			h.bot.ProcessUpdate(ctx, commandUpdate("convert"))
			h.bot.ProcessUpdate(ctx, callbackOn("conv:compress", h.lastMsg()))
			if tt.png {
				h.bot.ProcessUpdate(ctx, pngDocumentUpdate())
			} else {
				h.bot.ProcessUpdate(ctx, photoUpdate(1))
			}
			if tt.custom {
				h.bot.ProcessUpdate(ctx, callbackOn("conv:limitcustom", h.lastMsg()))
				h.bot.ProcessUpdate(ctx, convText("300"))
			} else {
				h.bot.ProcessUpdate(ctx, callbackOn("conv:limit2", h.lastMsg()))
			}

			require.Equal(t, tt.wantAsk, strings.Contains(h.lastShown(), "формате") || strings.Contains(h.lastMarkup(), "conv:fmtpng"))
			if tt.wantAsk {
				require.Empty(t, h.docs)
				h.bot.ProcessUpdate(ctx, callbackOn("conv:fmtpng", h.lastMsg()))
			}
			require.Len(t, h.docs, 1)
			require.Equal(t, tt.wantFile, h.docs[0].filename)
		})
	}
}

func TestConvertPDFActions_fromCommand(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*convHarness, int) {
		h := newConvHarness(t)
		h.serve("pdf-in", testPDF(t, 3))
		ctx := t.Context()
		h.bot.ProcessUpdate(ctx, commandUpdate("convert"))
		require.Contains(t, h.lastMarkup(), "conv:pdfops")
		h.bot.ProcessUpdate(ctx, callbackOn("conv:pdfops", h.lastMsg()))
		require.Contains(t, h.lastShown(), "PDF-файл")

		// Anything but a PDF is refused and the step stays.
		h.bot.ProcessUpdate(ctx, photoUpdate(1))
		require.Contains(t, h.lastText(), "Это не PDF")
		h.bot.ProcessUpdate(ctx, namedDocumentUpdate("x", "image/png", "a.png"))
		require.Contains(t, h.lastText(), "Это не PDF")

		h.bot.ProcessUpdate(ctx, namedDocumentUpdate("pdf-in", "application/pdf", "Счёт.pdf"))
		require.Contains(t, h.lastText(), "Что сделать с PDF")
		for _, op := range []string{"rot", "keep", "drop", "merge"} {
			require.Contains(t, h.lastMarkup(), "conv:p:"+op)
		}
		return h, h.lastMsg()
	}

	t.Run("rotate", func(t *testing.T) {
		h, menu := setup(t)
		h.bot.ProcessUpdate(t.Context(), callbackOn("conv:p:rot", menu))

		require.Len(t, h.docs, 1)
		require.Equal(t, 3, pdfPages(t, h.docs[0].data))
		require.Equal(t, "Счёт-изменён.pdf", h.docs[0].filename)
		require.Contains(t, h.deleted, menu, "the menu is gone once the result is sent")
	})

	t.Run("keep pages", func(t *testing.T) {
		h, menu := setup(t)
		ctx := t.Context()
		h.bot.ProcessUpdate(ctx, callbackOn("conv:p:keep", menu))
		require.Contains(t, h.lastShown(), "Какие страницы")
		h.bot.ProcessUpdate(ctx, callbackOn("conv:p:rot", menu))
		require.Empty(t, h.docs, "the menu step is over")
		require.Contains(t, h.lastShown(), "Какие страницы", "the prompt stays")

		h.bot.ProcessUpdate(ctx, convText("1-2"))

		require.Len(t, h.docs, 1)
		require.Equal(t, 2, pdfPages(t, h.docs[0].data))
	})

	t.Run("stale press", func(t *testing.T) {
		h, menu := setup(t)
		ctx := t.Context()
		h.bot.ProcessUpdate(ctx, callbackOn("conv:p:rot", menu+50))
		require.Equal(t, converter.TextStale, h.lastText())
		require.Empty(t, h.docs)
	})

	t.Run("without a source document the result asks for a category", func(t *testing.T) {
		h, menu := setup(t)
		ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
		h.bot.ProcessUpdate(ctx, callbackOn("conv:p:rot", menu))
		tok := resultToken.FindStringSubmatch(h.docMarkups[0])
		require.NotNil(t, tok)
		require.Contains(t, h.docMarkups[0], "conv:sv:"+tok[1])
		require.Contains(t, h.docMarkups[0], converter.BtnSavePDF)

		h.bot.ProcessUpdate(ctx, callbackUpdate("conv:sv:"+tok[1]))

		require.Len(t, h.repo.Docs, 1)
		for _, d := range h.repo.Docs {
			require.Equal(t, docsbot.StatusPending, d.Status, "waits for its category")
		}
		require.Contains(t, h.lastMarkup(), "d:cat:")
	})
}

// A second tap on the menu reaches the message that already holds the next step:
// it must neither take the step's buttons nor say anything. If Telegram refused to
// show the step, the menu is still there and the second tap shows the step.
func TestConvertPDFActions_secondTapKeepsTheStep(t *testing.T) {
	t.Parallel()
	finishMerge := []userTurn{sendPDF("add2"), press("conv:done")}
	tests := []struct {
		name          string
		first, second string
		concurrent    bool
		firstUnseen   bool   // Telegram refuses everything the first tap shows
		button        string // of the prompt
		finish        []userTurn
		pages         int
	}{
		{"keep twice", "keep", "keep", false, false, "conv:cancel", []userTurn{typed("1-2")}, 2},
		{"drop twice", "drop", "drop", false, false, "conv:cancel", []userTurn{typed("1-2")}, 1},
		{"merge twice", "merge", "merge", false, false, "conv:done", finishMerge, 5},
		{"keep twice at once", "keep", "keep", true, false, "conv:cancel", []userTurn{typed("1-2")}, 2},
		{"drop twice at once", "drop", "drop", true, false, "conv:cancel", []userTurn{typed("1-2")}, 1},
		{"merge twice at once", "merge", "merge", true, false, "conv:done", finishMerge, 5},
		{"keep after merge", "merge", "keep", false, false, "conv:done", finishMerge, 5},
		{"rotate after merge", "merge", "rot", false, false, "conv:done", finishMerge, 5},
		{"merge after drop", "drop", "merge", false, false, "conv:cancel", []userTurn{typed("1-2")}, 1},
		{"keep, first prompt not shown", "keep", "keep", false, true, "conv:cancel", []userTurn{typed("1-2")}, 2},
		{"merge, first prompt not shown", "merge", "merge", false, true, "conv:done", finishMerge, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newConvHarness(t)
			h.serve("in3", testPDF(t, 3))
			h.serve("add2", testPDF(t, 2))
			ctx := t.Context()
			for _, turn := range fromConvert("in3") {
				h.bot.ProcessUpdate(ctx, turn(h))
			}
			menu, cleared, shown := h.lastMsg(), h.edits, len(h.events)

			var wg sync.WaitGroup
			for i, op := range []string{tt.first, tt.second} {
				h.mu.Lock()
				h.failEdits, h.failSends = tt.firstUnseen && i == 0, tt.firstUnseen && i == 0
				h.mu.Unlock()
				wg.Go(func() { h.bot.ProcessUpdate(ctx, callbackOn("conv:p:"+op, menu)) })
				if !tt.concurrent {
					wg.Wait()
				}
			}
			wg.Wait()

			require.NotEmpty(t, h.events[shown:])
			require.Len(t, slices.Compact(slices.Clone(h.events[shown:])), 1, "one prompt, at most repeated")
			prompt := h.editMarkups[len(h.editMarkups)-1]
			require.True(t, strings.HasPrefix(prompt, strconv.Itoa(menu)+":"), "on the menu message: %s", prompt)
			require.Contains(t, prompt, tt.button)
			require.Equal(t, menu, h.lastMsg(), "no other message")
			require.Equal(t, cleared, h.edits, "the prompt keeps its buttons")
			require.Equal(t, []string{"in3"}, h.downloads)

			for _, turn := range tt.finish {
				h.bot.ProcessUpdate(ctx, turn(h))
			}
			require.Len(t, h.docs, 1)
			require.Equal(t, tt.pages, pdfPages(t, h.docs[0].data))
		})
	}
}

func TestConvertCompress_resultNameFollowsTheSentFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		send func(h *convHarness)
		want string
	}{
		{"compressed photo has no name", func(h *convHarness) { h.bot.ProcessUpdate(t.Context(), photoUpdate(1)) }, "фото-сжатый.jpg"},
		{"file keeps its name", func(h *convHarness) {
			h.serveBig("doc")
			h.bot.ProcessUpdate(t.Context(), namedDocumentUpdate("doc", "image/jpeg", "Паспорт.jpg"))
		}, "Паспорт-сжатый.jpg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newConvHarness(t)
			h.serveBig("large")
			ctx := t.Context()
			h.bot.ProcessUpdate(ctx, commandUpdate("convert"))
			h.bot.ProcessUpdate(ctx, callbackOn("conv:compress", h.lastMsg()))
			tt.send(h)
			h.bot.ProcessUpdate(ctx, callbackOn("conv:limit1", h.lastMsg()))

			require.Len(t, h.docs, 1)
			require.Equal(t, tt.want, h.docs[0].filename)
		})
	}
}

func TestConvertMenu_progressThenResult(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	src := seedSource(h, docsbot.StatusSaved)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:doc:"+string(src.ID)))
	menu := h.lastMsg()

	h.bot.ProcessUpdate(ctx, callbackOn("conv:q:"+string(src.ID)+":c1", menu))

	require.Len(t, h.docs, 1)
	require.Contains(t, h.editTexts, fmt.Sprintf("%d:%s", menu, converter.TextConvertProgress), "the menu turns into a progress note")
	require.Contains(t, h.deleted, menu, "and is removed with the result")
}

func TestConvertMenu_errorBringsMenuBack(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	h.serveBig("large")
	src := seedSource(h, docsbot.StatusSaved)
	h.serve("src", bytes.Repeat([]byte("x"), bigPhotoSize)) // not an image, but big enough to be worth compressing
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:doc:"+string(src.ID)))
	menu := h.lastMsg()

	h.bot.ProcessUpdate(ctx, callbackOn("conv:q:"+string(src.ID)+":c1", menu))

	require.Empty(t, h.docs)
	require.Contains(t, h.lastShown(), "С таким файлом не справлюсь")
	require.Empty(t, h.deleted, "the menu stays so the user can pick another action")
}
