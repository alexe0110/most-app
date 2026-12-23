package stickerbot_test

import (
	"bytes"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestTrack(t *testing.T) {
	t.Parallel()
	sent := stickerbot.Event{User: alice.ID, Name: stickerbot.EventInvoiceSent, Props: stickerbot.EventProps{
		Entry: stickerbot.EntryLimit, Product: stickerbot.MosaicProduct,
	}}
	tests := []struct {
		name string
		fail error
		want []stickerbottest.EventEntry
		log  string
	}{
		{name: "recorded", want: []stickerbottest.EventEntry{{User: sent.User, Name: sent.Name, Props: sent.Props, At: clockStart}}},
		{name: "a failed write is only logged", fail: errors.New("db down"), log: "record event"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var log bytes.Buffer
			e := newEnv(stickerbottest.FakeConverter{}, stickerbot.WithLogger(slog.New(slog.NewTextHandler(&log, nil))))
			e.repo.Fail("RecordEvent", tt.fail)

			e.svc.Track(t.Context(), sent)

			require.Equal(t, tt.want, e.repo.Events)
			require.Contains(t, log.String(), tt.log)
			require.Equal(t, tt.log == "", log.Len() == 0)
		})
	}
}

// A write that hangs does not hold its scenario for long.
func TestTrackIsBounded(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	gate := e.repo.Block("RecordEvent")
	t.Cleanup(gate.Release)
	done := make(chan error, 1)
	go func() {
		e.svc.Track(t.Context(), stickerbot.Event{Name: stickerbot.EventMosaicOffered})
		done <- nil
	}()

	deadline := gate.RequireEntered(t)

	require.False(t, deadline.IsZero())
	require.LessOrEqual(t, time.Until(deadline), 2*time.Second)
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, done))
}
