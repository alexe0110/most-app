package stickerbot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
)

type admissionFiles struct{ started chan string }

func (f admissionFiles) Download(_ context.Context, fileID string) ([]byte, error) {
	f.started <- fileID
	return nil, errors.New("synthetic download failure")
}

func TestMediaWaitForPackLockDoesNotBlockAnotherUser(t *testing.T) {
	budget := admission.New(1, nil, nil)
	files := admissionFiles{started: make(chan string, 2)}
	s := &Service{locks: newUserLocks(), media: budget, files: files}
	unlock, err := s.locks.lock(t.Context(), "a")
	require.NoError(t, err)
	defer unlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.AddSticker(ctx, User{ID: "a"}, Picture{FileID: "a"}, []string{"x"})
		done <- err
	}()
	require.Eventually(t, func() bool {
		s.locks.mu.Lock()
		defer s.locks.mu.Unlock()
		return s.locks.m["a"].refs == 2
	}, time.Second, time.Millisecond)
	_, err = s.AddSticker(t.Context(), User{ID: "a"}, Picture{FileID: "duplicate"}, []string{"x"})
	require.ErrorIs(t, err, admission.ErrUserBusy)
	bCtx, bCancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer bCancel()
	_, err = s.AddSticker(bCtx, User{ID: "b"}, Picture{FileID: "b"}, []string{"x"})
	require.ErrorContains(t, err, "synthetic download failure")
	require.Equal(t, "b", <-files.started)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
}
