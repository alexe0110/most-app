package converter_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// nameAlbum gives the PDF of the first offered album a name: its button on message 5,
// then the text.
func nameAlbum(t *testing.T, h *convHarness, name string) {
	t.Helper()
	askName(t, h, 5, h.albumMarkup())
	typeName(t, h, name)
}

func askName(t *testing.T, h *convHarness, msgID int, markup string) {
	t.Helper()
	data := albumNaming.FindString(markup)
	require.NotEmpty(t, data, markup)
	h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), callbackOn(data, msgID))
}

func typeName(t *testing.T, h *convHarness, name string) {
	t.Helper()
	h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), &models.Update{Message: &models.Message{
		ID: 20, From: &models.User{ID: testUser}, Chat: models.Chat{ID: testChat, Type: models.ChatTypePrivate}, Text: name,
	}})
}

// namingCancel is the data of «Отмена» under the prompt for the name of the first album.
func namingCancel(h *convHarness) string {
	return "d:pnc:" + strings.TrimPrefix(albumNaming.FindString(h.albumMarkup()), "d:pn:")
}

// twoAlbums offers two albums of two photos each.
func twoAlbums(t *testing.T) *convHarness {
	t.Helper()
	h, ft := albumHarness(t)
	for n := 1; n <= 4; n++ {
		u := albumImageUpdate(n, 1000)
		u.Message.MediaGroupID = fmt.Sprintf("alb%d", (n+1)/2)
		h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), u)
	}
	ft.Fire()
	require.Len(t, h.markupBodies, 2)
	return h
}

// Whatever stops a named PDF, the album keeps the name: its button repeats with it, and
// the next prompt proposes it. Once the file is in the chat it is not sent again, and
// there is nothing to name.
func TestNamedPDF_failureKeepsTheName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		fail    func(h *convHarness)
		says    string
		uploads int // in all, the second try included
		named   bool
	}{
		{"download", func(h *convHarness) { h.downloadErr = errors.New("connection reset") }, converter.TextDownloadFailed, 1, false},
		{"PDF creation", func(h *convHarness) { h.serve("img01", []byte("invalid image")) }, "С таким файлом не справлюсь", 1, false},
		{"refused delivery", func(h *convHarness) { h.failDocs = http.StatusBadRequest }, converter.TextSendFailed, 2, false},
		{"no answer", func(h *convHarness) { h.dropDocs = true }, "Не знаю, дошёл ли PDF", 2, false},
		{"delivered, not stored", func(h *convHarness) {
			h.repo.AdmitErrs = map[string]error{"res-uniq-0": errors.New("db down")}
		}, "в документы он не попал", 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, press := offeredAlbum(t, "Отпуск")
			tt.fail(h)

			nameAlbum(t, h, "Маршрут")

			require.Contains(t, lastChoice(t, h), tt.says)
			require.Contains(t, lastChoice(t, h), albumToken.FindString(h.albumMarkup()))
			require.Equal(t, !tt.named, albumNaming.MatchString(lastChoice(t, h)))
			h.downloadErr, h.failDocs, h.dropDocs, h.repo.AdmitErrs = nil, 0, false, nil
			h.serve("img01", h.photo)
			if !tt.named {
				askName(t, h, 5, h.albumMarkup())
				require.Contains(t, lastChoice(t, h), "Сейчас — «Маршрут».")
			}
			press()

			require.Len(t, h.docs, tt.uploads)
			for _, doc := range h.docs {
				require.Equal(t, "Маршрут.pdf", doc.filename)
			}
			pdf, err := h.repo.DocumentByFileUniqueID(t.Context(), docsbottest.TestUserID, fmt.Sprintf("res-uniq-%d", tt.uploads-1))
			require.NoError(t, err)
			require.Equal(t, "Маршрут", pdf.Title)
			require.Equal(t, docsbot.StatusPending, pdf.Status)
			require.Equal(t, 1, converted(h))
		})
	}
}

// With no room for the work, the prompt gives way to the reason and the choice: nobody
// waits for a name any more, and the button makes the PDF under the one given.
func TestNamedPDF_busy(t *testing.T) {
	t.Parallel()
	h := twoAlbums(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	first, second := albumToken.FindString(h.markupBodies[0]), albumToken.FindString(h.markupBodies[1])
	named := false
	h.onDocument = func(*http.Request) { // the first album is being sent
		if !named {
			named = true
			askName(t, h, 6, h.markupBodies[1])
			typeName(t, h, "Маршрут")
		}
	}

	h.bot.ProcessUpdate(ctx, callbackOn(first, 5))

	require.Len(t, h.docs, 1)
	refusal := ""
	for _, edit := range h.editMarkups {
		if strings.HasPrefix(edit, "6:") {
			refusal = edit
		}
	}
	require.Contains(t, refusal, "6:Сейчас много файлов в обработке.")
	require.Contains(t, refusal, second)
	require.Regexp(t, albumNaming, refusal)
	require.Contains(t, refusal, "d:gpk:")

	h.bot.ProcessUpdate(ctx, callbackOn(second, 6))
	require.Len(t, h.docs, 2)
	require.Equal(t, "Маршрут.pdf", h.docs[1].filename)
}

// The prompt for the name comes up while the PDF its button has begun waits for a slot.
// Whatever comes of that PDF, the prompt is over: the next text is a search.
func TestNamedPDF_promptOverTheButton(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		fail  error
		shows string // on the message of the choice
	}{
		{"the PDF fails", errors.New("connection reset"), converter.TextDownloadFailed},
		{"the PDF is made", nil, converter.BtnAlbumEach},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, press := offeredAlbum(t, "Отпуск")
			h.downloadErr = tt.fail
			h.onAnswer = func() { // the button is pressed, its album is not taken yet
				h.onAnswer = nil
				askName(t, h, 5, h.albumMarkup())
				require.Contains(t, lastChoice(t, h), "Сейчас — «Отпуск».")
			}
			press()
			require.Contains(t, lastChoice(t, h), tt.shows)
			docs, downloads, edits := len(h.docs), len(h.downloads), len(h.editMarkups)

			typeName(t, h, "Маршрут")

			require.Contains(t, h.lastText(), "Ничего не нашёл")
			require.Empty(t, h.deleted)
			require.Len(t, h.editMarkups, edits)
			h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), callbackOn(namingCancel(h), 5))
			require.Len(t, h.editMarkups, edits, "a late «Отмена» leaves the message as it is")
			require.Len(t, h.docs, docs)
			require.Len(t, h.downloads, downloads)

			h.downloadErr = nil
			press()
			require.Len(t, h.docs, 1, "made once in all")
			require.Equal(t, "Отпуск.pdf", h.docs[0].filename, "the search did not become the name")
		})
	}
}

