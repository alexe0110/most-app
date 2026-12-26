package telegram_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

const toolsGone = "Эта кнопка больше не работает. Преобразовать файл можно здесь — /convert"

func newToolsBot(t *testing.T, tools string) (*bot.Bot, *capture, *docsbottest.FakeRepo) {
	t.Helper()
	return newBotOpts(t, slog.New(slog.DiscardHandler), docsbottest.FakeStorage{},
		telegram.WithToolsBot(tools), telegram.WithBotUsername("most_files_bot"), telegram.WithFeedbackChat(500))
}

// pdfUpdate is a PDF that user 100 sends.
func pdfUpdate(id, uniqueID string) *models.Update {
	u := textUpdate("")
	u.Message.Document = &models.Document{FileID: id, FileUniqueID: uniqueID, FileName: "a.pdf", MimeType: "application/pdf"}
	return u
}

// links are the addresses of the buttons of a sent keyboard.
func links(t *testing.T, markup string) []string {
	t.Helper()
	var kb models.InlineKeyboardMarkup
	require.NoError(t, json.Unmarshal([]byte(markup), &kb))
	var out []string
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			if btn.URL != "" {
				out = append(out, btn.URL)
			}
		}
	}
	return out
}

func requireOffer(t *testing.T, text, markup, back string) {
	t.Helper()
	for _, s := range []string{"отдельный бот", "сами не переходят", "/convert здесь тоже работает", "«Прислать файл»"} {
		require.Contains(t, text, s)
	}
	require.Equal(t, []string{"Фото", "PDF", "Метаданные", "Назад"}, telegram.Labels(t, markup))
	require.Equal(t, []string{
		"https://t.me/most_tools_dev_bot?start=files_photo", "https://t.me/most_tools_dev_bot?start=files_pdf",
		"https://t.me/most_tools_dev_bot?start=files_meta",
	}, links(t, markup))
	require.Equal(t, back, last(buttonDatas(t, markup)))
}

// From /convert the offer is a message of its own: the dialogue above it goes on, and
// the way back leaves it alone on the screen.
func TestTools_fromConvert(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	b.ProcessUpdate(ctx, commandUpdate("convert"))
	require.Equal(t, []string{"conv:pdf", "conv:compress", "conv:pdfops", "d:tl:convert"}, buttonDatas(t, sent.markups[0]))

	b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:tl:convert"))

	require.Len(t, sent.texts, 2)
	requireOffer(t, sent.texts[1], sent.markups[1], "d:tlx")
	require.Empty(t, sent.edits)
	require.Empty(t, sent.markupEdits, "the buttons of the dialogue stay")
	require.Equal(t, []docsbot.Event{{User: docsbottest.TestUserID, Name: docsbot.EventToolsOffer, Props: docsbot.EventProps{Entry: docsbot.ToolsFromConvert}}}, repo.Events)

	b.ProcessUpdate(ctx, dataCallbackMsg(900, "d:tlx"))
	require.Equal(t, []int{900}, sent.deleteIDs)
	b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "conv:pdf"))
	require.Contains(t, last(sent.edits), "Пришли фото — по одному или альбомом.", "the dialogue goes on")
	require.Len(t, repo.Events, 1, "one event for one tap")
}

// In the help the offer takes the place of the topic and leads back to it.
func TestTools_fromHelp(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	b.ProcessUpdate(ctx, dataCallback("d:h:pdf"))
	require.Equal(t, []string{"d:tl:help", "d:h"}, buttonDatas(t, sent.editMarkups[0]))

	b.ProcessUpdate(ctx, dataCallback("d:tl:help"))

	require.Empty(t, sent.texts)
	require.Equal(t, []int{7, 7}, sent.editIDs)
	requireOffer(t, sent.edits[1], sent.editMarkups[1], "d:h:pdf")
	require.Equal(t, []docsbot.Event{{User: docsbottest.TestUserID, Name: docsbot.EventToolsOffer, Props: docsbot.EventProps{Entry: docsbot.ToolsFromHelp}}}, repo.Events)
}

// A press that shows no offer records none, and names a way that works.
func TestTools_nothingToShow(t *testing.T) {
	const refused = `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`
	tests := []struct {
		name  string
		tools string
		press *models.Update
		fault string // of the API
		toast string
	}{
		{name: "not configured any more, from /convert", press: dataCallback("d:tl:convert"), toast: toolsGone},
		{name: "not configured any more, from the help", press: dataCallback("d:tl:help"), toast: toolsGone},
		{name: "the message is too old", tools: "most_tools_dev_bot", press: inaccessible(dataCallback("d:tl:help")), toast: toolsGone},
		{name: "an unknown screen", tools: "most_tools_dev_bot", press: dataCallback("d:tl:card"), toast: toolsGone},
		{name: "no screen", tools: "most_tools_dev_bot", press: dataCallback("d:tl"), toast: toolsGone},
		{name: "Telegram refused the message", tools: "most_tools_dev_bot", press: dataCallback("d:tl:convert"), fault: refused},
		{name: "Telegram refused the edit", tools: "most_tools_dev_bot", press: dataCallback("d:tl:help"), fault: refused},
		{name: "a screen with more after it", tools: "most_tools_dev_bot", press: dataCallback("d:tl:help\x00"), toast: toolsGone},
		{name: "a screen in capitals", tools: "most_tools_dev_bot", press: dataCallback("d:tl:HELP"), toast: toolsGone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, sent, repo := newToolsBot(t, tt.tools)
			if tt.fault != "" {
				sent.script(tt.fault)
			}

			b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), tt.press)

			require.Empty(t, sent.texts)
			require.Empty(t, sent.edits)
			require.Equal(t, []string{tt.toast}, sent.answers, "the button is answered once")
			require.Empty(t, repo.Events)
		})
	}
}

