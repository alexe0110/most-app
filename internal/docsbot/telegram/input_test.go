package telegram_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
)

// inputStep is something the user was asked to type. arm asks for it on message
// 7, reply is what they were asked for, and taken reports whether the bot has
// used the reply for that step.
type inputStep struct {
	name   string
	arm    func(e *feedbackEnv, doc docsbot.DocumentID)
	reply  string
	taken  func(e *feedbackEnv, doc docsbot.DocumentID) bool
	covers string // a part of what the prompt took the place of; "" for a message of its own
}

func inputSteps() []inputStep {
	date := fmt.Sprintf("31.12.%d", serviceToday().Year()+1)
	button := func(data string) func(*feedbackEnv, docsbot.DocumentID) {
		return func(e *feedbackEnv, doc docsbot.DocumentID) { e.send(dataCallback(data + string(doc))) }
	}
	return []inputStep{
		{"rename", button("d:rn:"), "Новое имя",
			func(e *feedbackEnv, doc docsbot.DocumentID) bool {
				return e.repo.Docs[doc].Title == "Новое имя"
			}, "<b>Паспорт</b>"},
		{"expiry date", button("d:rm:"), date,
			func(e *feedbackEnv, _ docsbot.DocumentID) bool {
				return has(e.sent.edits, "Когда напомнить?")
			}, "<b>Паспорт</b>"},
		{"PDF name", func(e *feedbackEnv, _ docsbot.DocumentID) { e.send(dataCallback(pdfNameData(e.sent))) }, "Маршрут",
			func(e *feedbackEnv, _ docsbot.DocumentID) bool { // the PDF can't be made here, but the album keeps its name
				e.send(dataCallback(pdfNameData(e.sent)))
				return has(e.sent.edits, "Сейчас — «Маршрут».")
			}, "Собрать фото в один PDF"},
		{"delete confirmation", func(e *feedbackEnv, _ docsbot.DocumentID) { e.send(dataCallback("d:dd")) }, "УДАЛИТЬ",
			func(e *feedbackEnv, _ docsbot.DocumentID) bool { return len(e.repo.Deleted) > 0 }, ""},
		{"feedback", func(e *feedbackEnv, _ docsbot.DocumentID) { e.send(commandUpdate("feedback")) }, "не работает",
			func(e *feedbackEnv, _ docsbot.DocumentID) bool { return len(e.sent.copies) > 0 }, ""},
	}
}

// newInputEnv has what the steps are about: a document, and an album offered as a PDF.
func newInputEnv(t *testing.T, chat int64) (*feedbackEnv, docsbot.DocumentID) {
	t.Helper()
	e := newFeedbackEnv(t, chat)
	offerAlbum(e, "named")
	return e, seedPassport(e.repo, "Паспорт", "u1").ID
}

// One step waits for the user's text at a time, and turning to anything else ends it.
func TestInput_endedByAnyOtherAction(t *testing.T) {
	press := func(data string) func(*feedbackEnv) {
		return func(e *feedbackEnv) { e.send(dataCallbackMsg(8, data)) }
	}
	command := func(name string) func(*feedbackEnv) {
		return func(e *feedbackEnv) { e.send(commandUpdate(name)) }
	}
	actions := []struct {
		name string
		do   func(*feedbackEnv)
		skip string // the step this action does not end
	}{
		{"/start", command("start"), ""},
		{"/help", command("help"), ""},
		{"/settings", command("settings"), ""},
		{"/list", command("list"), ""},
		{"/export", command("export"), ""},
		{"/convert", command("convert"), ""},
		{"/cancel, unknown", command("cancel"), ""},
		{"unknown command addressed to the bot", command("nonsense@most_bot"), ""},
		// The mode takes the next message; the one after it belongs to nobody.
		{"/feedback and a message", func(e *feedbackEnv) {
			e.send(commandUpdate("feedback"))
			e.send(userMessage(55, "привет"))
			e.sent.copies = nil
		}, ""},
		{"feedback button and its cancel", func(e *feedbackEnv) {
			e.send(dataCallbackMsg(8, "d:fb:s"))
			e.send(dataCallbackMsg(sentMessageID, "d:fbx"))
		}, ""},
		{"file", func(e *feedbackEnv) { e.send(pdfUpdate("f9", "u9")) }, "feedback"}, // the file is feedback then
		{"part of an album", func(e *feedbackEnv) { e.send(userPhoto(60, "alb", "")) }, "feedback"},
		{"list button", press("d:lb"), ""},
		{"settings button", press("d:st"), ""},
		{"help button", press("d:h"), ""},
		{"page number", press("d:noop"), ""},
		{"export from the settings", press("d:exp:s"), ""},
		{"category of a new file", press("d:cat:missing:work"), ""},
		{"one PDF of an album", press("conv:alb:0123456789abcdef"), ""},
		{"button of the old converter", press("conv:compress"), ""},
		{"unknown button", press("d:zzz"), ""},
	}
	for _, step := range inputSteps() {
		for _, action := range actions {
			if action.skip == step.name {
				continue
			}
			t.Run(step.name+", "+action.name, func(t *testing.T) {
				e, doc := newInputEnv(t, feedbackChat)
				step.arm(e, doc)
				e.sent.edits, e.sent.editIDs = nil, nil

				action.do(e)
				if step.covers != "" {
					require.Contains(t, e.sent.editIDs, 7, "the prompt is what it was")
					require.True(t, has(e.sent.edits, step.covers), "%q", e.sent.edits)
				}
				e.send(textUpdateID(56, step.reply))

				require.False(t, step.taken(e, doc))
				require.Contains(t, e.repo.Docs, doc)
				require.Equal(t, "Паспорт", e.repo.Docs[doc].Title)
				if step.reply == "УДАЛИТЬ" {
					require.Equal(t, telegram.TextDeleteNotAsked, last(e.texts()))
				}
			})
		}
	}
}

