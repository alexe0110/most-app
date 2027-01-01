package converter_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// The data of the buttons of an offered album that make its PDF and ask for its name.
var (
	albumToken  = regexp.MustCompile(`conv:alb:([0-9a-f]+)`)
	albumNaming = regexp.MustCompile(`d:pn:[^"]+`)
)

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
	require.Len(t, h.repo.Docs, 5, "the photos wait on, and so does the PDF")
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

// A saved PDF replaces the photos it was made of and no others: not a photo that came
// late, nor the ones that got a category of their own.
func TestConvertAlbum_discardsOnlyOfferedPendingOriginals(t *testing.T) {
	tests := []struct {
		name     string
		save     bool
		wantDocs int
	}{
		{"a late photo remains pending", false, 2},
		{"a category chosen after the PDF offer preserves the originals", true, 4},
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
			require.Len(t, h.repo.Docs, 4)
			h.bot.ProcessUpdate(ctx, callbackOn("d:cat:"+string(storedPDF(t, h).ID)+":work", 6))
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
				require.Len(t, h.repo.Docs, 2)
				require.Equal(t, late, h.repo.Docs[late.ID])
			}
		})
	}
}

// onOffer is a press on the offer of an album, whose message has its button.
func onOffer(data string) *models.Update {
	u := callbackOn(data, 5)
	u.CallbackQuery.Message.Message.ReplyMarkup = &models.InlineKeyboardMarkup{
		InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: "PDF", CallbackData: data}}},
	}
	return u
}

// Neither button starts what will not end in a PDF.
func TestConvertAlbum_tooBigRefused(t *testing.T) {
	t.Parallel()
	h, ft := albumHarness(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for n := 1; n <= 2; n++ {
		h.bot.ProcessUpdate(ctx, albumImageUpdate(n, 11<<20))
	}
	ft.Fire()

	for i, button := range []*regexp.Regexp{albumToken, albumNaming} {
		h.bot.ProcessUpdate(ctx, callbackOn(button.FindString(h.albumMarkup()), 5))
		require.Len(t, h.texts, i+2, "told in a message of its own")
		require.Contains(t, h.lastText(), "20\u00a0МБ")
	}

	require.Empty(t, h.editMarkups, "the buttons stay")
	require.Empty(t, h.docs)
	require.Empty(t, h.downloads, "limits are checked before downloading")
	require.Len(t, h.repo.Docs, 2, "photos stay pending to save one by one")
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

	for i, data := range []string{tok[0], albumNaming.FindString(h.albumMarkup())} {
		stranger := callbackUpdate(data)
		stranger.CallbackQuery.From.ID = testUser + 1
		h.bot.ProcessUpdate(ctx, stranger)

		require.Len(t, h.texts, i+2)
		require.Contains(t, h.lastText(), "уже не работает", "a stranger's press is a stale one")
	}
	require.Empty(t, h.editMarkups, "a stranger is not asked for a name")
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
