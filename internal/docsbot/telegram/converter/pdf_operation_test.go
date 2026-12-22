package converter

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

// countingFiles serves one file and counts how often it is fetched.
type countingFiles struct {
	data  []byte
	count *atomic.Int32
}

func (f countingFiles) DownloadLimited(context.Context, string, int) ([]byte, string, error) {
	f.count.Add(1)
	return f.data, "", nil
}

// rangeUpdate is a page range typed by user 1.
func rangeUpdate(text string) *models.Update {
	return &models.Update{Message: &models.Message{
		From: &models.User{ID: 1},
		Chat: models.Chat{ID: 1, Type: models.ChatTypePrivate},
		Text: text,
	}}
}

// A checked file saves the download and the media slot until the operation runs. A
// range is refused at once by a known page count, and by the file without one.
func TestConverter_pdfPageCountKnownOrNot(t *testing.T) {
	t.Parallel()
	const user, menuMsg = int64(1), 10
	tests := []struct {
		name      string
		at        step
		op        string // the pressed operation; at stepAwaitRange the one in progress
		text      string // the typed range at stepAwaitRange
		pages     int
		mediaBusy bool // the user already holds a media slot
		expired   bool
		downloads int32
		wantStep  step
		wantAlive bool
		wantLast  string
	}{
		{name: "known", at: stepPDFMenu, op: opKeep, pages: 1, wantStep: stepAwaitRange, wantAlive: true, wantLast: "edit:" + textPDFKeepPrompt},
		{name: "known, no media slot", at: stepPDFMenu, op: opDrop, pages: 1, mediaBusy: true, wantStep: stepAwaitRange, wantAlive: true, wantLast: "edit:" + textPDFDropPrompt},
		{name: "known, merge", at: stepPDFMenu, op: opMerge, pages: 1, wantStep: stepMergePDF, wantAlive: true, wantLast: "edit:" + textPDFMergePrompt},
		{name: "rotation needs a media slot", at: stepPDFMenu, op: opRotate, pages: 1, mediaBusy: true, wantStep: stepPDFMenu, wantAlive: true, wantLast: "send:" + textMediaBusy},
		{name: "expired at the menu", at: stepPDFMenu, op: opKeep, pages: 1, expired: true, wantLast: "send:" + textStale},
		{name: "bad range, known", at: stepAwaitRange, op: opKeep, text: "2", pages: 1, mediaBusy: true, wantStep: stepAwaitRange, wantAlive: true, wantLast: "send:" + textPDFBadRange},
		{name: "bad range, unknown", at: stepAwaitRange, op: opKeep, text: "2", downloads: 1, wantStep: stepAwaitRange, wantAlive: true, wantLast: "send:" + textPDFBadRange},
		{name: "good range needs a media slot", at: stepAwaitRange, op: opKeep, text: "1", pages: 1, mediaBusy: true, wantStep: stepAwaitRange, wantAlive: true, wantLast: "send:" + textMediaBusy},
		{name: "expired at the range", at: stepAwaitRange, op: opKeep, text: "2", pages: 1, expired: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, events := recordingBot(t)
			files := countingFiles{data: onePagePDF(t), count: &atomic.Int32{}}
			c := New(Deps{Log: slog.New(slog.DiscardHandler), Files: files, Media: admission.New(1, nil, nil)})
			now := time.Now()
			c.sessions.now = func() time.Time { return now }
			require.True(t, c.sessions.start(user))
			c.sessions.update(user, func(s *session) {
				s.step, s.pdfOp, s.msgID = tt.at, tt.op, menuMsg
				s.pdfs = []pdfPart{{fileID: "f", size: len(files.data), pages: tt.pages}}
			})
			if tt.mediaBusy {
				_, release, err := c.media.Acquire(t.Context(), mediaUser(t.Context(), user), admission.Single)
				require.NoError(t, err)
				defer release()
			}
			if tt.expired {
				now = now.Add(sessionTTL + time.Second)
			}

			if tt.at == stepAwaitRange {
				c.onRange(t.Context(), b, rangeUpdate(tt.text))
			} else {
				c.onSessionPDFOp(t.Context(), b, press{chatID: user, tgUser: user, msgID: menuMsg, hasMsg: true}, tt.op)
			}

			require.Equal(t, tt.downloads, files.count.Load())
			sess, alive := c.sessions.live(user)
			require.Equal(t, tt.wantAlive, alive)
			require.Equal(t, tt.wantStep, sess.step)
			last := ""
			if ev := events(); len(ev) > 0 {
				last = ev[len(ev)-1]
			}
			require.Equal(t, tt.wantLast, last)
		})
	}
}

