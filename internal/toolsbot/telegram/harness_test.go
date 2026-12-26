package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log/slog"
	"math/rand"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/toolsbot"
	"github.com/alexe0110/most-app/internal/toolsbot/engine"
	"github.com/alexe0110/most-app/internal/toolsbot/telegram"
)

const (
	userTg  = int64(700100200300) // no timestamp or duration in a log contains it
	support = "https://most.example/support?a=1&b=2"
	token   = "123:abc"
)

// Buttons that most of the tests press.
const (
	toPDF    = "В PDF"
	compress = "Сжать"
	ownSize  = "Свой размер"
	again    = "Обработать ещё"
)

// files is the download of Telegram: the bytes by file id.
type files struct {
	mu    sync.Mutex
	data  map[string][]byte
	err   error                           // fails every download
	block func(ctx context.Context) error // runs in every download
	got   []string
}

func (f *files) DownloadLimited(ctx context.Context, id string, limit int) ([]byte, string, error) {
	f.mu.Lock()
	f.got = append(f.got, id)
	data, known, block, err := f.data[id], f.data[id] != nil, f.block, f.err
	f.mu.Unlock()
	if block != nil {
		if err := block(ctx); err != nil {
			return nil, "", err
		}
	}
	switch {
	case err != nil:
		return nil, "", err
	case !known:
		return nil, "", errors.New("no such file")
	case len(data) > limit:
		return nil, "", tg.ErrFileTooLarge
	}
	return data, "", nil
}

func (f *files) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

// env is the bot as cmd/toolsbot wires it, over the fake API and the fake
// download.
type env struct {
	t        *testing.T
	api      *api
	files    *files
	logs     *syncBuffer // everything logged, at Debug too
	bot      *tg.Bot
	media    *admission.Budget
	ops      toolsbot.Operations
	download tg.FileDownloader  // nil: the bot's own, over the fake API
	conv     toolsbot.Converter // nil: the real engine
	filesBot string             // the username of Most Files; "": nothing leads there
	custom   bool               // custom emoji are on; off, the texts are easier to read
}

// newEnv is the bot with the given operations allowed.
func newEnv(t *testing.T, ops ...toolsbot.Operation) *env {
	f := &files{data: map[string][]byte{}}
	e := &env{t: t, api: &api{answers: map[string]string{}, on: map[string]func(*http.Request){}}, files: f, download: f, logs: &syncBuffer{}, ops: ops}
	e.restart()
	return e
}

// photosOn is every operation on photos.
func photosOn() []toolsbot.Operation {
	return []toolsbot.Operation{toolsbot.OpPhotoPDF, toolsbot.OpCompress, toolsbot.OpWebPJPG}
}

// pdfsOn is every operation on PDFs.
func pdfsOn() []toolsbot.Operation {
	return []toolsbot.Operation{toolsbot.OpPDFRotate, toolsbot.OpPDFPages, toolsbot.OpPDFMerge}
}

// metadataOn is every operation on metadata.
func metadataOn() []toolsbot.Operation {
	return []toolsbot.Operation{toolsbot.OpFileInfo, toolsbot.OpFileClean}
}

// everythingOn is every operation.
func everythingOn() []toolsbot.Operation { return slices.Concat(photosOn(), pdfsOn(), metadataOn()) }

// restart is the bot in a new process: its memory is gone.
func (e *env) restart() {
	e.t.Helper()
	log := slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	b, err := tg.New(tg.Config{Token: token, GroupNotice: telegram.GroupNotice()}, nil, log, bot.WithHTTPClient(0, e.api))
	require.NoError(e.t, err)
	download := e.download
	if download == nil {
		download = b
	}
	e.media = admission.New(admission.DefaultSlots, log, nil)
	var conv toolsbot.Converter = engine.Converter{}
	if e.conv != nil {
		conv = e.conv
	}
	svc := toolsbot.NewService(toolsbot.Ports{Files: telegram.Files{D: download}, Converter: conv, Media: e.media}, e.ops)
	telegram.Register(b.Client(), telegram.Deps{Log: log, Svc: svc, Support: support, FilesBot: e.filesBot, CustomEmoji: e.custom, AlbumTimer: b.AfterFunc})
	e.bot = b
}

// syncBuffer is a log written by several goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// messages is what the user sees of the bot, oldest first.
func (e *env) messages() []posted {
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	var out []posted
	for _, m := range e.api.chat {
		if !m.deleted {
			out = append(out, *m)
		}
	}
	return out
}

// last is the newest message of the bot.
func (e *env) last() posted {
	e.t.Helper()
	all := e.messages()
	require.NotEmpty(e.t, all)
	return all[len(all)-1]
}

// live returns the only message with buttons.
func (e *env) live() posted {
	e.t.Helper()
	var live []posted
	for _, m := range e.messages() {
		if len(m.buttons) > 0 {
			live = append(live, m)
		}
	}
	require.Len(e.t, live, 1, "one live message of the dialogue")
	return live[0]
}

// result is the newest file the bot has sent.
func (e *env) result() posted {
	e.t.Helper()
	for _, m := range slices.Backward(e.messages()) {
		if m.name != "" {
			return m
		}
	}
	e.t.Fatal("no file was sent")
	panic("unreachable")
}

