package telegram_test

import (
	"bytes"
	"strconv"
	"testing"

	"github.com/go-pdf/fpdf"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

// However an operation fails, its log line names neither the user nor the file.
func TestLogsNameNobody_operation(t *testing.T) {
	tests := []struct {
		name, method, answer string
		ownDownload          bool // through the bot's getFile
		outcome              string
	}{
		{name: "done", outcome: "done"},
		{name: "getFile cut short", method: "getFile", ownDownload: true, outcome: "download_failed",
			answer: `{"ok":true,"result":{"file_id":"secret-id","file_path":"photos/secret.jpg"`},
		{name: "getFile refused", method: "getFile", ownDownload: true, outcome: "download_failed",
			answer: `{"ok":false,"error_code":400,"description":"Bad Request: wrong file_id"}`},
		{name: "an upload answer cut short", method: "sendDocument", outcome: "delivery_unknown",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"document":{"file_id":"secret-id"`},
		{name: "an edit answer cut short", method: "editMessageText", outcome: "done",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret"`},
		{name: "a markup answer cut short", method: "editMessageReplyMarkup", outcome: "done",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret"`},
		{name: "a delete answer cut short", method: "deleteMessage", outcome: "done",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret"`},
		{name: "a menu answer cut short", method: "sendMessage", outcome: "",
			answer: `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret"`},
		{name: "blocked", method: "sendDocument", outcome: "not_sent",
			answer: `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			if tt.ownDownload {
				e.download = nil
				e.restart()
			}
			e.api.answers[tt.method] = tt.answer
			e.send(e.file(1, "secret.jpg", "image/jpeg", testJPEG(t, 20, 40), 0))
			if tt.outcome != "" { // otherwise there is no menu to tap
				e.tap(toPDF)
				require.Equal(t, []string{tt.outcome}, e.outcomes())
				require.Contains(t, e.logs.String(), `"op":"`+string(toolsbot.OpPhotoPDF)+`"`)
			}
			logs := e.logs.String()
			for _, s := range []string{"secret", "file-id", strconv.FormatInt(userTg, 10), token} {
				require.NotContains(t, logs, s)
			}
		})
	}
}

// What the bot reads in a document, and the errors of the parsers that quote it, stay out
// of the log.
func TestLogsNameNobody_documents(t *testing.T) {
	const refused = `{"ok":false,"error_code":400,"description":"Bad Request: file is wrong"}`
	p := fpdf.New("P", "mm", "A4", "")
	p.SetAuthor("secret author", true)
	p.AddPage()
	p.AddPage()
	var out bytes.Buffer
	require.NoError(t, p.Output(&out))
	good := out.Bytes()
	broken := bytes.ReplaceAll(good, []byte("/Type /Catalog"), []byte("/Type /secret "))
	tests := []struct {
		name    string
		data    []byte
		run     func(*env)
		answer  string // to an upload
		outcome string
	}{
		{"looked into", good, func(e *env) { e.tap(info) }, "", "done"},
		{"cleaned", good, func(e *env) { e.tap(clean) }, "", "done"},
		{"the copy is refused", good, func(e *env) { e.tap(clean) }, refused, "not_sent"},
		{"pages", good, func(e *env) { e.tap(keep); e.send(text("secret")); e.send(text("1")) }, "", "done"},
		{"broken, looked into", broken, func(e *env) { e.tap(info) }, "", "unreadable"},
		{"broken, counted", broken, func(e *env) { e.tap(keep) }, "", "unreadable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, everythingOn()...)
			e.api.answers["sendDocument"] = tt.answer
			e.send(e.file(1, "secret.pdf", "application/pdf", tt.data, 0))

			tt.run(e)

			require.Equal(t, []string{tt.outcome}, e.outcomes())
			logs := e.logs.String()
			for _, s := range []string{"secret", "file-id", strconv.FormatInt(userTg, 10), token} {
				require.NotContains(t, logs, s)
			}
		})
	}
}

// An answer of Telegram that cannot be read quotes the message, with what was found in it.
func TestLogsNameNobody_screen(t *testing.T) {
	const cutShort = `{"ok":true,"result":{"chat":{"id":700100200300,"username":"secret"},"text":"secret author"`
	for _, method := range []string{"sendMessage", "sendDocument"} {
		t.Run(method, func(t *testing.T) {
			e := newEnv(t, metadataOn()...)
			e.send(e.file(1, "secret.png", "image/png", pngWithText(t, 300), 0))
			e.api.answers[method] = cutShort

			e.tap(info)

			require.Len(t, e.outcomes(), 1)
			for _, s := range []string{"secret", "key1", "vvvv", "file-id", strconv.FormatInt(userTg, 10), token} {
				require.NotContains(t, e.logs.String(), s)
			}
		})
	}
}
