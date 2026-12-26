package converter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

// scriptedFiles serves files by id and records the context of every download. An
// id in errs fails with its error; the download of cancelAt ends the handler's
// context.
type scriptedFiles struct {
	data      map[string][]byte
	errs      map[string]error
	cancelAt  string
	cancel    context.CancelFunc
	held      []bool // whether each download ran under a media slot
	deadlines []time.Time
}

func (f *scriptedFiles) DownloadLimited(ctx context.Context, id string, limit int) ([]byte, string, error) {
	f.held = append(f.held, admission.Held(ctx))
	deadline, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, deadline)
	if id == f.cancelAt {
		f.cancel()
		return nil, "", ctx.Err()
	}
	if err := f.errs[id]; err != nil {
		return nil, "", err
	}
	if len(f.data[id]) > limit {
		return nil, "", tg.ErrFileTooLarge
	}
	return f.data[id], "", nil
}

// recordingBot is a fake Bot API: it records the texts the bot sends and edits, in
// order, as "send:<text>" and "edit:<text>". The returned func reads them.
func recordingBot(t *testing.T) (*bot.Bot, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var events []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			events = append(events, "send:"+r.FormValue("text"))
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			events = append(events, "edit:"+r.FormValue("text"))
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":5}}`)
	}))
	t.Cleanup(ts.Close)
	b, err := bot.New("123:ABC", bot.WithServerURL(ts.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	return b, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(events)
	}
}

// However the making of a PDF ends, the photos are fetched under its slot and one
// shared deadline, and then the slot is free for the next user and for this one.
func TestAlbumSlot_freedHoweverItEnds(t *testing.T) {
	t.Parallel()
	const half = convert.MaxInputBytes/2 + 1
	photo, err := os.ReadFile("../../../platform/convert/testdata/gps.jpg")
	require.NoError(t, err)
	tooBig := fmt.Sprintf(textAlbumTooBig, 20)
	tests := []struct {
		name  string
		spoil func(f *scriptedFiles)
		says  string // what the user reads last, "" when nothing can be shown
		kept  bool   // the offer is still there for another try
	}{
		{"done", func(*scriptedFiles) {}, textDone, false}, // the fake refuses the delete
		{"the first file is too large", func(f *scriptedFiles) { f.data["a"] = make([]byte, convert.MaxInputBytes+1) }, tooBig, true},
		{"the second overflows the total", func(f *scriptedFiles) { f.data["a"], f.data["b"] = make([]byte, half), make([]byte, half) }, tooBig, true},
		{"the second download fails", func(f *scriptedFiles) { f.errs["b"] = errors.New("connection reset") }, textDownloadFailed, true},
		{"the download deadline passes", func(f *scriptedFiles) { f.errs["b"] = context.DeadlineExceeded }, textDownloadFailed, true},
		{"the handler is cancelled", func(f *scriptedFiles) { f.cancelAt = "b" }, "", true},
		{"an empty file", func(f *scriptedFiles) { f.data["b"] = nil }, textUnsupported, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID))
			defer cancel()
			files := &scriptedFiles{data: map[string][]byte{"a": photo, "b": photo}, errs: map[string]error{}, cancel: cancel}
			tt.spoil(files)
			svc, _ := docsbottest.NewDeps(docsbottest.FakeStorage{})
			budget := admission.New(1, nil, nil)
			c := New(Deps{Log: slog.New(slog.DiscardHandler), Svc: svc, Files: files, Media: budget})
			b, events := recordingBot(t)

			pressAlbum(ctx, c, b)

			require.NotEmpty(t, files.held)
			require.NotContains(t, files.held, false, "bytes are loaded only under a slot")
			require.False(t, files.deadlines[0].IsZero())
			require.Len(t, slices.CompactFunc(files.deadlines, time.Time.Equal), 1, "one deadline for all the files")
			shown := events()
			require.NotEmpty(t, shown)
			require.Contains(t, shown[len(shown)-1], tt.says)
			_, kept := c.albums.peek("tok", 1)
			require.Equal(t, tt.kept, kept)
			for _, user := range []string{"another", docsbottest.TestUserID} {
				_, release, err := budget.Acquire(t.Context(), user, admission.Single)
				require.NoError(t, err, user)
				release()
			}
		})
	}
}

