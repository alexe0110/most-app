package telegram_test

import (
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/docsbot/telegram/converter"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// offerAlbum sends an album of two photos, which the bot offers to make a PDF of.
func offerAlbum(e *feedbackEnv, group string) {
	for _, uid := range []string{"1", "2"} {
		e.send(albumPhoto(group, group+uid))
	}
	e.timer.Fire()
}

var pdfNameButton = regexp.MustCompile(`d:pn:[^"]+`)

// pdfNameData is the data of «Задать имя PDF» of the album offered first.
func pdfNameData(sent *capture) string {
	return pdfNameButton.FindString(strings.Join(sent.snapshot(&sent.markups), "\n"))
}

// pdfNameCancelData is the data of «Отмена» under the prompt it opens.
func pdfNameCancelData(sent *capture) string {
	return strings.Replace(pdfNameData(sent), "d:pn:", "d:pnc:", 1)
}

const working = "⏳ Обрабатываю…" // the PDF is being made

// The prompt takes the place of the question about the album, with the title the PDF
// would get, and «Отмена» puts the question back as it was.
func TestPDFName_promptAndCancel(t *testing.T) {
	tests := []struct{ name, caption, proposed string }{
		{"a caption, escaped once", "Отпуск <b>&", "Отпуск &lt;b&gt;&amp;"},
		{"no caption", "", "Скан " + serviceToday().Format("02.01.2006")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFeedbackEnv(t, feedbackChat)
			seedPassport(e.repo, "Паспорт", "saved") // the question tells of it
			for _, u := range []*models.Update{captioned(albumPhoto("alb", "p1"), tt.caption), albumPhoto("alb", "p2"), albumPhoto("alb", "saved")} {
				e.send(u)
			}
			e.timer.Fire()

			e.send(dataCallback(pdfNameData(e.sent)))

			require.Equal(t, []string{fmt.Sprintf(telegram.TextPDFNamePrompt, tt.proposed, docsbot.MaxTitleRunes)}, e.sent.edits)
			cancel := cancelData(t, e.sent.editMarkups[0])
			require.Equal(t, pdfNameCancelData(e.sent), cancel)

			e.send(onPicker(dataCallback(cancel)))
			require.Equal(t, e.texts(), e.sent.edits[1:], "the question as it was sent")
			require.Equal(t, e.sent.markups, e.sent.editMarkups[1:], "with its buttons")
			require.Equal(t, []int{7, 7}, e.sent.editIDs)

			e.send(dataCallback(cancel))
			require.Len(t, e.sent.edits, 2, "the message has lost the button: what it shows now stays")
			e.send(onPicker(dataCallback(cancel)))
			require.Equal(t, e.sent.edits[1], last(e.sent.edits), "a double tap")

			e.send(textUpdateID(56, "Маршрут"))
			require.Contains(t, last(e.texts()), "Ничего не нашёл", "nobody waits for a name")
			require.Empty(t, e.sent.deleteIDs)
		})
	}
}

// An unusable name is told about in the prompt, which goes on waiting. Then one text is
// the name, and the next one is a search.
func TestPDFName_answers(t *testing.T) {
	long := strings.Repeat("я", docsbot.MaxTitleRunes)
	tests := []struct{ name, text, hint string }{
		{"blank", " \n\u200b ", "Название пустое"},
		{"only the extension", ".pdf", "Название пустое"},
		{"too long", long + "я", "слишком длинное"},
		{"usable at once", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFeedbackEnv(t, feedbackChat)
			offerAlbum(e, "alb")
			e.send(dataCallback(pdfNameData(e.sent)))
			var deleted []int
			if tt.text != "" {
				e.send(textUpdateID(55, tt.text))
				deleted = append(deleted, 55)
				require.Contains(t, last(e.sent.edits), tt.hint)
				require.Equal(t, pdfNameCancelData(e.sent), cancelData(t, last(e.sent.editMarkups)))
				require.False(t, has(e.sent.edits, working))
			}

			for id := 56; id <= 57; id++ {
				e.send(textUpdateID(id, long+".pdf"))
			}

			require.Equal(t, append(deleted, 56), e.sent.deleteIDs, "the name is removed, the search stays")
			require.Equal(t, 1, strings.Count(strings.Join(e.sent.edits, "\n"), working), "one PDF is begun")
			require.Equal(t, slices.Repeat([]int{7}, len(e.sent.editIDs)), e.sent.editIDs, "all of it in one message")
			require.Contains(t, last(e.texts()), "Ничего не нашёл")
		})
	}
}