func TestTools_eventFailureChangesNothing(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	repo.EventsErr = errors.New("db down")

	b.ProcessUpdate(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), dataCallback("d:tl:convert"))

	require.Len(t, sent.texts, 1)
	require.Equal(t, []string{""}, sent.answers)
}

// The offer is made on two screens and nowhere else; with no bot to offer, on none.
func TestTools_offeredOnlyWhereItBelongs(t *testing.T) {
	presses := []string{"d:h", "d:h:exp", "d:h:cloud", "d:h:chats", "d:st", "d:st:c", "d:st:d", "d:st:i", "d:lb", "d:lc:passport:1", "d:rmu", "d:dd", "d:dca",
		"d:oc:%s", "d:m:%s", "d:del:%s", "d:chc:%s", "d:rm:%s", "d:cat:missing:other", "conv:doc:%s"}
	for _, tools := range []string{"", "most_tools_dev_bot"} {
		t.Run("configured: "+tools, func(t *testing.T) {
			b, sent, repo := newToolsBot(t, tools)
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			doc := seedPassport(repo, "Паспорт", "u1")

			for _, cmd := range []string{"start", "help", "settings", "list", "feedback", "cancel", "unknown"} {
				b.ProcessUpdate(ctx, commandUpdate(cmd))
			}
			b.ProcessUpdate(ctx, startUpdate("ad_1"))
			b.ProcessUpdate(ctx, startUpdate("tools_save"))
			b.ProcessUpdate(ctx, textUpdate("паспорт"))
			b.ProcessUpdate(ctx, pdfUpdate("f9", "u9"))
			for _, data := range presses {
				b.ProcessUpdate(ctx, dataCallback(strings.ReplaceAll(data, "%s", string(doc.ID))))
			}
			all := strings.Join(append(append([]string(nil), sent.markups...), sent.editMarkups...), "\n")
			require.Contains(t, all, "d:h:pdf", "the screens were shown")
			require.NotContains(t, all, "d:tl")
			require.NotContains(t, all, "most_tools_dev_bot")

			b.ProcessUpdate(ctx, commandUpdate("convert"))
			b.ProcessUpdate(ctx, dataCallback("d:h:pdf"))
			wantConvert, wantHelp := []string{"conv:pdf", "conv:compress", "conv:pdfops"}, []string{"d:h"}
			if tools != "" {
				wantConvert, wantHelp = append(wantConvert, "d:tl:convert"), []string{"d:tl:help", "d:h"}
			}
			require.Equal(t, wantConvert, buttonDatas(t, last(sent.markups)))
			require.Equal(t, wantHelp, buttonDatas(t, last(sent.editMarkups)))
		})
	}
}

// A result of the other bot is a file like any other: forwarded here it comes with ids
// of its own and with its origin, and gets its category the usual way. A dialogue of
// /convert, where the user may have come from, does not take it.
func TestTools_resultComesBack(t *testing.T) {
	for _, dialogue := range []bool{false, true} {
		name := "nothing open"
		if dialogue {
			name = "a /convert dialogue is open"
		}
		t.Run(name, func(t *testing.T) {
			b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			seedPassport(repo, "Паспорт", "u1") // the original, whose ids the result does not share
			if dialogue {
				b.ProcessUpdate(ctx, commandUpdate("convert"))
			}

			b.ProcessUpdate(ctx, startUpdate("tools_save"))
			require.Contains(t, last(sent.texts), "Перешли готовый файл из чата с Most Tools")
			require.Equal(t, dialogue, strings.Contains(last(sent.texts), "Из конвертера вышел"))
			require.Equal(t, dialogue, len(sent.markupEdits) == 1, "the dead buttons are gone")

			file := pdfUpdate("result-id", "result-unique")
			file.Message.ForwardOrigin = &models.MessageOrigin{Type: models.MessageOriginTypeUser,
				MessageOriginUser: &models.MessageOriginUser{SenderUser: models.User{ID: 42, IsBot: true, Username: "most_tools_dev_bot"}}}
			b.ProcessUpdate(ctx, file)

			require.Contains(t, last(sent.texts), "Куда сохранить документ?")
			require.Len(t, repo.Docs, 2)
			for id, doc := range repo.Docs {
				if doc.TgFileUniqueID != "result-unique" {
					continue
				}
				require.Equal(t, "result-id", doc.TgFileID)
				b.ProcessUpdate(ctx, dataCallback("d:cat:"+string(id)+":other"))
				require.Equal(t, docsbot.StatusSaved, repo.Docs[id].Status)
				require.Equal(t, docsbot.CatOther, repo.Docs[id].Category)
			}
		})
	}
}