// A tap that waits while another press works on the dialogue answers to what that
// press left behind.
func TestConverter_tapBehindAnotherPress(t *testing.T) {
	t.Parallel()
	const user, menuMsg = int64(1), 10
	parts := func(n int) []pdfPart { return slices.Repeat([]pdfPart{{fileID: "f", size: 1, pages: 3}}, n) }
	leave := func(s session) func(c *Converter) {
		return func(c *Converter) { c.sessions.restore(user, s) }
	}
	tests := []struct {
		name  string
		op    string             // of the waiting tap
		first func(c *Converter) // what the other press, which holds the session, leaves
		want  []string
	}{
		{"the menu became the range prompt", opKeep, leave(session{step: stepAwaitRange, pdfOp: opKeep, msgID: menuMsg, pdfs: parts(1)}), []string{"edit:" + textPDFKeepPrompt}},
		{"another operation won", opKeep, leave(session{step: stepAwaitRange, pdfOp: opDrop, msgID: menuMsg, pdfs: parts(1)}), []string{"edit:" + textPDFDropPrompt}},
		{"a rotation behind the merge prompt", opRotate, leave(session{step: stepMergePDF, pdfOp: opMerge, msgID: menuMsg, pdfs: parts(1)}), []string{"edit:" + textPDFMergePrompt}},
		{"the merge already has files", opMerge, leave(session{step: stepMergePDF, pdfOp: opMerge, msgID: menuMsg, pdfs: parts(2)}), []string{"edit:" + mergeAddedText(2)}},
		{"the prompt went out as a new message", opKeep, leave(session{step: stepAwaitRange, pdfOp: opKeep, msgID: menuMsg + 1, pdfs: parts(1)}), []string{"send:" + textStale}},
		{"a failed rotation returned the menu", opKeep, leave(session{step: stepPDFMenu, msgID: menuMsg, pdfs: parts(1)}), []string{"edit:" + textPDFKeepPrompt}},
		{"a failed rotation returned the menu to a second one", opRotate, leave(session{step: stepPDFMenu, msgID: menuMsg, pdfs: parts(1)}), nil},
		{"cancelled", opKeep, func(*Converter) {}, []string{"send:" + textStale}},
		{"replaced by a new /convert", opKeep, func(c *Converter) { c.sessions.start(user) }, []string{"send:" + textStale}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, events := recordingBot(t)
			c := New(Deps{Log: slog.New(slog.DiscardHandler)})
			unlock := c.dialogue.lock(user)
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.onSessionPDFOp(t.Context(), b, press{chatID: user, tgUser: user, msgID: menuMsg, hasMsg: true}, tt.op)
			}()
			require.Eventually(t, func() bool { return c.dialogue.busy(user) }, 5*time.Second, time.Millisecond)

			tt.first(c)
			unlock()
			<-done

			require.Equal(t, tt.want, events())
		})
	}
}

