package converter_test

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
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

// offeredAlbum sends an album of two photos under a caption and returns the press on
// its "one PDF" button, message 5.
func offeredAlbum(t *testing.T, caption string) (*convHarness, func()) {
	t.Helper()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		u := albumImageUpdate(n, 1000)
		if n == 1 {
			u.Message.Caption = caption
		}
		h.bot.ProcessUpdate(ctx, u)
	}
	ft.Fire()
	tap := onOffer(albumToken.FindString(h.albumMarkup()))
	return h, func() { h.bot.ProcessUpdate(ctx, tap) }
}

// storedPDF is the document made of the PDF of an album, the first one sent.
func storedPDF(t *testing.T, h *convHarness) docsbot.Document {
	t.Helper()
	doc, err := h.repo.DocumentByFileUniqueID(t.Context(), docsbottest.TestUserID, "res-uniq-0")
	require.NoError(t, err)
	return doc
}

// photo is the n-th photo of the album, from 1.
func photo(t *testing.T, h *convHarness, n int) docsbot.Document {
	t.Helper()
	doc, err := h.repo.DocumentByFileUniqueID(t.Context(), docsbottest.TestUserID, fmt.Sprintf("u%02d", n))
	require.NoError(t, err)
	return doc
}

// photosLeft counts the photos of the album by status.
func photosLeft(h *convHarness) map[docsbot.Status]int {
	left := map[docsbot.Status]int{}
	for _, doc := range h.repo.Docs {
		if doc.Kind == docsbot.KindPhoto {
			left[doc.Status]++
		}
	}
	return left
}

// lastChoice is the last state of the message of the choice, as "5:text|markup".
func lastChoice(t *testing.T, h *convHarness) string {
	t.Helper()
	for i := len(h.editMarkups) - 1; i >= 0; i-- {
		if strings.HasPrefix(h.editMarkups[i], "5:") {
			return h.editMarkups[i]
		}
	}
	require.Fail(t, "the message of the choice was not edited")
	return ""
}

// The delivered PDF is a new document that asks for its category like any other. It is
// uploaded once, under the name the user gave or the caption of the album. The photos
// wait on, and can still be saved one by one.
func TestPDF_asksForACategoryAtOnce(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, caption, typed, title, file string }{
		{"no caption", "", "", `^Скан \d{2}\.\d{2}\.\d{4}$`, `^Скан \d{2}\.\d{2}\.\d{4}\.pdf$`},
		{"a caption", "  Договор аренды\nи акт к нему", "", `^Договор аренды$`, `^Договор аренды\.pdf$`},
		{"a name", "", "Маршрут", `^Маршрут$`, `^Маршрут\.pdf$`},
		{"a name with the extension", "", "Маршрут.PDF", `^Маршрут$`, `^Маршрут\.pdf$`},
		{"a name instead of the caption", "Договор аренды", "  Рейс\u200b 1/2 ", `^Рейс 1/2$`, `^Рейс 1_2\.pdf$`},
		{"a name with quotes", "", `Отель "Рим"; a=b`, `^Отель "Рим"; a=b$`, `^Отель "Рим"; a=b\.pdf$`},
		{"a name that is a path", "", "../../x", `^\.\./\.\./x$`, `^\.\._\.\._x\.pdf$`},
		{"a name with emoji", "", "Рим 🧳", `^Рим 🧳$`, `^Рим 🧳\.pdf$`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, press := offeredAlbum(t, tt.caption)

			if tt.typed == "" {
				press()
			} else {
				nameAlbum(t, h, tt.typed)
			}

			require.Len(t, h.docs, 1)
			require.Equal(t, []string{"img01", "img02"}, h.downloads)
			require.Equal(t, 1, converted(h))
			require.Regexp(t, tt.file, h.docs[0].filename)
			require.Empty(t, h.docMarkups[0], "no buttons under the file")
			pdf := storedPDF(t, h)
			require.Equal(t, docsbot.StatusPending, pdf.Status)
			require.Equal(t, []any{"res-0", 2, "application/pdf", ""}, []any{pdf.TgFileID, pdf.PageCount, pdf.MIME, pdf.MediaGroupID})
			require.Regexp(t, tt.title, pdf.Title)
			require.Contains(t, h.lastText(), "Куда сохранить документ?")
			require.Contains(t, h.lastText(), "24\u00a0часа", "how long it waits")
			require.Contains(t, h.allMarkups(), "d:cat:"+string(pdf.ID)+":inbox")
			require.Equal(t, map[docsbot.Status]int{docsbot.StatusPending: 2}, photosLeft(h))
			require.Contains(t, lastChoice(t, h), converter.TextPDFReady)
			require.Contains(t, lastChoice(t, h), "d:gpk:")
			require.NotContains(t, lastChoice(t, h), "conv:alb:")
			require.NotContains(t, lastChoice(t, h), "d:pn:")
		})
	}
}

