package converter_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/docsbot/telegram"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// sentDocument is a document the bot uploaded.
type sentDocument struct {
	filename string
	data     []byte
	caption  string
}

// convHarness is a fake Bot API wired to a docsbot client. It serves file
// downloads and records what the bot sends back.
type convHarness struct {
	bot   *bot.Bot
	mu    sync.Mutex
	texts []string
	// markupBodies are the reply markups of sent messages, in order.
	markupBodies []string
	docs         []sentDocument
	repo         *docsbottest.FakeRepo
	// docMarkups are the reply markups of the sent documents, in order.
	docMarkups []string
	// edits counts editMessageReplyMarkup calls (buttons removed or put back).
	edits int
	// keyboards are the reply markups of those calls, in order.
	keyboards []string
	// downloads lists the file ids the bot fetched, in order.
	downloads []string
	// files overrides what a file id downloads; the default is a small JPEG.
	files map[string][]byte
	// noDocument makes sendDocument answer without the stored document.
	noDocument bool
	// editMarkups are the reply markups of editMessageText calls, in order, as
	// "id:text|markup"; an empty markup means the field was omitted.
	editMarkups []string
	// deleted lists the message ids the bot deleted.
	deleted []int
	// failDocs makes sendDocument answer with this HTTP status (after recording the
	// upload); 0 is a success.
	failDocs int
	// dropDocs makes sendDocument close the connection instead of answering (after
	// recording the upload): the file may have been delivered.
	dropDocs bool
	// failEdit and failDelete, when set, are the descriptions editMessageText and
	// deleteMessage are refused with.
	failEdit, failDelete string
	// docAnswer, when set, is the body sendDocument answers with.
	docAnswer string
	// logs is what the bot logged, from Info up. Read it when no handler runs.
	logs bytes.Buffer
	// onDocument, when set, is called after an upload is recorded, before it is
	// answered.
	onDocument func(r *http.Request)
	// onEdit, when set, is called with the reply markup of every editMessageText before
	// it is answered.
	onEdit func(markup string)
	// onAnswer, when set, is called when a button press is answered: the work of the
	// press has not begun yet.
	onAnswer func()
	// media is the budget the PDFs are made under. onAcquire, when set, is called once,
	// when a PDF asks it for a slot: what it does is done while the PDF waits.
	media     *admission.Budget
	onAcquire func()
	// events is the order of sends ("send:<text>"), edits ("edit:<id>:<text>") and
	// deletions ("del:<id>").
	events []string
	// nextMsg is the id of the next sent message (sendMessage answers with it).
	nextMsg int
	// photo is what a file id without an override downloads.
	photo []byte
	// downloadErr, when set, is the error every file download fails with (after
	// recording it).
	downloadErr error
}

// DownloadLimited makes the harness the converter's file source: it records the file
// id and serves the file registered with serve (or the default photo).
func (h *convHarness) DownloadLimited(_ context.Context, fileID string, limit int) ([]byte, string, error) {
	h.mu.Lock()
	h.downloads = append(h.downloads, fileID)
	data, ok := h.files[fileID]
	failWith := h.downloadErr
	h.mu.Unlock()
	if failWith != nil {
		return nil, "", failWith
	}
	if !ok {
		data = h.photo
	}
	if len(data) > limit {
		return nil, "", tg.ErrFileTooLarge
	}
	return data, "", nil
}

// serve makes fileID download as data.
func (h *convHarness) serve(fileID string, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[fileID] = data
}