// A button refused for want of a slot has begun nothing: the prompt that came up
// meanwhile still waits.
func TestNamedPDF_promptOverTheBusyButton(t *testing.T) {
	t.Parallel()
	h := twoAlbums(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	h.onDocument = func(*http.Request) { // the first album is being sent
		h.onDocument = nil
		h.onAnswer = func() {
			h.onAnswer = nil
			askName(t, h, 6, h.markupBodies[1])
		}
		h.bot.ProcessUpdate(ctx, callbackOn(albumToken.FindString(h.markupBodies[1]), 6))
		require.Contains(t, h.lastText(), "Сейчас много файлов в обработке.")
	}
	h.bot.ProcessUpdate(ctx, callbackOn(albumToken.FindString(h.markupBodies[0]), 5))
	require.Len(t, h.docs, 1)

	typeName(t, h, "Маршрут")

	require.Equal(t, []int{20}, h.deleted)
	require.Len(t, h.docs, 2)
	require.Equal(t, "Маршрут.pdf", h.docs[1].filename)
}

// The name at the same time as the "one PDF" button, or as itself sent once more, makes
// one PDF, whoever is first.
func TestNamedPDF_oneBuildUnderARace(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]func(t *testing.T, h *convHarness, press func()){
		"the button":          func(_ *testing.T, _ *convHarness, press func()) { press() },
		"the same text again": func(t *testing.T, h *convHarness, _ func()) { typeName(t, h, "Маршрут") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for range 5 {
				h, press := offeredAlbum(t, "")
				askName(t, h, 5, h.albumMarkup())

				var wg sync.WaitGroup
				wg.Go(func() { other(t, h, press) })
				wg.Go(func() { typeName(t, h, "Маршрут") })
				wg.Wait()

				require.Len(t, h.docs, 1)
				require.Equal(t, 1, converted(h))
			}
		})
	}
}

// Albums named one after the other each get their own name, and the category of one PDF
// takes the photos of its album only.
func TestNamedPDF_twoAlbumsEachItsOwnName(t *testing.T) {
	t.Parallel()
	h := twoAlbums(t)
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

	askName(t, h, 5, h.markupBodies[0])
	typeName(t, h, "Рим")
	askName(t, h, 6, h.markupBodies[1])
	typeName(t, h, "Милан")

	require.Len(t, h.docs, 2)
	require.Equal(t, []string{"Рим.pdf", "Милан.pdf"}, []string{h.docs[0].filename, h.docs[1].filename})
	require.Equal(t, []string{"img01", "img02", "img03", "img04"}, h.downloads)

	pdf := storedPDF(t, h)
	h.bot.ProcessUpdate(ctx, callbackOn("d:cat:"+string(pdf.ID)+":inbox", 101))

	require.Equal(t, docsbot.CatInbox, h.repo.Docs[pdf.ID].Category)
	require.Equal(t, "Рим", h.repo.Docs[pdf.ID].Title)
	require.Equal(t, map[docsbot.Status]int{docsbot.StatusPending: 2}, photosLeft(h))
	require.Equal(t, docsbot.StatusPending, photo(t, h, 3).Status)
	require.Equal(t, docsbot.StatusPending, photo(t, h, 4).Status)
}

// What Telegram refuses around the prompt does not lose the name: the user's message
// that can't be removed, a hint that is on the message already, a prompt that can't be
// edited any more, where the progress comes in a message of its own. No line of the log
// has what the user typed.
func TestNamedPDF_telegramRefusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		fail  func(h *convHarness)
		typed []string
	}{
		{"the message is not removed", func(h *convHarness) { h.failDelete = "Bad Request: message can't be deleted" }, []string{"Секрет"}},
		{"the same hint again", func(h *convHarness) { h.failEdit = "Bad Request: message is not modified" }, []string{".pdf", ".pdf", "Секрет"}},
		{"the prompt can't be edited", func(h *convHarness) { h.failEdit = "Bad Request: message can't be edited" }, []string{"Секрет"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _ := offeredAlbum(t, "")
			askName(t, h, 5, h.albumMarkup())
			tt.fail(h)

			for _, text := range tt.typed {
				typeName(t, h, text)
			}

			require.Len(t, h.docs, 1)
			require.Equal(t, "Секрет.pdf", h.docs[0].filename)
			require.Equal(t, "Секрет", storedPDF(t, h).Title)
			require.NotContains(t, h.logs.String(), "Секрет")
		})
	}
}