// The bot does not tell two taps apart: each shows the offer and counts as an
// opening, also when the second edit changes nothing.
func TestTools_doubleTap(t *testing.T) {
	const same = `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`
	for _, entry := range []docsbot.EventEntry{docsbot.ToolsFromConvert, docsbot.ToolsFromHelp} {
		t.Run(string(entry), func(t *testing.T) {
			b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)

			b.ProcessUpdate(ctx, dataCallback("d:tl:"+string(entry)))
			if entry == docsbot.ToolsFromHelp {
				sent.script(same)
			}
			b.ProcessUpdate(ctx, dataCallback("d:tl:"+string(entry)))

			require.Len(t, repo.Events, 2)
			require.Equal(t, []string{"", ""}, sent.answers)
			if entry == docsbot.ToolsFromHelp {
				require.Empty(t, sent.texts, "no second message in place of the edit")
			}
		})
	}
}

// «Назад» leads to where the offer was opened, and records nothing.
func TestTools_back(t *testing.T) {
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	t.Run("to the help on PDFs", func(t *testing.T) {
		b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
		b.ProcessUpdate(ctx, dataCallback("d:h:pdf"))
		b.ProcessUpdate(ctx, dataCallback("d:tl:help"))

		b.ProcessUpdate(ctx, dataCallback("d:h:pdf"))

		require.Equal(t, sent.edits[0], sent.edits[2])
		require.Equal(t, []string{"d:tl:help", "d:h"}, buttonDatas(t, sent.editMarkups[2]))
		require.Len(t, repo.Events, 1)
	})
	t.Run("the bot is not offered any more", func(t *testing.T) {
		b, sent, _ := newToolsBot(t, "")
		b.ProcessUpdate(ctx, dataCallbackMsg(900, "d:tlx"))
		require.Equal(t, []int{900}, sent.deleteIDs)
	})
	t.Run("a message too old to reach", func(t *testing.T) {
		b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
		b.ProcessUpdate(ctx, inaccessible(dataCallback("d:tlx")))
		require.Empty(t, sent.deleteIDs)
		require.Empty(t, sent.texts)
		require.Equal(t, []string{""}, sent.answers)
		require.Empty(t, repo.Events)
	})
}

// A user who has blocked the bot: nothing is shown, so nothing is counted, and a
// message that cannot be deleted loses its buttons instead.
func TestTools_blocked(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	sent.forbidden = true

	b.ProcessUpdate(ctx, dataCallback("d:tl:convert"))
	b.ProcessUpdate(ctx, dataCallback("d:tl:help"))
	require.Empty(t, repo.Events)

	sent.refused = nil
	b.ProcessUpdate(ctx, dataCallback("d:tlx"))
	require.Equal(t, []string{"answerCallbackQuery", "deleteMessage", "editMessageReplyMarkup"}, sent.refused)
}

// The offer leaves the dialogue where it was: the next photo is its input, not a
// document.
func TestTools_dialogueTakesFilesAfterTheOffer(t *testing.T) {
	b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	b.ProcessUpdate(ctx, commandUpdate("convert"))
	b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "conv:pdf"))
	b.ProcessUpdate(ctx, dataCallbackMsg(sentMessageID, "d:tl:convert"))
	b.ProcessUpdate(ctx, dataCallbackMsg(900, "d:tlx"))

	b.ProcessUpdate(ctx, albumPhoto("", "p1"))

	require.Empty(t, repo.Docs)
	require.NotContains(t, last(sent.texts), "Куда сохранить")
}

// Whatever waited for the user's input gives way to the file they bring back, and a
// repeated link changes nothing.
func TestTools_saveLinkOverAWaitingPrompt(t *testing.T) {
	for _, prompt := range []string{"feedback", "convert"} {
		t.Run(prompt, func(t *testing.T) {
			b, sent, repo := newToolsBot(t, "most_tools_dev_bot")
			ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
			b.ProcessUpdate(ctx, commandUpdate(prompt))

			b.ProcessUpdate(ctx, startUpdate("tools_save"))
			b.ProcessUpdate(ctx, startUpdate("tools_save"))

			require.NotContains(t, last(sent.texts), "Из конвертера вышел", "there is nothing left to leave")
			b.ProcessUpdate(ctx, pdfUpdate("result-id", "result-unique"))
			require.Contains(t, last(sent.texts), "Куда сохранить документ?")
			require.Len(t, repo.Docs, 1)
			require.Empty(t, sent.copies, "the file did not go to the feedback chat")
		})
	}
}