// Of two albums only the one asked about last waits for a name; the other has its
// question back and can still be named.
func TestPDFName_twoAlbums(t *testing.T) {
	e := newFeedbackEnv(t, feedbackChat)
	offerAlbum(e, "a")
	offerAlbum(e, "b")
	first, second := pdfNameButton.FindString(e.sent.markups[0]), pdfNameButton.FindString(e.sent.markups[1])
	e.send(dataCallbackMsg(7, first))
	e.sent.edits, e.sent.editIDs, e.sent.editMarkups = nil, nil, nil

	e.send(dataCallbackMsg(8, second))

	require.Equal(t, []int{7, 8}, e.sent.editIDs)
	require.Equal(t, e.sent.texts[0], e.sent.edits[0])
	require.Equal(t, e.sent.markups[0], e.sent.editMarkups[0])
	e.send(textUpdateID(56, "Маршрут"))
	require.NotContains(t, e.sent.editIDs[1:], 7, "the first album is left alone")

	e.send(dataCallbackMsg(7, first))
	require.Contains(t, last(e.sent.edits), "Сейчас — «Скан ")
	e.send(dataCallbackMsg(8, second))
	require.Contains(t, last(e.sent.edits), "Сейчас — «Маршрут».")
}

// A button of the choice pressed on a copy of the message from before the prompt ends
// the prompt: the text that follows is a search.
func TestPDFName_choiceButtonWhileThePromptWaits(t *testing.T) {
	tests := []struct {
		name   string
		button *regexp.Regexp
	}{
		{"one by one", regexp.MustCompile(`d:gpk:[^"]+`)},
		{"one PDF", regexp.MustCompile(`conv:alb:[0-9a-f]+`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFeedbackEnv(t, feedbackChat)
			offerAlbum(e, "alb")
			e.send(dataCallback(pdfNameData(e.sent)))

			e.send(dataCallback(tt.button.FindString(e.sent.markups[0])))
			shown := len(e.sent.edits)
			e.send(textUpdateID(56, "Маршрут"))

			require.Contains(t, last(e.texts()), "Ничего не нашёл")
			require.Empty(t, e.sent.deleteIDs)
			require.Len(t, e.sent.edits, shown)
		})
	}
}

// A prompt older than its TTL takes no name. Its «Отмена» still puts the question back:
// the album lives longer than the prompt.
func TestPDFName_promptExpired(t *testing.T) {
	now := time.Now()
	ft := &docsbottest.FakeTimer{}
	b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{},
		telegram.WithRenames(telegram.NewRenamesAt(func() time.Time { return now })), telegram.WithAlbumTimer(ft.After))
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	for _, uid := range []string{"p1", "p2"} {
		b.ProcessUpdate(ctx, albumPhoto("alb", uid))
	}
	ft.Fire()
	b.ProcessUpdate(ctx, dataCallback(pdfNameData(sent)))
	now = now.Add(5*time.Minute + time.Second)

	b.ProcessUpdate(ctx, textUpdateID(56, "Маршрут"))
	require.Contains(t, last(sent.texts), "Ничего не нашёл")
	require.Empty(t, sent.deleteIDs)
	require.Len(t, sent.edits, 1)

	b.ProcessUpdate(ctx, onPicker(dataCallback(pdfNameCancelData(sent))))
	require.Equal(t, sent.texts[0], last(sent.edits))
	require.Equal(t, sent.markups[0], last(sent.editMarkups))
}