// A valid range does not touch the dialogue while a refusal of another message is
// moving it, and then works on the message the refusal left.
func TestConverter_goodRangeWaitsForARefusal(t *testing.T) {
	t.Parallel()
	const user = int64(1)
	b, events := recordingBot(t)
	files := countingFiles{data: onePagePDF(t), count: &atomic.Int32{}}
	c := New(Deps{Log: slog.New(slog.DiscardHandler), Files: files})
	require.True(t, c.sessions.start(user))
	c.sessions.update(user, func(s *session) { // no dialogue message yet: progress on it would be a new one
		s.step, s.pdfOp = stepAwaitRange, opKeep
		s.pdfs = []pdfPart{{fileID: "f", size: 1, pages: 1}}
	})
	unlock := c.dialogue.lock(user)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.onRange(t.Context(), b, rangeUpdate("1"))
	}()
	require.Eventually(t, func() bool { return c.dialogue.busy(user) }, 5*time.Second, time.Millisecond)

	require.True(t, c.sessions.has(user), "not claimed yet")
	require.Empty(t, events())
	c.sessions.setMsg(user, 11)
	unlock()
	<-done

	require.Equal(t, []string{"edit:" + textConvertProgress, "edit:" + textConvertDone}, events())
	require.Equal(t, int32(1), files.count.Load())
	require.False(t, c.sessions.has(user), "the result ended the session")
}

func TestConverter_twoBadRangesAtOnceAreBothAnswered(t *testing.T) {
	t.Parallel()
	const user = int64(1)
	b, events := recordingBot(t)
	files := countingFiles{count: &atomic.Int32{}}
	c := New(Deps{Log: slog.New(slog.DiscardHandler), Files: files})
	require.True(t, c.sessions.start(user))
	c.sessions.update(user, func(s *session) {
		s.step, s.pdfOp, s.msgID = stepAwaitRange, opKeep, 10
		s.pdfs = []pdfPart{{fileID: "f", size: 1, pages: 3}}
	})

	var wg sync.WaitGroup
	for _, text := range []string{"4", "abc"} {
		wg.Go(func() { c.onRange(t.Context(), b, rangeUpdate(text)) })
	}
	wg.Wait()

	require.Equal(t, []string{"send:" + textPDFBadRange, "send:" + textPDFBadRange}, events())
	require.Zero(t, files.count.Load())
	sess, ok := c.sessions.live(user)
	require.True(t, ok)
	require.Equal(t, stepAwaitRange, sess.step)
}

// A range that waits for the dialogue says nothing once the session it was typed
// for is gone.
func TestConverter_rangeForASessionThatMovedOn(t *testing.T) {
	t.Parallel()
	const user = int64(1)
	tests := []struct {
		name   string
		text   string
		moveOn func(c *Converter)
	}{
		{"bad, taken by a valid range", "4", func(c *Converter) { c.sessions.claim(user, 0, stepAwaitRange) }},
		{"bad, cancelled", "4", func(c *Converter) { c.sessions.end(user) }},
		{"bad, replaced by a new /convert", "4", func(c *Converter) { c.sessions.start(user) }},
		{"valid, taken by another one", "1", func(c *Converter) { c.sessions.claim(user, 0, stepAwaitRange) }},
		{"valid, cancelled", "1", func(c *Converter) { c.sessions.end(user) }},
		{"valid, replaced by a new /convert", "1", func(c *Converter) { c.sessions.start(user) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, events := recordingBot(t)
			c := New(Deps{Log: slog.New(slog.DiscardHandler)})
			require.True(t, c.sessions.start(user))
			c.sessions.update(user, func(s *session) {
				s.step, s.pdfOp = stepAwaitRange, opKeep
				s.pdfs = []pdfPart{{fileID: "f", size: 1, pages: 3}}
			})
			unlock := c.dialogue.lock(user)
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.onRange(t.Context(), b, rangeUpdate(tt.text))
			}()
			require.Eventually(t, func() bool { return c.dialogue.busy(user) }, 5*time.Second, time.Millisecond)

			tt.moveOn(c)
			unlock()
			<-done

			require.Empty(t, events())
		})
	}
}
