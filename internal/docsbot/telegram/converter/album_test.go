package converter_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

var albumToken = regexp.MustCompile(`conv:alb:([0-9a-f]+)`)

// albumImageUpdate is album photo n (message id n), sent as part of album "alb".
func albumImageUpdate(n, size int) *models.Update {
	return &models.Update{Message: &models.Message{
		ID:           n,
		From:         &models.User{ID: testUser},
		Chat:         models.Chat{ID: testChat, Type: models.ChatTypePrivate},
		MediaGroupID: "alb",
		Photo:        []models.PhotoSize{{FileID: fmt.Sprintf("img%02d", n), FileUniqueID: fmt.Sprintf("u%02d", n), FileSize: size}},
	}}
}

func albumHarness(t *testing.T) (*convHarness, *docsbottest.FakeTimer) {
	t.Helper()
	ft := &docsbottest.FakeTimer{}
	return newConvHarness(t, telegram.WithAlbumTimer(ft.After)), ft
}

func TestConvertAlbum_shuffledPhotosMakeOnePDFInOrder(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for _, n := range []int{3, 1, 4, 2} {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	require.Len(t, h.repo.Docs, 4)
	require.Contains(t, h.lastText(), "4 фотографии")

	tok := albumToken.FindStringSubmatch(h.albumMarkup())
	require.NotNil(t, tok)
	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1]))
	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1])) // double tap

	require.Equal(t, []string{"img01", "img02", "img03", "img04"}, h.downloads, "pages follow message order")
	require.Len(t, h.docs, 1, "one PDF")
	require.Contains(t, string(h.docs[0].data), "/Count 4")
	require.True(t, strings.HasPrefix(h.docs[0].filename, "Скан "))
	require.Empty(t, h.repo.Docs, "the album's pending documents are dropped")
	require.NotNil(t, resultToken.FindStringSubmatch(h.docMarkups[0]), "the PDF can be saved")
	require.Equal(t, "Готово: 4 страницы.", h.docs[0].caption)
	require.Equal(t, []docsbot.Event{{User: docsbottest.TestUserID, Name: docsbot.EventConvertDone,
		Props: docsbot.EventProps{Operation: docsbot.ConvertAlbumPDF, Entry: docsbot.ConvertFromDocument}}}, h.repo.Events)
}

func TestConvertAlbum_saveOneByOneShowsGroupPicker(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	m := regexp.MustCompile(`d:gpk:([^"]+)"`).FindStringSubmatch(h.albumMarkup())
	require.NotNil(t, m)

	h.bot.ProcessUpdate(ctx, callbackUpdate("d:gpk:"+m[1]))
	h.bot.ProcessUpdate(ctx, callbackUpdate("d:ga:"+m[1]+":passport"))

	require.Empty(t, h.docs)
	for _, d := range h.repo.Docs {
		require.Equal(t, docsbot.StatusSaved, d.Status)
	}
}

