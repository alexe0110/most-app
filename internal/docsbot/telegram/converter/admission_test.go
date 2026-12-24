package converter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/tg"
)

type admissionFiles struct {
	started chan bool
}

func (f admissionFiles) DownloadLimited(ctx context.Context, _ string, _ int) ([]byte, string, error) {
	f.started <- admission.Held(ctx)
	return nil, "", errors.New("synthetic file failure")
}

func pdfUpdate(user int64) *models.Update {
	return &models.Update{Message: &models.Message{
		From:     &models.User{ID: user},
		Chat:     models.Chat{ID: user, Type: models.ChatTypePrivate},
		Document: &models.Document{FileID: "pdf", MimeType: mimePDF},
	}}
}

func TestMediaWaitForDialogueLockDoesNotBlockAnotherUser(t *testing.T) {
	b, _ := recordingBot(t)
	files := admissionFiles{started: make(chan bool, 2)}
	c := New(Deps{Log: slog.New(slog.DiscardHandler), Files: files, Media: admission.New(1, nil, nil)})
	require.True(t, c.sessions.start(1))
	c.sessions.update(1, func(s *session) {
		s.step = stepCollectPDF
		s.msgID = 10
		s.images = []pendingImage{{fileID: "photo"}}
	})
	require.True(t, c.sessions.start(2))
	c.sessions.update(2, func(s *session) { s.step = stepAwaitPDF })
	unlock := sync.OnceFunc(c.dialogue.lock(1))
	defer unlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); c.finishPDF(ctx, b, press{tgUser: 1, chatID: 1, msgID: 10}) }()
	defer func() { cancel(); unlock(); <-done }()
	require.Eventually(t, func() bool { return c.dialogue.busy(1) }, time.Second, time.Millisecond)
	// A reserves its user while waiting for a slow UI action, but cannot
	// occupy B's process capacity.
	_, _, err := c.media.Acquire(t.Context(), mediaUser(t.Context(), 1), admission.Single)
	require.ErrorIs(t, err, admission.ErrUserBusy)
	bCtx, bCancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer bCancel()
	c.onDocument(bCtx, b, pdfUpdate(2))
	select {
	case held := <-files.started:
		require.True(t, held)
	default:
		t.Fatal("another user could not enter media processing")
	}
}

func TestPDFDownloadAdmissionAtActualStep(t *testing.T) {
	b, _ := recordingBot(t)
	files := admissionFiles{started: make(chan bool, 1)}
	c := New(Deps{Log: slog.New(slog.DiscardHandler), Files: files})
	require.True(t, c.sessions.start(1))
	old, ok := c.sessions.live(1)
	require.True(t, ok)
	require.Equal(t, stepChooseAction, old.step)
	// Another update advances the dialogue after the router reads its old step.
	c.sessions.update(1, func(s *session) { s.step = stepAwaitPDF })
	c.onDocument(t.Context(), b, pdfUpdate(1))
	select {
	case held := <-files.started:
		require.True(t, held, "the actual heavy handler must own the lease")
	default:
		t.Fatal("the actual PDF path did not run")
	}
	_, err := c.download(t.Context(), "not-admitted")
	require.ErrorIs(t, err, admission.ErrBusy)
	require.Empty(t, files.started)
}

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

// multiFileOp is an operation over the files "a" and "b".
type multiFileOp struct {
	name  string
	input []byte // each file, unless the ending replaces it
	open  func(t *testing.T, c *Converter)
	run   func(ctx context.Context, c *Converter, b *bot.Bot)
	kept  func(c *Converter) bool // the input is still there for another try
}

func openSession(t *testing.T, c *Converter, at step, fill func(*session)) {
	t.Helper()
	require.True(t, c.sessions.start(1))
	c.sessions.update(1, func(s *session) {
		s.step, s.msgID = at, 10
		fill(s)
	})
}

func sessionAt(c *Converter, at step) bool {
	s, ok := c.sessions.live(1)
	return ok && s.step == at
}

