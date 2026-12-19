package tg

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

func TestWebhookHandler_secret(t *testing.T) {
	const secret = "s3cr3t"

	tests := []struct {
		name         string
		header       string // "" means no header sent
		wantCode     int
		wantDelegate bool
	}{
		{"missing secret", "", http.StatusUnauthorized, false},
		{"wrong secret", "nope", http.StatusUnauthorized, false},
		{"correct secret", secret, http.StatusOK, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var delegated bool
			inner := func(w http.ResponseWriter, _ *http.Request) {
				delegated = true
				w.WriteHeader(http.StatusOK)
			}
			h := webhookHandler(secret, inner)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, webhookPath, strings.NewReader("{}"))
			if tt.header != "" {
				req.Header.Set("X-Telegram-Bot-Api-Secret-Token", tt.header)
			}
			rec := httptest.NewRecorder()

			h(rec, req)

			require.Equal(t, tt.wantCode, rec.Code)
			require.Equal(t, tt.wantDelegate, delegated, "delegates to the SDK handler only on a valid secret")
		})
	}
}

func TestReceiveWebhookAdmission(t *testing.T) {
	const valid = `{"update_id":1,"message":{"text":"private-message-text"}}`
	tests := []struct {
		name, body  string
		stopIntake  bool
		wantStatus  int
		wantPending int
	}{
		{"valid", valid, false, http.StatusOK, 1},
		{"stopped", valid, true, http.StatusServiceUnavailable, 0},
		{"malformed", `{"message":{"text":"private-message-text","message_id":"x"}}`, false, http.StatusBadRequest, 0},
		{"missing id", `{"message":{"text":"private-message-text"}}`, false, http.StatusBadRequest, 0},
		{"oversized", strings.Repeat(" ", maxUpdateBody+1), false, http.StatusRequestEntityTooLarge, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inbox := newUpdateInbox()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.stopIntake {
				cancel()
			}
			var logs bytes.Buffer
			b := &Bot{log: slog.New(slog.NewJSONHandler(&logs, nil))}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, webhookPath, strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			b.receiveWebhook(ctx, inbox)(rec, req)
			require.Equal(t, tt.wantStatus, rec.Code)
			require.Len(t, inbox.items, tt.wantPending)
			require.NotContains(t, logs.String(), "private-message-text")
		})
	}
}

func TestReceiveWebhookRejectsWaitingUpdateOnShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inbox := newUpdateInbox()
		inbox.items = make(chan *models.Update, 1)
		inbox.items <- &models.Update{ID: 1}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		b := &Bot{log: discardLog()}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, webhookPath, strings.NewReader(`{"update_id":2}`))
		rec := httptest.NewRecorder()
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			b.receiveWebhook(ctx, inbox)(rec, req)
		}()
		synctest.Wait()
		select {
		case <-finished:
			t.Fatal("the webhook returned before the inbox had a free slot or shutdown had begun")
		default:
		}

		cancel()
		inbox.close()
		<-finished
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Len(t, inbox.items, 1)
		require.Equal(t, int64(1), (<-inbox.items).ID)
	})
}

func TestReceiveWebhookFullLane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inbox := newUpdateInbox()
		inbox.items = make(chan *models.Update, 1)
		inbox.items <- &models.Update{ID: 1}
		b := &Bot{log: discardLog()}
		handler := b.receiveWebhook(t.Context(), inbox)
		start := time.Now()
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, webhookPath, strings.NewReader(`{"update_id":2}`)))
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Equal(t, admissionTimeout, time.Since(start))
		require.Len(t, inbox.items, 1)

		rec = httptest.NewRecorder()
		handler(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, webhookPath, strings.NewReader(`{"update_id":3,"pre_checkout_query":{"id":"query"}}`)))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, admissionTimeout, time.Since(start))
		require.Equal(t, int64(3), (<-inbox.checkouts).ID)
	})
}

func TestReceiveWebhookCancelledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b := &Bot{log: discardLog()}
	inbox := newUpdateInbox()
	rec := httptest.NewRecorder()
	b.receiveWebhook(t.Context(), inbox)(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, webhookPath, strings.NewReader(`{"update_id":2}`)))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Empty(t, inbox.items)
}

func TestReceiveWebhookCancelsWhileWaitingForLane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		inbox := newUpdateInbox()
		inbox.items = make(chan *models.Update, 1)
		inbox.items <- &models.Update{ID: 1}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		b := &Bot{log: discardLog()}
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			b.receiveWebhook(t.Context(), inbox)(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, webhookPath, strings.NewReader(`{"update_id":2}`)))
		}()
		synctest.Wait()
		cancel()
		<-done
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Len(t, inbox.items, 1)
		require.Equal(t, int64(1), (<-inbox.items).ID)
	})
}
