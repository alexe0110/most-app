package converter

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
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