// The photos of a PDF go when the PDF gets its category, whichever way, and only
// those still without one.
func TestPDF_photosGoWithItsCategory(t *testing.T) {
	t.Parallel()
	const (
		photosGone = converter.TextPDFSaved + " " + converter.TextPhotosGone
		noButtons  = `|{"inline_keyboard":[]}`
	)
	gone := map[docsbot.Status]int{}
	// save gives n photos a category of their own, each from a message of its own.
	save := func(n int) func(*convHarness, func(string, int)) {
		return func(h *convHarness, press func(string, int)) {
			for i := range n {
				press("d:cat:"+string(photo(t, h, i+1).ID)+":passport", 90+i)
			}
		}
	}
	tests := []struct {
		name   string
		before func(h *convHarness, press func(data string, msgID int)) // before the PDF gets its category
		choose string                                                   // %s is the PDF
		want   map[docsbot.Status]int
		says   string // the message of the choice, without its buttons; "" when it stays as it was
	}{
		{"a category", nil, "d:cat:%s:work", gone, photosGone},
		{"the inbox", nil, "d:cat:%s:inbox", gone, photosGone},
		{"a category for all the files of a later album", nil, "d:ga:%s:work", gone, photosGone},
		{"one photo has a category already", save(1), "d:cat:%s:work", map[docsbot.Status]int{docsbot.StatusSaved: 1}, photosGone},
		{"every photo has a category already", save(2), "d:cat:%s:work", map[docsbot.Status]int{docsbot.StatusSaved: 2}, converter.TextPDFSaved},
		{"the photos cannot be removed", func(h *convHarness, _ func(string, int)) {
			h.repo.DiscardAlbumErr = errors.New("db down")
		}, "d:cat:%s:work", map[docsbot.Status]int{docsbot.StatusPending: 2}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, makePDF := offeredAlbum(t, "")
			makePDF()
			pdf := storedPDF(t, h).ID
			press := func(data string, msgID int) {
				h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), callbackOn(data, msgID))
			}
			if tt.before != nil {
				tt.before(h, press)
			}
			want := lastChoice(t, h)
			if tt.says != "" {
				want = "5:" + tt.says + noButtons
			}

			for range 2 { // a double tap
				press(fmt.Sprintf(tt.choose, pdf), 101)
			}

			require.Equal(t, docsbot.StatusSaved, h.repo.Docs[pdf].Status)
			require.Equal(t, tt.want, photosLeft(h))
			require.Equal(t, want, lastChoice(t, h))
		})
	}
}

// Once the user chose to save the photos one by one, the PDF does not take them,
// whichever category is chosen first, and their picker stays open.
func TestPDF_photosKeptOnceChosen(t *testing.T) {
	t.Parallel()
	saved := map[docsbot.Status]int{docsbot.StatusSaved: 2}
	tests := []struct {
		name     string
		pdfFirst bool
		// atOnce: the choice is made as soon as the message offers it, before the bot
		// asks about the PDF.
		atOnce bool
	}{
		{"the category of the PDF first", true, false},
		{"the category of the photos first", false, false},
		{"chosen at once, the category of the PDF first", true, true},
		{"chosen at once, the category of the photos first", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, makePDF := offeredAlbum(t, "")
			press := func(data string, msgID int) {
				h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), callbackOn(data, msgID))
			}
			first := string(photo(t, h, 1).ID)
			if tt.atOnce {
				h.onEdit = func(markup string) {
					if strings.Contains(markup, "d:gpk:") {
						press("d:gpk:"+first, 5)
					}
				}
			}
			makePDF()
			if !tt.atOnce {
				press("d:gpk:"+first, 5)
			}
			picker := lastChoice(t, h)
			require.Contains(t, picker, "d:ga:"+first+":passport")
			pdf := storedPDF(t, h).ID
			savePDF := func() { press("d:cat:"+string(pdf)+":work", 101) }
			savePhotos := func() { press("d:ga:"+first+":passport", 5) }

			if tt.pdfFirst {
				savePDF()
				require.Equal(t, map[docsbot.Status]int{docsbot.StatusPending: 2}, photosLeft(h))
				require.Equal(t, picker, lastChoice(t, h))
				savePhotos()
			} else {
				savePhotos()
				savePDF()
			}

			require.Equal(t, saved, photosLeft(h))
			require.Equal(t, docsbot.StatusSaved, h.repo.Docs[pdf].Status)
			require.Contains(t, lastChoice(t, h), "Сохранил 2 фото")
		})
	}
}

// A PDF that is gone before it got a category, by the purge for one, is not saved:
// its photos stay.
func TestPDF_goneBeforeItsCategory(t *testing.T) {
	t.Parallel()
	h, press := offeredAlbum(t, "")
	press()
	pdf := storedPDF(t, h).ID
	delete(h.repo.Docs, pdf)

	h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), callbackOn("d:cat:"+string(pdf)+":work", 101))

	require.Equal(t, map[docsbot.Status]int{docsbot.StatusPending: 2}, photosLeft(h))
	require.NotContains(t, lastChoice(t, h), converter.TextPhotosGone)
}

