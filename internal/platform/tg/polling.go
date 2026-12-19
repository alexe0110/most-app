package tg

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"
)

const (
	pollTimeout    = 50 * time.Second
	pollBatchLimit = 100
	pollBodyLimit  = pollBatchLimit * maxUpdateBody
	// Telegram retains pending updates for at most 24 hours.
	pollCheckoutTTL = 24 * time.Hour
)

type pollResponse struct {
	OK         bool              `json:"ok"`
	Result     []json.RawMessage `json:"result"`
	ErrorCode  int               `json:"error_code"`
	Parameters struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

func (b *Bot) startPolling(ctx context.Context, inbox *updateInbox) <-chan struct{} {
	done := make(chan struct{})
	if b.cfg.Mode == ModeWebhook {
		close(done)
		return done
	}
	client := &http.Client{Timeout: pollTimeout + 5*time.Second}
	go func() {
		defer close(done)
		b.poll(ctx, inbox, client, "https://api.telegram.org/bot"+b.cfg.Token+"/getUpdates")
	}()
	return done
}

func (b *Bot) poll(ctx context.Context, inbox *updateInbox, client *http.Client, endpoint string) {
	var delay time.Duration
	var offset int64 = 1
	// An admitted checkout beyond a rejected ordinary update can appear again
	// on the next poll. Keep only IDs, never the update payload.
	checkouts := NewTTLMap[int64, struct{}](pollCheckoutTTL, pollBatchLimit, time.Now)
	for ctx.Err() == nil {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
		result, err := getUpdates(ctx, client, endpoint, offset)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			logErrorKind(b.log, "get telegram updates", err)
			delay = pollBackoff(delay)
		case !result.OK:
			b.log.ErrorContext(ctx, "get telegram updates rejected", "code", result.ErrorCode)
			delay = pollBackoff(delay)
			if result.Parameters.RetryAfter > 0 {
				delay = time.Duration(result.Parameters.RetryAfter) * time.Second
			}
		default:
			next, stuck := b.submitPolled(ctx, inbox, result.Result, offset, checkouts)
			offset = next
			if stuck {
				delay = min(pollBackoff(delay), time.Second)
			} else {
				delay = 0
			}
		}
	}
}

func (b *Bot) submitPolled(ctx context.Context, inbox *updateInbox, raws []json.RawMessage, offset int64, checkouts *TTLMap[int64, struct{}]) (int64, bool) {
	type polledUpdate struct {
		update *models.Update
		valid  bool
	}
	batch := make([]polledUpdate, 0, len(raws))
	for _, raw := range raws {
		upd, err := decodeUpdate(raw)
		if err != nil {
			logErrorKind(b.log, "decode polled update", err)
		}
		batch = append(batch, polledUpdate{update: upd, valid: err == nil})
	}
	// Admit checkouts first, even when earlier ordinary updates are waiting
	// for space. Acknowledge only the prefix admitted in the second pass.
	for _, item := range batch {
		if !item.valid || item.update.PreCheckoutQuery == nil {
			continue
		}
		if _, admitted := checkouts.Get(item.update.ID); admitted {
			continue
		}
		if !inbox.submit(ctx, ctx, item.update) {
			break
		}
		checkouts.Set(item.update.ID, struct{}{})
	}
	stuck := false
	for _, item := range batch {
		upd := item.update
		stuck = upd.ID == 0
		if stuck {
			continue
		}
		if item.valid {
			if upd.PreCheckoutQuery != nil {
				if _, admitted := checkouts.Take(upd.ID); !admitted {
					return offset, true
				}
			} else if !inbox.submit(ctx, ctx, upd) {
				return offset, true
			}
		}
		offset = upd.ID + 1
	}
	return offset, stuck
}

func getUpdates(ctx context.Context, client *http.Client, endpoint string, offset int64) (pollResponse, error) {
	var result pollResponse
	form := url.Values{
		"offset":  {strconv.FormatInt(offset, 10)},
		"limit":   {strconv.Itoa(pollBatchLimit)},
		"timeout": {strconv.FormatInt(int64(pollTimeout/time.Second), 10)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return result, PrivateAPIError("build getUpdates request", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return result, PrivateAPIError("getUpdates request", err)
	}
	defer func() { _ = resp.Body.Close() }() // The response has no pending writes.
	err = json.NewDecoder(io.LimitReader(resp.Body, pollBodyLimit)).Decode(&result)
	if err != nil {
		return result, fmt.Errorf("decode getUpdates response: %w", err)
	}
	return result, nil
}

func pollBackoff(delay time.Duration) time.Duration {
	if delay == 0 {
		return 100 * time.Millisecond
	}
	return min(2*delay, 5*time.Second)
}