// The step itself still works, and what belongs to it does not end it.
func TestInput_keptByItsOwnButtons(t *testing.T) {
	own := map[string]func(*feedbackEnv, docsbot.DocumentID){
		"export under the delete prompt": func(e *feedbackEnv, _ docsbot.DocumentID) { e.send(dataCallbackMsg(sentMessageID, "d:exp")) },
		"unsupported media":              func(e *feedbackEnv, _ docsbot.DocumentID) { e.send(userVoice(60, "")) },
		"nothing":                        func(*feedbackEnv, docsbot.DocumentID) {},
	}
	for _, step := range inputSteps() {
		for name, do := range own {
			if name == "export under the delete prompt" && step.name != "delete confirmation" {
				continue
			}
			t.Run(step.name+", "+name, func(t *testing.T) {
				e, doc := newInputEnv(t, feedbackChat)
				step.arm(e, doc)

				do(e, doc)
				e.send(textUpdateID(56, step.reply))

				require.True(t, step.taken(e, doc), "texts %q, edits %q", e.texts(), e.sent.edits)
			})
		}
	}
}

// Starting another step leaves only that one waiting: its reply is taken by it, and
// a reply to the step before is never taken for that step. Feedback takes any text.
func TestInput_replacedByTheNextStep(t *testing.T) {
	for _, before := range inputSteps() {
		for _, after := range inputSteps() {
			if before.name == after.name {
				continue
			}
			for _, reply := range []string{before.reply, after.reply} {
				t.Run(before.name+" then "+after.name+", "+reply, func(t *testing.T) {
					e, doc := newInputEnv(t, feedbackChat)
					before.arm(e, doc)
					after.arm(e, doc)
					e.sent.edits = nil

					e.send(textUpdateID(56, reply))

					require.False(t, before.taken(e, doc))
					require.Equal(t, reply == after.reply || after.name == "feedback", after.taken(e, doc), "texts %q, edits %q", e.texts(), e.sent.edits)
				})
			}
		}
	}
}

// «Отмена» left under an earlier prompt never hands the text to another step. A title
// or a date asked for since goes on waiting only past the cancel of another title, and
// so does the name of a PDF.
func TestInput_cancelOfAnEarlierPrompt(t *testing.T) {
	typed := []string{"rename", "expiry date", "PDF name"}
	cancels := []struct {
		name  string
		data  func(e *feedbackEnv, doc docsbot.DocumentID) string
		keeps []string // the steps that go on waiting
	}{
		{"rename", func(_ *feedbackEnv, doc docsbot.DocumentID) string { return "d:rnc:" + string(doc) }, typed},
		{"PDF name", func(e *feedbackEnv, _ docsbot.DocumentID) string { return pdfNameCancelData(e.sent) }, typed},
		{"delete data", func(*feedbackEnv, docsbot.DocumentID) string { return "d:ddn" }, nil},
		{"feedback", func(*feedbackEnv, docsbot.DocumentID) string { return "d:fbx" }, nil},
	}
	for _, step := range inputSteps() {
		for _, cancel := range cancels {
			t.Run(step.name+", "+cancel.name, func(t *testing.T) {
				e, doc := newInputEnv(t, feedbackChat)
				step.arm(e, doc)

				for range 2 { // a double tap
					e.send(dataCallbackMsg(8, cancel.data(e, doc)))
				}
				e.sent.edits = nil
				e.send(textUpdateID(56, step.reply))

				require.Equal(t, slices.Contains(cancel.keeps, step.name), step.taken(e, doc),
					"texts %q, edits %q", e.texts(), e.sent.edits)
			})
		}
	}
}