func TestConvertAlbum_discardsOnlyOfferedPendingOriginals(t *testing.T) {
	tests := []struct {
		name     string
		save     bool
		wantDocs int
	}{
		{"a late photo remains pending", false, 1},
		{"a category chosen after the PDF offer preserves the originals", true, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, ft := albumHarness(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for n := 1; n <= 2; n++ {
				h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
			}
			ft.Fire()
			markup := h.albumMarkup()
			tok := albumToken.FindStringSubmatch(markup)
			require.NotNil(t, tok)
			pick := regexp.MustCompile(`d:gpk:([^"]+)"`).FindStringSubmatch(markup)
			require.NotNil(t, pick)
			category := "d:ga:" + pick[1] + ":passport"
			if tt.save {
				h.bot.ProcessUpdate(ctx, callbackUpdate("d:gpk:"+pick[1]))
				h.bot.ProcessUpdate(ctx, callbackUpdate(category))
			}
			h.bot.ProcessUpdate(ctx, albumImageUpdate(3, 1000))

			h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1]))

			require.Len(t, h.docs, 1)
			require.Equal(t, []string{"img01", "img02"}, h.downloads)
			require.Len(t, h.repo.Docs, tt.wantDocs)
			late, err := h.repo.DocumentByFileUniqueID(ctx, docsbottest.TestUserID, "u03")
			require.NoError(t, err)
			require.Equal(t, docsbot.StatusPending, late.Status)
			if tt.save {
				for _, unique := range []string{"u01", "u02"} {
					original, err := h.repo.DocumentByFileUniqueID(ctx, docsbottest.TestUserID, unique)
					require.NoError(t, err)
					require.Equal(t, docsbot.StatusSaved, original.Status)
					require.Equal(t, docsbot.CatPassport, original.Category)
				}
			} else {
				h.bot.ProcessUpdate(ctx, callbackOn(category, 5))

				require.Contains(t, h.events, "edit:5:Этого документа уже нет.")
				require.Len(t, h.repo.Docs, 1)
				require.Equal(t, late, h.repo.Docs[late.ID])
			}
		})
	}
}

// Without a confirmed delivery of the PDF the album stays as it was: the new photos
// wait for a category, or keep the one chosen meanwhile, and a photo saved before the
// album is not touched. The offer is back and still works.
func TestConvertAlbum_failureKeepsOriginals(t *testing.T) {
	creation := func(h *convHarness) { h.serve("img01", []byte("invalid image")) }
	refused := func(h *convHarness) { h.failDocs = http.StatusBadRequest }
	broken := func(h *convHarness) { h.failDocs = http.StatusInternalServerError }
	unanswered := func(h *convHarness) { h.dropDocs = true }
	unsure := fmt.Sprintf(converter.TextSendUnsure, converter.BtnAlbumPDF)
	tests := []struct {
		name  string
		save  bool // a category is chosen before the PDF
		fail  func(h *convHarness)
		sends int
		says  string
	}{
		{"PDF creation", false, creation, 0, "С таким файлом не справлюсь"},
		{"PDF creation, photos saved meanwhile", true, creation, 0, "С таким файлом не справлюсь"},
		{"download", false, func(h *convHarness) { h.downloadErr = errors.New("connection reset") }, 0, converter.TextDownloadFailed},
		{"canceled download", false, func(h *convHarness) { h.downloadErr = context.Canceled }, 0, converter.TextDownloadFailed},
		{"refused delivery", false, refused, 1, converter.TextSendFailed},
		{"refused delivery, photos saved meanwhile", true, refused, 1, converter.TextSendFailed},
		{"the user blocked the bot", false, func(h *convHarness) { h.failDocs = http.StatusForbidden }, 1, converter.TextSendFailed},
		{"flood limit", false, func(h *convHarness) { h.failDocs = http.StatusTooManyRequests }, 1, converter.TextSendFailed},
		{"no answer: the PDF may have been delivered", false, unanswered, 1, unsure},
		{"no answer, photos saved meanwhile", true, unanswered, 1, unsure},
		{"an error of the server says nothing about the delivery", false, broken, 1, unsure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, ft := albumHarness(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			before := h.repo.Seed(docsbot.Document{
				UserID: docsbottest.TestUserID, Status: docsbot.StatusSaved, Kind: docsbot.KindPhoto, Category: docsbot.CatAuto,
				Title: "ПТС", TgFileID: "img03", TgFileUniqueID: "u03",
			})
			for n := 1; n <= 3; n++ {
				h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
			}
			ft.Fire()
			tok := albumToken.FindStringSubmatch(h.albumMarkup())
			require.NotNil(t, tok)
			want := docsbot.StatusPending
			if tt.save {
				want = docsbot.StatusSaved
				pick := regexp.MustCompile(`d:gpk:([^"]+)"`).FindStringSubmatch(h.albumMarkup())
				require.NotNil(t, pick)
				h.bot.ProcessUpdate(ctx, callbackUpdate("d:ga:"+pick[1]+":passport"))
			}
			tt.fail(h)
			tap := onOffer(tok[0])

			h.bot.ProcessUpdate(ctx, tap)

			require.Len(t, h.docs, tt.sends)
			require.Contains(t, h.lastShown(), tt.says)
			require.Equal(t, tt.says == converter.TextSendFailed, strings.Contains(h.lastShown(), "Не удалось отправить"), "claimed only when refused")
			offer := h.editMarkups[len(h.editMarkups)-1]
			require.Contains(t, offer, tok[0], "the buttons are back")
			require.Equal(t, tt.sends > 0, strings.Contains(offer, "d:fb:e:convert_album:"), "a problem to report")
			require.Zero(t, converted(h), "only a delivered PDF counts")
			require.Len(t, h.repo.Docs, 3)
			require.Equal(t, before, h.repo.Docs[before.ID])
			for id, original := range h.repo.Docs {
				if id != before.ID {
					require.Equal(t, want, original.Status)
				}
			}

			h.failDocs, h.dropDocs, h.downloadErr = 0, false, nil
			h.serve("img01", h.photo)
			h.bot.ProcessUpdate(ctx, tap)
			require.Len(t, h.docs, tt.sends+1, "the offer still works")
			require.Equal(t, 1, converted(h))
		})
	}
}