// What another person presses or types has nothing to do with the prompt.
func TestPDFName_anotherPerson(t *testing.T) {
	e := newFeedbackEnv(t, feedbackChat)
	offerAlbum(e, "alb")
	stranger := func(u *models.Update) *models.Update {
		if u.Message != nil {
			u.Message.From.ID = 101
		} else {
			u.CallbackQuery.From.ID = 101
		}
		return u
	}
	e.send(dataCallback(pdfNameData(e.sent)))

	e.send(stranger(dataCallback(pdfNameData(e.sent))))
	require.Equal(t, converter.TextAlbumOld, last(e.texts()))
	e.send(stranger(dataCallback(pdfNameCancelData(e.sent))))
	e.send(stranger(textUpdateID(55, "Маршрут")))

	require.Contains(t, last(e.texts()), "Ничего не нашёл")
	require.Len(t, e.sent.edits, 1, "the prompt still waits")
	e.send(textUpdateID(56, "Маршрут"))
	require.Equal(t, working, e.sent.edits[1])
}

// The album is forgotten while the prompt waits. A text is a search then, and neither it
// nor any other action touches the prompt. Its «Отмена» still works: it leaves a way to
// save the photos one by one.
func TestPDFName_albumForgotten(t *testing.T) {
	tests := []struct {
		name string
		next *models.Update
		says string // in a message of its own
	}{
		{"a name", textUpdateID(56, "Маршрут"), "Ничего не нашёл"},
		{"an unusable name", textUpdateID(56, ".pdf"), "Ничего не нашёл"},
		{"a command", commandUpdate("list"), "Пока нет документов"},
		{"a button of another message", dataCallbackMsg(8, "d:lb"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prompts := telegram.NewRenames()
			ft := &docsbottest.FakeTimer{}
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			asking, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithRenames(prompts), telegram.WithAlbumTimer(ft.After))
			for _, uid := range []string{"p1", "p2"} {
				asking.ProcessUpdate(ctx, albumPhoto("alb", uid))
			}
			ft.Fire()
			asking.ProcessUpdate(ctx, dataCallback(pdfNameData(sent)))
			photo, cancel := strings.Split(pdfNameData(sent), ":")[2], onPicker(dataCallback(pdfNameCancelData(sent)))
			// The same prompts, and a converter that has never seen the album.
			b, sent, _ := newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{}, telegram.WithRenames(prompts))

			b.ProcessUpdate(ctx, tt.next)
			if tt.says != "" {
				require.Contains(t, last(sent.texts), tt.says)
			}
			require.NotContains(t, sent.editIDs, 7)
			require.Empty(t, sent.deleteIDs)

			b.ProcessUpdate(ctx, cancel)
			require.Equal(t, 7, sent.editIDs[len(sent.editIDs)-1])
			require.Equal(t, converter.TextAlbumOld, last(sent.edits))
			require.Equal(t, []string{converter.BtnAlbumEach}, telegram.Labels(t, last(sent.editMarkups)))
			require.Contains(t, last(sent.editMarkups), `"d:gpk:`+photo+`"`)
		})
	}
}

// Data no button has does nothing.
func TestPDFName_garbledData(t *testing.T) {
	for _, data := range []string{"d:pn", "d:pn:", "d:pn:doc", "d:pn:doc:", "d:pn::token", "d:pn:doc:token:more", "d:pnc", "d:pnc:doc", "d:pnc:doc:"} {
		t.Run(data, func(t *testing.T) {
			b, sent, _ := newBot(t)

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), onPicker(dataCallback(data)))

			require.Empty(t, sent.edits)
			require.Empty(t, sent.texts)
			require.Len(t, sent.answers, 1, "the button does not spin")
		})
	}
}