// A process that starts anew remembers no step: the reply is a search, or for the
// deletion the answer that no confirmation waits for it.
func TestInput_lostOnRestart(t *testing.T) {
	for _, step := range inputSteps() {
		t.Run(step.name, func(t *testing.T) {
			e, doc := newInputEnv(t, feedbackChat)
			step.arm(e, doc)

			e.sent.resetDialogs()
			e.send(textUpdateID(56, step.reply))

			if step.reply == "УДАЛИТЬ" {
				require.Equal(t, telegram.TextDeleteNotAsked, last(e.texts()))
			} else {
				require.Contains(t, last(e.texts()), "Ничего не нашёл")
			}
			require.False(t, step.taken(e, doc))
			require.Equal(t, "Паспорт", e.repo.Docs[doc].Title)
		})
	}
}

// A prompt that replaced the delete confirmation does not take its word: neither a
// deletion nor a document or a PDF called «УДАЛИТЬ». The prompt goes on waiting.
func TestInput_deleteWordIsNotAReplyToAnotherPrompt(t *testing.T) {
	for _, step := range inputSteps()[:3] {
		t.Run(step.name, func(t *testing.T) {
			e, doc := newInputEnv(t, feedbackChat)
			e.send(dataCallback("d:dd"))
			step.arm(e, doc)

			e.send(textUpdateID(56, " удалить"))
			require.Equal(t, telegram.TextDeleteNotAsked, last(e.texts()))
			require.Empty(t, e.repo.Deleted)
			require.Equal(t, "Паспорт", e.repo.Docs[doc].Title)

			e.send(textUpdateID(57, step.reply))
			require.True(t, step.taken(e, doc))
		})
	}
}

// With no feedback chat /feedback arms nothing, but it is a command like the others.
func TestInput_endedByFeedbackThatIsOff(t *testing.T) {
	for _, step := range inputSteps()[:4] {
		t.Run(step.name, func(t *testing.T) {
			e, doc := newInputEnv(t, 0)
			step.arm(e, doc)

			e.send(commandUpdate("feedback"))
			require.Equal(t, telegram.TextFeedbackUnavailable, last(e.texts()))
			e.send(textUpdateID(56, step.reply))

			require.False(t, step.taken(e, doc))
		})
	}
}

// Every result message pages the query it answers, whatever was searched for since.
func TestSearch_pagesOfTwoSearchesDoNotMix(t *testing.T) {
	e := newFeedbackEnv(t, feedbackChat)
	e.sent.ownIDs = true
	for i := range 11 {
		seedPassport(e.repo, fmt.Sprintf("Договор %02d", i), fmt.Sprintf("d%d", i))
		seedPassport(e.repo, fmt.Sprintf("Счёт %02d", i), fmt.Sprintf("s%d", i))
	}
	for _, query := range []string{"договор", "счёт", "   "} {
		e.send(textUpdate(query))
	}
	page := func(u *models.Update) string {
		t.Helper()
		e.send(u)
		return last(e.sent.editMarkups)
	}

	for range 2 {
		first := page(dataCallbackMsg(sentMessageID, "d:sb:2"))
		require.Contains(t, first, "Договор")
		require.NotContains(t, first, "Счёт")
		second := page(dataCallbackMsg(sentMessageID+1, "d:sb:2"))
		require.Contains(t, second, "Счёт")
		require.NotContains(t, second, "Договор")
	}

	e.sent.resetDialogs()
	e.send(textUpdate("счёт"))
	require.Contains(t, page(dataCallbackMsg(sentMessageID, "d:sb:2")), "d:lc:", "a forgotten query shows the catalog, not the results of another one")
}