// converted counts the recorded conversions.
func converted(h *convHarness) int {
	n := 0
	for _, e := range h.repo.Events {
		if e.Name == docsbot.EventConvertDone {
			n++
		}
	}
	return n
}

// The album is remembered again before its button is shown, so a tap that comes at
// once finds it.
func TestConvertAlbum_retryAtOnce(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			h, ft := albumHarness(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for n := 1; n <= 2; n++ {
				h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
			}
			ft.Fire()
			tap := onOffer(albumToken.FindString(h.albumMarkup()))
			h.failDocs = status
			tapped := false
			h.onEdit = func(markup string) { // the user sees the button before the bot learns that it is shown
				if !tapped && strings.Contains(markup, tap.CallbackQuery.Data) {
					tapped = true
					h.bot.ProcessUpdate(ctx, tap)
				}
			}

			h.bot.ProcessUpdate(ctx, tap)

			require.True(t, tapped)
			require.NotContains(t, h.allTexts(), converter.TextAlbumOld)
		})
	}
}

// Telegram took the PDF but did not echo the file: it is delivered, so the photos go,
// and the buttons that could not save it go too.
func TestConvertAlbum_deliveredWithoutTheStoredFile(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	h.noDocument = true

	h.bot.ProcessUpdate(ctx, onOffer(albumToken.FindString(h.albumMarkup())))

	require.Len(t, h.docs, 1)
	require.Equal(t, 1, h.edits, "the buttons of the PDF are removed")
	require.Empty(t, h.repo.Docs)
}

func TestConvertAlbum_eventFailureChangesNothing(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	h.repo.EventsErr = errors.New("db down")
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()

	h.bot.ProcessUpdate(ctx, onOffer(albumToken.FindString(h.albumMarkup())))

	require.Len(t, h.docs, 1)
	require.Empty(t, h.repo.Docs)
}

