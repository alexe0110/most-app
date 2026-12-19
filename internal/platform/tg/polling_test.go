package tg

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestSubmitPolled(t *testing.T) {
	tests := []struct {
		name, batch string
		wantIDs     []int64
		wantOffset  int64
		wantStuck   bool
	}{
		{"valid after malformed", `[{"message":{"text":"private-text"}},{"update_id":3}]`, []int64{3}, 4, false},
		{"malformed with ID", `[{"update_id":3,"message":{"text":"private-text","message_id":"bad"}}]`, nil, 4, false},
		{"unknown trailing ID", `[{"update_id":3},{"message":{"text":"private-text"}}]`, []int64{3}, 4, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var batch []json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(tt.batch), &batch))
			var logs bytes.Buffer
			b := &Bot{log: slog.New(slog.NewJSONHandler(&logs, nil))}
			inbox := newUpdateInbox()
			offset, stuck := b.submitPolled(t.Context(), inbox, batch, 1, NewTTLMap[int64, struct{}](pollCheckoutTTL, pollBatchLimit, time.Now))
			require.Equal(t, tt.wantOffset, offset)
			require.Equal(t, tt.wantStuck, stuck)
			require.Len(t, inbox.items, len(tt.wantIDs))
			for _, id := range tt.wantIDs {
				require.Equal(t, id, (<-inbox.items).ID)
			}
			require.NotContains(t, logs.String(), "private-text")
		})
	}
}

func TestPollCancelsInFlightRequest(t *testing.T) {
	started := make(chan struct{})
	requestDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		close(started)
		select {
		case <-r.Context().Done():
			close(requestDone)
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &Bot{log: discardLog()}
	inbox := newUpdateInbox()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		b.poll(ctx, inbox, &http.Client{Timeout: 10 * time.Second}, server.URL)
	}()
	waitSignal(t, started)
	cancel()
	waitSignal(t, requestDone)
	waitSignal(t, finished)
	require.Empty(t, inbox.items)
}

func TestPolledCheckoutBypassesFullInbox(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &Bot{log: discardLog()}
		inbox := newUpdateInbox()
		inbox.items = make(chan *models.Update, 1)
		inbox.items <- &models.Update{ID: 3}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		batch := []json.RawMessage{
			json.RawMessage(`{"update_id":4}`),
			json.RawMessage(`{"update_id":5,"pre_checkout_query":{"id":"query"}}`),
		}
		offset := make(chan int64, 1)
		go func() {
			next, _ := b.submitPolled(ctx, inbox, batch, 4, NewTTLMap[int64, struct{}](pollCheckoutTTL, pollBatchLimit, time.Now))
			offset <- next
		}()
		synctest.Wait()
		require.Len(t, inbox.checkouts, 1)
		require.Equal(t, int64(5), (<-inbox.checkouts).ID)
		cancel()
		require.Equal(t, int64(4), <-offset)
	})
}

func TestSubmitPolledRetriesRejectedPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &Bot{log: discardLog()}
		inbox := newUpdateInbox()
		inbox.items = make(chan *models.Update, 1)
		inbox.items <- &models.Update{ID: 3}
		batch := []json.RawMessage{
			json.RawMessage(`{"update_id":4}`),
			json.RawMessage(`{"update_id":5,"pre_checkout_query":{"id":"query"}}`),
		}
		checkouts := NewTTLMap[int64, struct{}](pollCheckoutTTL, pollBatchLimit, time.Now)
		offset, stuck := b.submitPolled(t.Context(), inbox, batch, 4, checkouts)
		require.True(t, stuck)
		require.Equal(t, int64(4), offset)
		require.Equal(t, int64(5), (<-inbox.checkouts).ID)

		require.Equal(t, int64(3), (<-inbox.items).ID)
		offset, stuck = b.submitPolled(t.Context(), inbox, batch, offset, checkouts)
		require.False(t, stuck)
		require.Equal(t, int64(6), offset)
		require.Equal(t, int64(4), (<-inbox.items).ID)
		require.Empty(t, inbox.checkouts)
		require.Zero(t, checkouts.Len())
	})
}

func TestSubmitPolledDoesNotAcknowledgeFullCheckoutLane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &Bot{log: discardLog()}
		inbox := newUpdateInbox()
		inbox.checkouts = make(chan *models.Update, 1)
		inbox.checkouts <- &models.Update{ID: 2}
		batch := []json.RawMessage{
			json.RawMessage(`{"update_id":4}`),
			json.RawMessage(`{"update_id":5,"pre_checkout_query":{"id":"query"}}`),
		}
		checkouts := NewTTLMap[int64, struct{}](pollCheckoutTTL, pollBatchLimit, time.Now)
		offset, stuck := b.submitPolled(t.Context(), inbox, batch, 4, checkouts)
		require.True(t, stuck)
		require.Equal(t, int64(5), offset)
		require.Equal(t, int64(4), (<-inbox.items).ID)
		require.Equal(t, int64(2), (<-inbox.checkouts).ID)
	})
}
