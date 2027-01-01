package converter_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

const (
	progressText = "⏳ Обрабатываю…"
	busyText     = "Сейчас много файлов в обработке."
)

// act is an update of the test user.
func act(t *testing.T, h *convHarness, u *models.Update) {
	t.Helper()
	h.bot.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), u)
}

// takeTurn gives the user other work to do, so that a PDF gets no slot. The returned
// func ends that work.
func takeTurn(t *testing.T, h *convHarness) func() {
	t.Helper()
	turn, err := h.media.Reserve(t.Context(), docsbottest.TestUserID, admission.Single)
	require.NoError(t, err)
	return turn.Cancel
}

// A name once given is not taken back: while its PDF waits for a slot there is nothing to
// press, and an «Отмена» that comes late changes nothing.
func TestNamedPDF_nothingToPressWhileItWaits(t *testing.T) {
	t.Parallel()
	h, _ := offeredAlbum(t, "")
	askName(t, h, 5, h.albumMarkup())
	waited := false
	h.onAcquire = func() {
		waited = true
		require.Equal(t, "5:"+progressText+`|{"inline_keyboard":[]}`, lastChoice(t, h))
		shown := len(h.editMarkups)
		act(t, h, onOffer(namingCancel(h))) // tapped before the button was gone
		act(t, h, callbackOn(namingCancel(h), 5))
		require.Len(t, h.editMarkups, shown)
	}

	typeName(t, h, "Маршрут")

	require.True(t, waited)
	require.Len(t, h.docs, 1)
	require.Equal(t, "Маршрут.pdf", h.docs[0].filename)
	require.Contains(t, lastChoice(t, h), converter.TextPDFReady)
	require.Equal(t, 1, strings.Count(strings.Join(h.editMarkups, "\n"), progressText), "shown once")
}

// A PDF refused for want of a slot leaves no prompt waiting, whatever was pressed
// meanwhile on an old copy of the message: a text is a search until the name is asked
// for again.
func TestNamedPDF_refusalEndsThePrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		meanwhile func(t *testing.T, h *convHarness)
	}{
		{"nothing pressed", func(*testing.T, *convHarness) {}},
		{"asked again", func(t *testing.T, h *convHarness) { askName(t, h, 5, h.albumMarkup()) }},
		{"«Отмена», then asked again", func(t *testing.T, h *convHarness) {
			act(t, h, onOffer(namingCancel(h)))
			askName(t, h, 5, h.albumMarkup())
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, _ := offeredAlbum(t, "")
			askName(t, h, 5, h.albumMarkup())
			endTurn := func() {}
			h.onAcquire = func() {
				tt.meanwhile(t, h)
				endTurn = takeTurn(t, h)
			}

			typeName(t, h, "Рим")

			endTurn()
			refusal := lastChoice(t, h)
			require.Contains(t, refusal, busyText)
			require.Contains(t, refusal, albumToken.FindString(h.albumMarkup()))
			require.Regexp(t, albumNaming, refusal)
			typeName(t, h, "Милан")
			require.Contains(t, h.lastText(), "Ничего не нашёл")
			require.Equal(t, []int{20}, h.deleted, "the name only")
			require.Equal(t, refusal, lastChoice(t, h))
			require.Empty(t, h.docs)

			askName(t, h, 5, h.albumMarkup())
			require.Contains(t, lastChoice(t, h), "Сейчас — «Рим».")
			typeName(t, h, "Маршрут")
			require.Len(t, h.docs, 1)
			require.Equal(t, "Маршрут.pdf", h.docs[0].filename)
		})
	}
}

// When the prompt can't be edited, the progress is a message of its own, and what came of
// the PDF is told there.
func TestNamedPDF_outcomeOnTheMessageOfTheProgress(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		busy  bool
		shows string
	}{
		"made":    {false, converter.TextPDFReady},
		"no slot": {true, busyText},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, _ := offeredAlbum(t, "")
			askName(t, h, 5, h.albumMarkup())
			h.failEdit = "Bad Request: message can't be edited"
			progress := 0
			h.onAcquire = func() {
				h.failEdit = ""
				require.Equal(t, progressText, h.lastText())
				progress = h.nextMsg
				if tt.busy {
					takeTurn(t, h)
				}
			}

			typeName(t, h, "Маршрут")

			require.NotZero(t, progress)
			outcome := h.editMarkups[len(h.editMarkups)-1]
			require.True(t, strings.HasPrefix(outcome, fmt.Sprintf("%d:%s", progress, tt.shows)), outcome)
		})
	}
}

// The prompt comes up while the PDF of the button waits for a slot, and then the message
// is that PDF's. What ends the prompt later leaves the progress, the result and the reason
// of a failure on the screen.
func TestNamedPDF_endedPromptLeavesTheMessageToTheBuild(t *testing.T) {
	t.Parallel()
	chat, from := models.Chat{ID: testChat, Type: models.ChatTypePrivate}, &models.User{ID: testUser}
	actions := map[string]func(h *convHarness) *models.Update{
		"/list": func(*convHarness) *models.Update {
			return &models.Update{Message: &models.Message{ID: 30, From: from, Chat: chat, Text: "/list",
				Entities: []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: len("/list")}}}}
		},
		"a file": func(*convHarness) *models.Update {
			return &models.Update{Message: &models.Message{ID: 30, From: from, Chat: chat,
				Document: &models.Document{FileID: "pdf", FileUniqueID: "updf", MimeType: "application/pdf"}}}
		},
		"a button of another message": func(*convHarness) *models.Update { return callbackOn("d:lb", 8) },
		"«Отмена» that is gone":       func(h *convHarness) *models.Update { return callbackOn(namingCancel(h), 5) },
	}
	outcomes := []struct {
		name    string
		fail    error
		running bool // the action comes while the PDF is being sent
		shows   string
	}{
		{"made", nil, false, converter.TextPDFReady},
		{"failed", errors.New("connection reset"), false, converter.TextDownloadFailed},
		{"still running", nil, true, converter.TextPDFReady},
	}
	for action, update := range actions {
		for _, tt := range outcomes {
			t.Run(action+", "+tt.name, func(t *testing.T) {
				t.Parallel()
				h, press := offeredAlbum(t, "")
				h.downloadErr = tt.fail
				h.onAcquire = func() { askName(t, h, 5, h.albumMarkup()) }
				if tt.running {
					h.onDocument = func(*http.Request) { act(t, h, update(h)) }
				}

				press()
				if !tt.running {
					act(t, h, update(h))
				}

				var shown []string // on the message of the choice
				for _, edit := range h.editMarkups {
					if text, ok := strings.CutPrefix(edit, "5:"); ok {
						shown = append(shown, text)
					}
				}
				require.Len(t, shown, 3, "%q", shown)
				require.Contains(t, shown[0], "Как назвать PDF?")
				require.Equal(t, progressText+`|{"inline_keyboard":[]}`, shown[1], "no «Отмена» under it")
				require.Contains(t, shown[2], tt.shows)
				typeName(t, h, "Маршрут")
				require.Contains(t, h.lastText(), "Ничего не нашёл")
				require.Empty(t, h.deleted)
			})
		}
	}
}