// A PDF that could not be stored leaves everything as it was and says why. The next
// press stores it without a second file.
func TestPDF_notStored(t *testing.T) {
	t.Parallel()
	seed := func(h *convHarness, status docsbot.Status, n int) {
		for i := range n {
			h.repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: status, TgFileUniqueID: fmt.Sprintf("s%d", i), CreatedAt: time.Now().Add(-time.Hour)})
		}
	}
	tests := []struct {
		name  string
		setup func(h *convHarness)
		says  string
		fail  bool // a failure to report, not a refusal
	}{
		{"the limit of files without a category", func(h *convHarness) { seed(h, docsbot.StatusPending, 18) }, "сначала выбери категорию", false},
		{"the quota of documents", func(h *convHarness) { seed(h, docsbot.StatusSaved, docsbot.MaxDocumentsPerUser) }, "это максимум", false},
		{"too many files within a minute", func(h *convHarness) {
			seed(h, docsbot.StatusSaved, 30)
			for id, doc := range h.repo.Docs {
				doc.CreatedAt = time.Now()
				h.repo.Docs[id] = doc
			}
		}, "слишком много сразу", false},
		{"the account is deleted", func(h *convHarness) {
			h.repo.GoneUsers = map[docsbot.UserID]bool{docsbottest.TestUserID: true}
		}, "в документы он не попал", true},
		{"the database is down", func(h *convHarness) {
			h.repo.AdmitErrs = map[string]error{"res-uniq-0": errors.New("db down")}
		}, "в документы он не попал", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, press := offeredAlbum(t, "")
			photos := maps.Clone(h.repo.Docs)
			tt.setup(h)
			before := len(h.repo.Docs)

			press()

			require.Contains(t, h.lastShown(), tt.says)
			require.Contains(t, lastChoice(t, h), fmt.Sprintf(converter.TextPDFNotSaved, converter.BtnAlbumPDF))
			require.Contains(t, lastChoice(t, h), "conv:alb:")
			require.Contains(t, lastChoice(t, h), "d:gpk:")
			require.NotContains(t, lastChoice(t, h), "d:pn:", "the file in the chat has its name")
			require.Equal(t, tt.fail, strings.Contains(lastChoice(t, h), "d:fb:e:convert_save:"))
			require.Len(t, h.repo.Docs, before)
			require.Equal(t, 2, photosLeft(h)[docsbot.StatusPending])

			h.repo.Docs, h.repo.GoneUsers, h.repo.AdmitErrs = photos, nil, nil
			press()
			require.Contains(t, h.lastText(), "Куда сохранить документ?")
			press()
			require.Equal(t, converter.TextAlbumOld, h.lastText(), "a double tap")

			require.Len(t, h.docs, 1, "the file is not sent again")
			require.Len(t, h.downloads, 2)
			require.Equal(t, 1, converted(h))
			require.Len(t, h.repo.Docs, 3)
			require.Equal(t, docsbot.StatusPending, storedPDF(t, h).Status)
		})
	}
}

// The user forwarded the PDF to the bot and saved it before the bot stored it itself:
// it is not asked about again, and the photos are not needed, unless the user chooses
// them right then.
func TestPDF_alreadySaved(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		choose bool // «Сохранить по отдельности» as soon as the message offers it
		want   map[docsbot.Status]int
		says   string
	}{
		{"the photos go", false, map[docsbot.Status]int{}, converter.TextPhotosGone},
		{"the photos are chosen", true, map[docsbot.Status]int{docsbot.StatusPending: 2}, "Куда сохранить фотографии?"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, makePDF := offeredAlbum(t, "")
			h.repo.Seed(docsbot.Document{UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Category: docsbot.CatWork, TgFileUniqueID: "res-uniq-0"})
			if tt.choose {
				first := string(photo(t, h, 1).ID)
				h.onEdit = func(markup string) {
					if strings.Contains(markup, "d:gpk:") {
						h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), callbackOn("d:gpk:"+first, 5))
					}
				}
			}

			makePDF()

			require.Contains(t, h.lastText(), "Уже есть в твоих документах.")
			require.Equal(t, tt.want, photosLeft(h))
			require.Contains(t, lastChoice(t, h), tt.says)
		})
	}
}

// A result over the input limit can't be read back to count its pages; the count
// the operation knows still makes the caption and is kept for storing.
func TestSendPDF_pagesOfAResultOverTheInputLimit(t *testing.T) {
	t.Parallel()
	h := newConvHarness(t)
	c := converter.New(converter.Deps{Log: slog.New(slog.DiscardHandler)})
	made := fileop.Result{Data: make([]byte, convert.MaxInputBytes+1), Pages: 2}

	file, err := c.SendPDF(t.Context(), h.bot, testUser, made)

	require.NoError(t, err)
	require.Len(t, h.docs, 1)
	require.Equal(t, "Готово: 2 страницы.", h.docs[0].caption)
	require.Equal(t, 2, file.PageCount)
}