func labels(m posted) []string {
	out := make([]string, len(m.buttons))
	for i, b := range m.buttons {
		out[i] = b.Text
	}
	return out
}

// press is the update of a tap on the button of m with this label.
func (e *env) press(m posted, label string) *models.Update {
	e.t.Helper()
	i := slices.Index(labels(m), label)
	require.GreaterOrEqual(e.t, i, 0, "no button %q in %q", label, labels(m))
	return &models.Update{ID: 1, CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: userTg}, Data: m.buttons[i].CallbackData,
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: m.id, Chat: models.Chat{ID: userTg, Type: models.ChatTypePrivate}}},
	}}
}

// tap presses a button of the live message.
func (e *env) tap(label string) {
	e.t.Helper()
	e.send(e.press(e.live(), label))
}

// toast is the text of the last answer to a tap.
func (e *env) toast() string {
	e.t.Helper()
	for _, c := range slices.Backward(e.api.all()) {
		if c.method == "answerCallbackQuery" {
			return c.text
		}
	}
	e.t.Fatal("no tap was answered")
	panic("unreachable")
}

// outcomes lists how the operations ended, by the log.
func (e *env) outcomes() []string {
	var out []string
	for line := range strings.Lines(e.logs.String()) {
		var rec struct{ Msg, Outcome string }
		require.NoError(e.t, json.Unmarshal([]byte(line), &rec))
		if rec.Msg == "file operation finished" {
			out = append(out, rec.Outcome)
		}
	}
	return out
}

// logged lists the records with this message, without their time and level.
func (e *env) logged(msg string) []map[string]any {
	var out []map[string]any
	for line := range strings.Lines(e.logs.String()) {
		var rec map[string]any
		require.NoError(e.t, json.Unmarshal([]byte(line), &rec))
		if rec["msg"] == msg {
			delete(rec, "time")
			delete(rec, "level")
			delete(rec, "msg")
			out = append(out, rec)
		}
	}
	return out
}

// send handles u to the end; only an album is answered later, by a timer.
func (e *env) send(u *models.Update) { e.bot.Client().ProcessUpdate(e.t.Context(), u) }

// message is an update with a message of the user in the private chat, changed by
// fill.
func message(fill func(*models.Message)) *models.Update {
	m := &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: models.Chat{ID: userTg, Type: models.ChatTypePrivate}}
	fill(m)
	return &models.Update{ID: 1, Message: m}
}

// commandEntity is a message of s with a command entity of the given length at
// its start, whatever s is.
func commandEntity(s string, length int) *models.Update {
	return message(func(m *models.Message) {
		m.Text = s
		m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: length}}
	})
}

// text is a message with s; the first word is a command if it starts with "/".
func text(s string) *models.Update {
	return message(func(m *models.Message) {
		m.Text = s
		if strings.HasPrefix(s, "/") {
			m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: len(strings.Fields(s)[0])}}
		}
	})
}

// file is a message with a document; the download serves data under the id of the
// message. size is as Telegram declares it, 0 when it does not.
func (e *env) file(msg int, name, mime string, data []byte, size int) *models.Update {
	id := fmt.Sprintf("file-id-%d", msg)
	e.files.mu.Lock()
	e.files.data[id] = data
	e.files.mu.Unlock()
	return message(func(m *models.Message) {
		m.ID = msg
		m.Document = &models.Document{FileID: id, FileName: name, MimeType: mime, FileSize: int64(size)}
	})
}

// picture is a message with a photo of w×h pixels.
func (e *env) picture(msg, w, h int) *models.Update {
	u := e.file(msg, "", "", testJPEG(e.t, w, h), 0)
	u.Message.Photo = []models.PhotoSize{{FileID: "thumbnail"}, {FileID: u.Message.Document.FileID, FileSize: 1000, Width: w, Height: h}}
	u.Message.Document = nil
	return u
}

// inAlbum makes a message a part of one and the same album.
func inAlbum(u *models.Update) *models.Update {
	u.Message.MediaGroupID = "alb"
	return u
}

// testJPEG is a w×h picture of random pixels: noise encodes large, so there is
// something to compress.
func testJPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Intn(256))
	}
	var out bytes.Buffer
	require.NoError(t, jpeg.Encode(&out, img, &jpeg.Options{Quality: 95}))
	return out.Bytes()
}

func photo(m *models.Message) { m.Photo = []models.PhotoSize{{FileID: "photo-file-id"}} }

func document(m *models.Message) { m.Document = &models.Document{FileID: "document-file-id"} }

func video(m *models.Message) { m.Video = &models.Video{FileID: "video-file-id"} }

// part is a message of an album.
func part(group string, fill func(*models.Message)) *models.Update {
	return message(func(m *models.Message) {
		m.MediaGroupID = group
		fill(m)
	})
}

// pressed is a tap on a button of a message in a chat of typ.
func pressed(typ models.ChatType) *models.Update {
	return &models.Update{ID: 1, CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: userTg}, Data: "st:p:1",
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: 5, Chat: models.Chat{ID: userTg, Type: typ}}},
	}}
}