// A user whose file is already being worked on is told to wait, and keeps the offer.
func TestAlbumSlot_busy(t *testing.T) {
	t.Parallel()
	ctx := tg.ContextWithUserID(t.Context(), docsbottest.TestUserID)
	files := &scriptedFiles{}
	budget := admission.New(1, nil, nil)
	_, release, err := budget.Acquire(ctx, docsbottest.TestUserID, admission.Single)
	require.NoError(t, err)
	defer release()
	c := New(Deps{Log: slog.New(slog.DiscardHandler), Files: files, Media: budget})
	b, events := recordingBot(t)

	pressAlbum(ctx, c, b)

	require.Equal(t, []string{"send:" + textMediaBusy}, events())
	require.Empty(t, files.held)
	_, kept := c.albums.peek("tok", 1)
	require.True(t, kept)
}

// pressAlbum offers the files "a" and "b" as a PDF and presses the button.
func pressAlbum(ctx context.Context, c *Converter, b *bot.Bot) {
	c.albums.put("tok", 1, convAlbum{user: docsbottest.TestUserID, images: []AlbumImage{{FileID: "a"}, {FileID: "b"}}})
	c.onAlbum(ctx, b, press{tgUser: 1, user: docsbottest.TestUserID, hasUser: true, chatID: 1, msgID: 10,
		data: callbackData{action: actAlbum, token: "tok"}})
}

// hangingUpload is a Bot API that takes an upload and never answers it. It records
// what the user is shown, as "<text>|<reply markup>", unless the call came too late.
type hangingUpload struct{ shown []string }

func (h *hangingUpload) Do(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/sendDocument") {
		<-r.Context().Done()
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	h.shown = append(h.shown, r.FormValue("text")+"|"+r.FormValue("reply_markup"))
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":5}}`))}, nil
}

// An upload that hangs is given up while the handler still has time to say so and to
// put the buttons back.
func TestAlbumWork_endsBeforeTheHandler(t *testing.T) {
	photo, err := os.ReadFile("../../../platform/convert/testdata/gps.jpg")
	require.NoError(t, err)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID), tg.HandlerTimeout)
		defer cancel()
		api := &hangingUpload{}
		b, err := bot.New("123:ABC", bot.WithHTTPClient(time.Minute, api), bot.WithSkipGetMe())
		require.NoError(t, err)
		svc, repo := docsbottest.NewDeps(docsbottest.FakeStorage{})
		files := &scriptedFiles{data: map[string][]byte{"a": photo}}
		c := New(Deps{Log: slog.New(slog.DiscardHandler), Svc: svc, Files: files})
		c.albums.put("tok", 1, convAlbum{user: docsbottest.TestUserID, images: []AlbumImage{{FileID: "a"}}})
		offer := &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{{{Text: BtnAlbumPDF, CallbackData: AlbumCB("tok")}}}}

		c.onAlbum(ctx, b, press{tgUser: 1, user: docsbottest.TestUserID, hasUser: true, chatID: 1, msgID: 10,
			msg: &models.Message{ID: 10, ReplyMarkup: offer}, data: callbackData{action: actAlbum, token: "tok"}})

		require.NoError(t, ctx.Err(), "the handler has time left")
		require.Len(t, api.shown, 2)
		require.Contains(t, api.shown[1], fmt.Sprintf(textSendUnsure, BtnAlbumPDF))
		require.Contains(t, api.shown[1], AlbumCB("tok"))
		_, kept := c.albums.peek("tok", 1)
		require.True(t, kept)
		require.Empty(t, repo.Events)
	})
}
