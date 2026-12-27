package converter_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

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

// However the upload ends, the log names neither the file nor the user's chat, and a
// user who blocked the bot is no error.
func TestConvertAlbum_uploadFailureLogsNoContent(t *testing.T) {
	t.Parallel()
	unsure := fmt.Sprintf(converter.TextSendUnsure, converter.BtnAlbumPDF)
	tests := []struct {
		name, answer string
		says         string
		level        string // of the line about the upload
	}{
		{"cut short", `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"caption":"secret","document":{"file_id":"secret-id","file_name":"secret.pdf"`, unsure, `"level":"ERROR","msg":"send album pdf"`},
		{"not what is expected", `{"ok":true,"result":["secret-id"]}`, unsure, `"level":"ERROR","msg":"send album pdf"`},
		{"refused", `{"ok":false,"error_code":400,"description":"Bad Request: file is wrong"}`, converter.TextSendFailed, `"level":"ERROR","msg":"send album pdf"`},
		{"blocked", `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`, converter.TextSendFailed, `"level":"INFO","msg":"telegram refused delivery: bot blocked by user"`},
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
			h.docAnswer = tt.answer

			h.bot.ProcessUpdate(ctx, onOffer(albumToken.FindString(h.albumMarkup())))

			require.Contains(t, h.lastShown(), tt.says)
			require.Len(t, h.repo.Docs, 2)
			logs := h.logs.String()
			require.Contains(t, logs, tt.level)
			require.Equal(t, 1, strings.Count(logs, "send album pdf"), "logged once")
			for _, s := range []string{"secret", "700100200300", "img01", "123:ABC", "Скан", "Готово"} {
				require.NotContains(t, logs, s)
			}
		})
	}
}