func multiFileOps(t *testing.T) []multiFileOp {
	t.Helper()
	photo := convertFixture(t, "gps.jpg")
	return []multiFileOp{
		{
			name: "photos to PDF", input: photo,
			open: func(t *testing.T, c *Converter) {
				openSession(t, c, stepCollectPDF, func(s *session) {
					s.images = []pendingImage{{msgID: 1, fileID: "a"}, {msgID: 2, fileID: "b"}}
				})
			},
			run: func(ctx context.Context, c *Converter, b *bot.Bot) {
				c.finishPDF(ctx, b, press{tgUser: 1, chatID: 1, msgID: 10})
			},
			kept: func(c *Converter) bool { return sessionAt(c, stepCollectPDF) },
		},
		{
			name: "merge", input: onePagePDF(t),
			open: func(t *testing.T, c *Converter) {
				openSession(t, c, stepMergePDF, func(s *session) { s.pdfs = []pdfPart{{fileID: "a"}, {fileID: "b"}} })
			},
			run: func(ctx context.Context, c *Converter, b *bot.Bot) {
				c.finishMerge(ctx, b, press{tgUser: 1, chatID: 1, msgID: 10})
			},
			kept: func(c *Converter) bool { return sessionAt(c, stepMergePDF) },
		},
		{
			name: "album to PDF", input: photo,
			open: func(_ *testing.T, c *Converter) {
				c.albums.put("tok", 1, convAlbum{user: docsbottest.TestUserID, images: []AlbumImage{{FileID: "a"}, {FileID: "b"}}})
			},
			run: func(ctx context.Context, c *Converter, b *bot.Bot) {
				c.onAlbum(ctx, b, press{tgUser: 1, user: docsbottest.TestUserID, hasUser: true, chatID: 1, msgID: 10,
					data: callbackData{action: convActAlbum, args: []string{"tok"}}})
			},
			kept: func(c *Converter) bool { _, ok := c.albums.peek("tok", 1); return ok },
		},
	}
}

// outcome is what the user reads last and whether the input stays.
type outcome struct {
	says string // "" when nothing can be shown
	kept bool
}

// However an operation over several files ends, it fetches them under its slot
// and one shared deadline, and then frees the slot for the next user and for
// this one.
func TestMediaSlot_freedHoweverAMultiFileOperationEnds(t *testing.T) {
	t.Parallel()
	const half = convert.MaxInputBytes/2 + 1
	var (
		failed      = outcome{textConvertDownloadFailed, true}
		mergeTooBig = outcome{says: pdfTooLargeText()}
		albumTooBig = outcome{fmt.Sprintf(textAlbumTooBig, 20), true}
		done        = outcome{says: textConvertDone} // the fake refuses the delete
	)
	endings := []struct {
		name  string
		spoil func(f *scriptedFiles)
		want  [3]outcome // in the order of multiFileOps
	}{
		{"done", func(*scriptedFiles) {}, [3]outcome{done, done, done}},
		{"the first file is too large", func(f *scriptedFiles) { f.data["a"] = make([]byte, convert.MaxInputBytes+1) },
			[3]outcome{failed, mergeTooBig, albumTooBig}},
		{"the second overflows the total", func(f *scriptedFiles) { f.data["a"], f.data["b"] = make([]byte, half), make([]byte, half) },
			[3]outcome{{says: fmt.Sprintf(textPhotosOverLimit, 20)}, mergeTooBig, albumTooBig}},
		{"the second download fails", func(f *scriptedFiles) { f.errs["b"] = errors.New("connection reset") },
			[3]outcome{failed, failed, failed}},
		{"the download deadline passes", func(f *scriptedFiles) { f.errs["b"] = context.DeadlineExceeded },
			[3]outcome{failed, failed, failed}},
		{"the handler is cancelled", func(f *scriptedFiles) { f.cancelAt = "b" },
			[3]outcome{{kept: true}, {kept: true}, {kept: true}}},
		{"an empty file", func(f *scriptedFiles) { f.data["b"] = nil },
			[3]outcome{{textConvertUnsupported, true}, {says: textPDFInvalid}, {textConvertUnsupported, true}}},
	}
	for i, op := range multiFileOps(t) {
		for _, end := range endings {
			t.Run(op.name+"/"+end.name, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithCancel(tg.ContextWithUserID(t.Context(), docsbottest.TestUserID))
				defer cancel()
				files := &scriptedFiles{data: map[string][]byte{"a": op.input, "b": op.input}, errs: map[string]error{}, cancel: cancel}
				end.spoil(files)
				svc, _ := docsbottest.NewDeps(docsbottest.FakeStorage{})
				budget := admission.New(1, nil, nil)
				c := New(Deps{Log: slog.New(slog.DiscardHandler), Svc: svc, Files: files, Media: budget})
				b, events := recordingBot(t)
				op.open(t, c)

				op.run(ctx, c, b)

				requireDownloadsOfOneOperation(t, files)
				shown := events()
				require.NotEmpty(t, shown)
				require.Contains(t, shown[len(shown)-1], end.want[i].says)
				require.Equal(t, end.want[i].kept, op.kept(c))
				for _, user := range []string{"another", string(docsbot.UserID(docsbottest.TestUserID))} {
					_, release, err := budget.Acquire(t.Context(), user, admission.Single)
					require.NoError(t, err, user)
					release()
				}
			})
		}
	}
}

func requireDownloadsOfOneOperation(t *testing.T, files *scriptedFiles) {
	t.Helper()
	require.NotEmpty(t, files.held)
	require.NotContains(t, files.held, false, "bytes are loaded only under a slot")
	require.False(t, files.deadlines[0].IsZero())
	require.Len(t, slices.CompactFunc(files.deadlines, time.Time.Equal), 1, "one deadline for all the files")
}