// A press that arrives while the PDF is being made or sent: what was saved one by
// one meanwhile survives the clean-up, and a second tap makes no second PDF.
func TestConvertAlbum_pressesWhileTheWorkRuns(t *testing.T) {
	stages := map[string]func(h *convHarness, press func()){
		"while the photos are fetched": func(h *convHarness, press func()) { h.onEdit = func(string) { press() } },
		"while the PDF is uploaded":    func(h *convHarness, press func()) { h.onDocument = func(*http.Request) { press() } },
	}
	for stage, at := range stages {
		for _, save := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, saving one by one: %t", stage, save), func(t *testing.T) {
				t.Parallel()
				h, ft := albumHarness(t)
				ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
				for n := 1; n <= 2; n++ {
					h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
				}
				ft.Fire()
				pick := regexp.MustCompile(`d:gpk:([^"]+)"`).FindStringSubmatch(h.albumMarkup())
				require.NotNil(t, pick)
				tap := onOffer(albumToken.FindString(h.albumMarkup()))
				pressed := false
				at(h, func() {
					if pressed {
						return
					}
					pressed = true
					if !save {
						h.bot.ProcessUpdate(ctx, tap)
						return
					}
					h.bot.ProcessUpdate(ctx, callbackOn("d:gpk:"+pick[1], 5))
					h.bot.ProcessUpdate(ctx, callbackOn("d:ga:"+pick[1]+":passport", 5))
				})

				h.bot.ProcessUpdate(ctx, tap)

				require.True(t, pressed)
				require.Len(t, h.docs, 1, "one PDF")
				require.Equal(t, []string{"img01", "img02"}, h.downloads)
				require.Equal(t, 1, converted(h))
				if !save {
					require.Empty(t, h.repo.Docs)
					return
				}
				require.Len(t, h.repo.Docs, 2)
				for _, d := range h.repo.Docs {
					require.Equal(t, docsbot.StatusSaved, d.Status)
				}
			})
		}
	}
}

// The handler is cancelled while the upload waits for its answer: the PDF may have
// arrived, so the originals stay.
func TestConvertAlbum_cancelledDeliveryKeepsOriginals(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx, cancel := context.WithCancel(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID))
	defer cancel()
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	answer := make(chan struct{})
	h.onDocument = func(*http.Request) {
		cancel()
		<-answer
	}
	t.Cleanup(func() { close(answer) }) // runs before the server is closed

	h.bot.ProcessUpdate(ctx, onOffer(albumToken.FindString(h.albumMarkup())))

	require.Len(t, h.repo.Docs, 2)
	require.Zero(t, converted(h))
}

// The PDF is delivered but the originals cannot be removed: they stay waiting for a
// category, and the PDF can still be saved.
func TestConvertAlbum_discardFailureKeepsTheResultSavable(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	h.repo.DiscardAlbumErr = errors.New("db down")

	h.bot.ProcessUpdate(ctx, onOffer(albumToken.FindString(h.albumMarkup())))

	require.Len(t, h.docs, 1)
	require.Len(t, h.repo.Docs, 2)
	token := resultToken.FindStringSubmatch(h.docMarkups[0])
	require.NotNil(t, token)
	h.bot.ProcessUpdate(ctx, callbackOn("conv:sv:"+token[1], 7))
	require.Len(t, h.repo.Docs, 3)
}

// onOffer is a press on the offer of an album, whose message has its button.
func onOffer(data string) *models.Update {
	u := callbackOn(data, 5)
	u.CallbackQuery.Message.Message.ReplyMarkup = &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "PDF", CallbackData: data}}},
	}
	return u
}

func TestConvertAlbum_tooBigRefused(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 11<<20))
	}
	ft.Fire()
	tok := albumToken.FindStringSubmatch(h.albumMarkup())
	require.NotNil(t, tok)

	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1]))

	require.Empty(t, h.docs)
	require.Empty(t, h.downloads, "limits are checked before downloading")
	require.Contains(t, h.lastText(), "20\u00a0МБ")
	require.Len(t, h.repo.Docs, 2, "photos stay pending to save one by one")
}

