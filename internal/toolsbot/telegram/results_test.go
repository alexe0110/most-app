package telegram_test

import (
	"bytes"
	"image/jpeg"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	pdfapi "github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// drawnPicture matches a picture placed on a PDF page: its width and height.
var drawnPicture = regexp.MustCompile(`q (\S+) 0 0 (\S+) \S+ \S+ cm /I\S+ Do Q`)

// pageAspects is the width-to-height ratio of the picture on each page.
func pageAspects(t *testing.T, pdf []byte) []float64 {
	t.Helper()
	conf := model.NewStatelessConfiguration()
	doc, err := pdfapi.ReadValidateAndOptimize(t.Context(), bytes.NewReader(pdf), conf, nil)
	require.NoError(t, err)
	out := make([]float64, doc.PageCount)
	for i := range out {
		r, err := pdfcpu.ExtractPageContent(t.Context(), doc, i+1)
		require.NoError(t, err)
		content, err := io.ReadAll(r)
		require.NoError(t, err)
		drawn := drawnPicture.FindSubmatch(content)
		require.Len(t, drawn, 3, "page %d", i+1)
		w, err := strconv.ParseFloat(string(drawn[1]), 64)
		require.NoError(t, err)
		h, err := strconv.ParseFloat(string(drawn[2]), 64)
		require.NoError(t, err)
		out[i] = w / h
	}
	return out
}

func TestResult_pdf(t *testing.T) {
	e := newEnv(t, photosOn()...)
	e.send(e.picture(3, 60, 20))
	e.send(e.picture(1, 20, 40))
	e.send(e.picture(2, 40, 40))
	e.tap("Собрать PDF")

	res := e.result()
	require.InDeltaSlice(t, []float64{0.5, 1, 3}, pageAspects(t, res.data), 0.01)
	require.Regexp(t, `^Скан \d\d\.\d\d\.\d{4}\.pdf$`, res.name)
	require.Regexp(t, `^<b>Готово</b>\nPDF · 3\x{a0}стр\. · \d+\x{a0}КБ$`, res.text)
	require.Equal(t, res.id, e.live().id, "the result has the only live button")
	require.Equal(t, []string{again}, labels(res))
	require.True(t, res.html)
	for _, m := range e.messages() {
		require.Equal(t, m.id == res.id, strings.Contains(m.text, "Готово"), "only the file says that it is done")
	}
	require.Equal(t, []string{"done"}, e.outcomes())
}

func TestResult_image(t *testing.T) {
	webp, err := os.ReadFile("../../platform/convert/testdata/tiny.webp")
	require.NoError(t, err)
	large := testJPEG(t, 1600, 1000)
	require.Greater(t, len(large), mb)
	tests := []struct {
		name, file, mime string
		data             []byte
		buttons          []string
		wantName         string
		wantText         string
		limit            int
	}{
		{"compressed", "Чек.jpg", "image/jpeg", large, []string{compress, "1\u00a0МБ"}, "Чек-сжатый.jpg", `^<b>Готово</b>\nJPG · .*\x{a0}[КМ]Б · было \d,\d\x{a0}МБ$`, mb},
		{"to JPG", "cat.webp", "image/webp", webp, []string{"В JPG"}, "cat-JPG.jpg", `^<b>Готово</b>\nJPG · \d+\x{a0}КБ · было 1\x{a0}КБ$`, mb},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			e.send(e.file(1, tt.file, tt.mime, tt.data, len(tt.data)))
			for _, label := range tt.buttons {
				e.tap(label)
			}

			res := e.result()
			require.Equal(t, tt.wantName, res.name)
			require.Regexp(t, tt.wantText, res.text)
			require.LessOrEqual(t, len(res.data), tt.limit)
			_, err := jpeg.DecodeConfig(bytes.NewReader(res.data))
			require.NoError(t, err)
		})
	}
}

// The same files again: another choice, and more pages.
func TestAgain(t *testing.T) {
	e := newEnv(t, photosOn()...)
	e.send(e.picture(1, 20, 40))
	e.tap(toPDF)
	first := e.result()
	e.tap(again)
	require.Equal(t, []string{toPDF, "Отмена"}, labels(e.live()))
	e.send(e.press(first, again))
	require.Equal(t, "Кнопка устарела. Нажми кнопку в последнем сообщении", e.toast(), "a double tap opens it once")

	e.send(e.picture(2, 40, 20))
	e.tap("Собрать PDF")
	require.Len(t, pageAspects(t, e.result().data), 2)

	e.send(e.picture(3, 20, 20))
	require.Contains(t, e.live().text, "Что сделать с фото?", "after a result a photo starts anew")
}

// Whatever becomes of the bot's messages, the file is sent once and the slot is
// freed.
func TestResult_messagesFail(t *testing.T) {
	const (
		notModified = `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`
		cantDelete  = `{"ok":false,"error_code":400,"description":"Bad Request: message can't be deleted"}`
		noSuch      = `{"ok":false,"error_code":400,"description":"Bad Request: message to delete not found"}`
		noAnswer    = `{"ok":false,"error_code":502,"description":"Bad Gateway"}`
		cantEdit    = `{"ok":false,"error_code":400,"description":"Bad Request: message can't be edited"}`
		blockedBot  = `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	)
	tests := []struct {
		name    string
		answers map[string]string
		first   string // of the messages that are left
		left    int    // messages of the bot
		outcome string
	}{
		{"not modified", map[string]string{"editMessageText": notModified}, "<b>Готово</b>", 1, "done"},
		{"the menu can't be edited", map[string]string{"editMessageText": cantEdit}, "🖼️ <b>Что сделать с фото?</b>", 2, "done"},
		{"no toast for the tap", map[string]string{"answerCallbackQuery": cantEdit}, "<b>Готово</b>", 1, "done"},
		{"the progress message can't be deleted", map[string]string{"deleteMessage": cantDelete}, "Результат ниже.", 2, "done"},
		{"nobody knows if it was deleted", map[string]string{"deleteMessage": noAnswer}, "Результат ниже.", 2, "done"},
		{"the progress message has gone already", map[string]string{"deleteMessage": noSuch}, "Обрабатываю.", 2, "done"},
		{"blocked", map[string]string{"editMessageText": blockedBot, "sendDocument": blockedBot, "sendMessage": blockedBot}, "🖼️ <b>Что сделать с фото?</b>", 1, "not_sent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			e.send(e.picture(1, 20, 40))
			menu := e.last()
			e.api.answers = tt.answers

			e.send(e.press(menu, toPDF))

			require.Equal(t, []string{tt.outcome}, e.outcomes())
			require.Len(t, e.messages(), tt.left)
			require.True(t, strings.HasPrefix(e.messages()[0].text, tt.first), e.messages()[0].text)
			_, release, err := e.media.Acquire(t.Context(), strconv.FormatInt(userTg, 10), admission.Single)
			require.NoError(t, err)
			release()
		})
	}
}
