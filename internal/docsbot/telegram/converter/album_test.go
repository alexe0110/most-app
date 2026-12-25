package converter_test

import (
	"context"
	"fmt"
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
	require.Contains(t, h.docMarkups[0], converter.BtnSavePDF, "the album has no stored document to replace")
	require.NotContains(t, h.docMarkups[0], "Заменить")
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

				require.Contains(t, h.editTexts, "5:Этого документа уже нет.")
				require.Len(t, h.repo.Docs, 1)
				require.Equal(t, late, h.repo.Docs[late.ID])
			}
		})
	}
}

// Without a delivered PDF the album stays as it was: the new photos wait for a
// category, or keep the one chosen meanwhile, and a photo saved before the album
// is not touched.
func TestConvertAlbum_failureKeepsOriginals(t *testing.T) {
	creation := func(h *convHarness) { h.serve("img01", []byte("invalid image")) }
	tests := []struct {
		name  string
		save  bool // a category is chosen before the PDF
		fail  func(h *convHarness)
		sends int
	}{
		{"PDF creation", false, creation, 0},
		{"PDF creation, photos saved meanwhile", true, creation, 0},
		{"canceled download", false, func(h *convHarness) { h.downloadErr = context.Canceled }, 0},
		{"delivery", false, func(h *convHarness) { h.failDocs = true }, 1},
		{"delivery, photos saved meanwhile", true, func(h *convHarness) { h.failDocs = true }, 1},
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

			h.bot.ProcessUpdate(ctx, callbackUpdate("conv:alb:"+tok[1]))

			require.Len(t, h.docs, tt.sends)
			require.Len(t, h.repo.Docs, 3)
			require.Equal(t, before, h.repo.Docs[before.ID])
			for id, original := range h.repo.Docs {
				if id != before.ID {
					require.Equal(t, want, original.Status)
				}
			}
		})
	}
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
			tap := callbackOn(offer[0], 5)
			tap.CallbackQuery.Message.Message.ReplyMarkup = &models.InlineKeyboardMarkup{
				InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "PDF", CallbackData: offer[0]}}},
			}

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
	require.Contains(t, h.albumMarkup(), "conv:doc:")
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