// Real sizes can differ from the declared ones. The offer comes back with its
// buttons and still works.
func TestConvertAlbum_realSizeOverLimitKeepsTheOffer(t *testing.T) {
	t.Parallel()
	const limit = 20 << 20
	tests := []struct {
		name      string
		sizes     map[string]int
		downloads []string
	}{
		{"all photos together", map[string]int{"img01": limit/2 + 1, "img02": limit / 2}, []string{"img01", "img02"}},
		{"the first photo alone", map[string]int{"img01": limit + 1}, []string{"img01"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, ft := albumHarness(t)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			for n := 1; n <= 2; n++ {
				h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
			}
			ft.Fire()
			offer := albumToken.FindStringSubmatch(h.albumMarkup())
			require.NotNil(t, offer)
			for id, size := range tt.sizes {
				h.serve(id, make([]byte, size))
			}
			tap := onOffer(offer[0])

			h.bot.ProcessUpdate(ctx, tap)

			require.Equal(t, tt.downloads, h.downloads)
			require.Empty(t, h.docs)
			require.Empty(t, h.repo.Events)
			require.Len(t, h.repo.Docs, 2, "the originals stay")
			require.Contains(t, h.lastShown(), "в один PDF не поместятся")
			require.Contains(t, h.editMarkups[len(h.editMarkups)-1], offer[0], "the buttons are back")

			for id := range tt.sizes {
				h.serve(id, h.photo)
			}
			h.bot.ProcessUpdate(ctx, tap)
			require.Len(t, h.docs, 1, "the offer still works")
		})
	}
}

func TestConvertAlbum_tooManyPhotosKeepsOldPicker(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 21; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()

	require.Empty(t, h.docs)
	require.NotContains(t, h.albumMarkup(), "conv:alb:")
	require.Contains(t, h.allTexts(), "Этот файл я не сохранил: сначала выбери категорию", "the pending limit is reported")
}

func TestConvertAlbum_mixedAlbumKeepsOldPicker(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	h.bot.ProcessUpdate(ctx, albumImageUpdate(1, 1000))
	h.bot.ProcessUpdate(ctx, albumImageUpdate(2, 1000))
	h.bot.ProcessUpdate(ctx, &models.Update{Message: &models.Message{
		ID: 3, From: &models.User{ID: testUser}, Chat: models.Chat{ID: testChat, Type: models.ChatTypePrivate}, MediaGroupID: "alb",
		Document: &models.Document{FileID: "pdf", FileUniqueID: "updf", MimeType: "application/pdf"},
	}})
	ft.Fire()

	require.Contains(t, h.albumMarkup(), "d:ga:")
	require.NotContains(t, h.albumMarkup(), "conv:alb:")
}

func TestConvertAlbum_singlePhotoKeepsPicker(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	h.bot.ProcessUpdate(ctx, photoUpdate(1))
	ft.Fire()

	require.Contains(t, h.albumMarkup(), "d:cat:")
	require.NotContains(t, h.albumMarkup(), "conv:")
}

func TestConvertAlbum_tokenBelongsToTheTelegramUserWhoSentIt(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	tok := albumToken.FindStringSubmatch(h.albumMarkup())
	require.NotNil(t, tok)

	stranger := callbackUpdate("conv:alb:" + tok[1])
	stranger.CallbackQuery.From.ID = testUser + 1
	h.bot.ProcessUpdate(ctx, stranger)

	require.Contains(t, h.lastText(), "уже не работает", "a stranger's press is a stale one")
	require.Empty(t, h.downloads, "nothing was fetched for a stranger")
	require.Empty(t, h.docs)

	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1]))
	require.Len(t, h.docs, 1, "the stranger did not burn the owner's token")
}

func TestConvertAlbum_unknownTokenAndNoUser(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 1000))
	}
	ft.Fire()
	tok := albumToken.FindStringSubmatch(h.albumMarkup())
	require.NotNil(t, tok)
	texts := h.allTexts()

	h.bot.ProcessUpdate(t.Context(), callbackUpdate("conv:alb:"+tok[1])) // no authenticated user
	require.Equal(t, texts, h.allTexts(), "no reply and no work without the user")
	require.Empty(t, h.downloads)

	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"))
	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1]+"00"))
	require.Empty(t, h.docs)
	require.Empty(t, h.downloads)
	h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1]))
	require.Len(t, h.docs, 1, "the real token still works")
}