func newConvHarness(t testing.TB, opts ...telegram.Option) *convHarness {
	t.Helper()
	h := &convHarness{files: map[string][]byte{}, nextMsg: 100}
	h.media = admission.New(admission.DefaultSlots, nil, func() time.Time { // the budget reads its clock first
		if call := h.onAcquire; call != nil {
			h.onAcquire = nil
			call()
		}
		return time.Now()
	})

	// The image every file download serves — a small, decodable JPEG.
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 5), 120, 255})
		}
	}
	var photo bytes.Buffer
	require.NoError(t, jpeg.Encode(&photo, img, &jpeg.Options{Quality: 85}))
	h.photo = photo.Bytes()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/sendDocument"):
			n := h.captureDocument(t, r)
			h.mu.Lock()
			fail, drop := h.failDocs, h.dropDocs
			h.mu.Unlock()
			if h.onDocument != nil {
				h.onDocument(r)
			}
			if drop {
				panic(http.ErrAbortHandler)
			}
			if fail != 0 {
				w.WriteHeader(fail)
				writeJSON(w, fmt.Sprintf(`{"ok":false,"error_code":%d,"description":"%s"}`, fail, http.StatusText(fail)))
				return
			}
			if h.docAnswer != "" {
				writeJSON(w, h.docAnswer)
				return
			}
			if h.noDocument {
				writeJSON(w, `{"ok":true,"result":{"message_id":7}}`)
				return
			}
			writeJSON(w, fmt.Sprintf(`{"ok":true,"result":{"message_id":7,"document":{"file_id":"res-%[1]d","file_unique_id":"res-uniq-%[1]d","file_size":1234,"mime_type":"application/pdf"}}}`, n))
			return
		case strings.HasSuffix(path, "/editMessageReplyMarkup"):
			h.mu.Lock()
			h.edits++
			h.keyboards = append(h.keyboards, r.FormValue("reply_markup"))
			h.mu.Unlock()
			writeJSON(w, `{"ok":true,"result":true}`)
			return
		case strings.HasSuffix(path, "/editMessageText"):
			h.mu.Lock()
			h.editMarkups = append(h.editMarkups, r.FormValue("message_id")+":"+r.FormValue("text")+"|"+r.FormValue("reply_markup"))
			h.events = append(h.events, "edit:"+r.FormValue("message_id")+":"+r.FormValue("text"))
			h.mu.Unlock()
			if h.onEdit != nil {
				h.onEdit(r.FormValue("reply_markup"))
			}
			if h.failEdit != "" {
				refuseCall(w, h.failEdit)
				return
			}
			writeJSON(w, `{"ok":true,"result":true}`)
			return
		case strings.HasSuffix(path, "/deleteMessage"):
			id, _ := strconv.Atoi(r.FormValue("message_id"))
			h.mu.Lock()
			h.deleted = append(h.deleted, id)
			h.events = append(h.events, "del:"+r.FormValue("message_id"))
			h.mu.Unlock()
			if h.failDelete != "" {
				refuseCall(w, h.failDelete)
				return
			}
			writeJSON(w, `{"ok":true,"result":true}`)
			return
		case strings.HasSuffix(path, "/sendMessage"):
			h.captureMessage(r)
			h.mu.Lock()
			h.nextMsg++
			id := h.nextMsg
			h.mu.Unlock()
			writeJSON(w, fmt.Sprintf(`{"ok":true,"result":{"message_id":%d}}`, id))
			return
		default: // answerCallbackQuery, etc.
			if h.onAnswer != nil && strings.HasSuffix(path, "/answerCallbackQuery") {
				h.onAnswer()
			}
			writeJSON(w, `{"ok":true,"result":{}}`)
		}
	}))
	t.Cleanup(ts.Close)

	b, err := bot.New("123:ABC", bot.WithServerURL(ts.URL), bot.WithSkipGetMe(), bot.WithNotAsyncHandlers())
	require.NoError(t, err)
	svc, repo := docsbottest.NewDeps(docsbottest.FakeStorage{})
	telegram.Register(b, telegram.Deps{Log: slog.New(slog.NewJSONHandler(&h.logs, nil)), Svc: svc, Auth: docsbottest.FakeAuth{}, Files: h, Media: h.media}, opts...)

	h.bot = b
	h.repo = repo
	return h
}

func (h *convHarness) captureMessage(r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.texts = append(h.texts, r.FormValue("text"))
	h.events = append(h.events, "send:"+r.FormValue("text"))
	h.markupBodies = append(h.markupBodies, r.FormValue("reply_markup"))
}

// captureDocument records an upload and returns its 0-based index.
func (h *convHarness) captureDocument(t testing.TB, r *http.Request) int {
	t.Helper()
	require.NoError(t, r.ParseMultipartForm(32<<20))
	file, header, err := r.FormFile("document")
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(file)
	require.NoError(t, err)

	h.mu.Lock()
	defer h.mu.Unlock()
	h.docs = append(h.docs, sentDocument{filename: header.Filename, data: data, caption: r.FormValue("caption")})
	h.docMarkups = append(h.docMarkups, r.FormValue("reply_markup"))
	return len(h.docs) - 1
}

// lastShown is the text of the last sent message or edit.
func (h *convHarness) lastShown() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := len(h.events) - 1; i >= 0; i-- {
		switch {
		case strings.HasPrefix(h.events[i], "send:"):
			return strings.TrimPrefix(h.events[i], "send:")
		case strings.HasPrefix(h.events[i], "edit:"):
			_, text, _ := strings.Cut(strings.TrimPrefix(h.events[i], "edit:"), ":")
			return text
		}
	}
	return ""
}

func (h *convHarness) lastText() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.texts) == 0 {
		return ""
	}
	return h.texts[len(h.texts)-1]
}

// albumMarkup is the reply markup of the first sent message.
func (h *convHarness) albumMarkup() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.markupBodies) == 0 {
		return ""
	}
	return h.markupBodies[0]
}

func (h *convHarness) allMarkups() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.markupBodies, "\n")
}

func (h *convHarness) allTexts() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.texts, "\n")
}

func refuseCall(w http.ResponseWriter, description string) {
	w.WriteHeader(http.StatusBadRequest)
	writeJSON(w, fmt.Sprintf(`{"ok":false,"error_code":400,"description":"%s"}`, description))
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

const (
	testUser = int64(42)
	testChat = int64(42)
)

func photoUpdate(msgID int) *models.Update {
	return &models.Update{Message: &models.Message{
		ID:   msgID,
		From: &models.User{ID: testUser},
		Chat: models.Chat{ID: testChat, Type: models.ChatTypePrivate},
		Photo: []models.PhotoSize{
			{FileID: "small", Width: 90, Height: 60},
			{FileID: "large", Width: 1280, Height: 960},
		},
	}}
}

func callbackUpdate(data string) *models.Update {
	return &models.Update{CallbackQuery: &models.CallbackQuery{
		ID:   "cb",
		From: models.User{ID: testUser},
		Data: data,
		Message: models.MaybeInaccessibleMessage{
			Message: &models.Message{Chat: models.Chat{ID: testChat, Type: models.ChatTypePrivate}},
		},
	}}
}

// callbackOn is callbackUpdate for a press on the message with the given id.
func callbackOn(data string, msgID int) *models.Update {
	u := callbackUpdate(data)
	u.CallbackQuery.Message.Message.ID = msgID
	return u
}
