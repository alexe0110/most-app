package tg

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/go-telegram/bot/models"
)

const (
	webhookPath       = "/tg/webhook"
	updateQueueSize   = 1024
	updateWorkers     = 32
	maxUpdateBody     = 1 << 20
	checkoutQueueSize = 32
	checkoutWorkers   = 4
	admissionTimeout  = 250 * time.Millisecond
)

type updateInbox struct {
	gate             sync.RWMutex
	closed           bool
	items, checkouts chan *models.Update
}

func newUpdateInbox() *updateInbox {
	return &updateInbox{
		items:     make(chan *models.Update, updateQueueSize),
		checkouts: make(chan *models.Update, checkoutQueueSize),
	}
}

func (q *updateInbox) submit(intake, request context.Context, upd *models.Update) bool {
	request, cancel := context.WithTimeout(request, admissionTimeout)
	defer cancel()
	q.gate.RLock()
	defer q.gate.RUnlock()
	if q.closed || intake.Err() != nil || request.Err() != nil {
		return false
	}
	lane := q.items
	if upd.PreCheckoutQuery != nil {
		lane = q.checkouts
	}
	select {
	case lane <- upd:
		return true
	case <-intake.Done():
		return false
	case <-request.Done():
		return false
	}
}

func (q *updateInbox) close() {
	// The intake context must be cancelled first to unblock full-queue writers.
	q.gate.Lock()
	defer q.gate.Unlock()
	q.closed = true
	close(q.items)
	close(q.checkouts)
}

func (q *updateInbox) start(ctx context.Context, process func(context.Context, *models.Update)) <-chan struct{} {
	done := make(chan struct{})
	var workers sync.WaitGroup
	// Telegram must get an answer to pre-checkout within ten seconds, so
	// regular handlers cannot occupy its workers.
	startUpdateWorkers(ctx, &workers, q.checkouts, checkoutWorkers, process)
	startUpdateWorkers(ctx, &workers, q.items, updateWorkers, process)
	go func() {
		workers.Wait()
		close(done)
	}()
	return done
}

func startUpdateWorkers(ctx context.Context, workers *sync.WaitGroup, lane <-chan *models.Update, count int, process func(context.Context, *models.Update)) {
	for range count {
		workers.Go(func() {
			for upd := range lane {
				if ctx.Err() != nil {
					return
				}
				process(ctx, upd)
			}
		})
	}
}

func (b *Bot) receiveWebhook(intake context.Context, inbox *updateInbox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body := http.MaxBytesReader(w, r.Body, maxUpdateBody)
		raw, err := io.ReadAll(body)
		if err != nil {
			logErrorKind(b.log, "read webhook update", err)
			status := http.StatusBadRequest
			var size *http.MaxBytesError
			var timeout net.Error
			switch {
			case errors.As(err, &size):
				status = http.StatusRequestEntityTooLarge
			case errors.As(err, &timeout) && timeout.Timeout():
				status = http.StatusRequestTimeout
			}
			http.Error(w, http.StatusText(status), status)
			return
		}
		upd, err := decodeUpdate(raw)
		if err != nil || upd.ID == 0 {
			logErrorKind(b.log, "decode webhook update", err)
			http.Error(w, "invalid update", http.StatusBadRequest)
			return
		}
		if !inbox.submit(intake, r.Context(), upd) {
			http.Error(w, "update intake unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func webhookHandler(secret string, inner http.HandlerFunc) http.HandlerFunc {
	want := []byte(secret)
	return func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		inner(w, r)
	}
}

func decodeUpdate(raw json.RawMessage) (*models.Update, error) {
	upd := &models.Update{}
	if err := json.Unmarshal(raw, upd); err != nil {
		// A malformed payload can fail before its ID is read. Recover the ID
		// independently so polling can acknowledge it and move to the next one.
		var head struct {
			ID int64 `json:"update_id"`
		}
		if json.Unmarshal(raw, &head) == nil {
			upd.ID = head.ID
		}
		return upd, err
	}
	if upd.ID == 0 {
		return upd, errors.New("missing update_id")
	}
	return upd, nil
}
