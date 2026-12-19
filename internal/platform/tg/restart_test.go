package tg

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestPollingRestartReplaysUnacknowledgedCheckout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &Bot{log: discardLog()}
		batch := []json.RawMessage{
			json.RawMessage(`{"update_id":4}`),
			json.RawMessage(`{"update_id":5,"pre_checkout_query":{"id":"query"}}`),
		}
		inbox := newUpdateInbox()
		inbox.items = make(chan *models.Update, 1)
		inbox.items <- &models.Update{ID: 3}
		checkouts := NewTTLMap[int64, struct{}](pollCheckoutTTL, pollBatchLimit, time.Now)
		offset, stuck := b.submitPolled(t.Context(), inbox, batch, 4, checkouts)
		require.True(t, stuck)
		require.Equal(t, int64(4), offset)

		// A new process has lost both the inbox and its admitted checkout IDs.
		// The checkout is still pending on Telegram because its offset never
		// advanced, so the new process must be able to handle it again.
		inbox = newUpdateInbox()
		checkouts = NewTTLMap[int64, struct{}](pollCheckoutTTL, pollBatchLimit, time.Now)
		offset, stuck = b.submitPolled(t.Context(), inbox, batch, offset, checkouts)
		require.False(t, stuck)
		require.Equal(t, int64(6), offset)
		require.Equal(t, int64(4), (<-inbox.items).ID)
		require.Equal(t, int64(5), (<-inbox.checkouts).ID)
	})
}
