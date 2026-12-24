package stickerbot_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

const bot = "most_stickers_bot"

var alice = stickerbot.User{ID: "user-1", TgID: 101}

// clockStart is the env's clock when a test begins.
var clockStart = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

// env is a service over fakes with a movable clock.
type env struct {
	svc  *stickerbot.Service
	repo *stickerbottest.FakeRepo
	sets *stickerbottest.FakeSets
	pay  *stickerbottest.FakePayments
	// files scripts the downloads.
	files *stickerbottest.Script
	mu    sync.Mutex
	now   time.Time
}

func newEnv(conv stickerbot.Converter, opts ...stickerbot.Option) *env {
	e := &env{now: clockStart, files: &stickerbottest.Script{}}
	e.repo = stickerbottest.NewFakeRepo(e.clock)
	registered(nil, e)
	e.sets = stickerbottest.NewFakeSets()
	e.pay = &stickerbottest.FakePayments{}
	e.svc = stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{Script: e.files}, Converter: conv, Sets: e.sets, Payments: e.pay, Feedback: e.repo,
	}, "@"+bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"}, append(opts, stickerbot.WithClock(e.clock))...)
	return e
}

func defaultEnv() *env { return newEnv(stickerbottest.FakeConverter{W: 800, H: 600}) }

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// pic is a picture as it is, without anything added.
func pic(fileID string) stickerbot.Picture { return stickerbot.Picture{FileID: fileID} }

// parallel runs fn n times at once, released together, for races (run with -race).
func parallel(n int, fn func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(i)
		}()
	}
	close(start)
	wg.Wait()
}

func proPayment(u stickerbot.User, charge string) stickerbot.Payment {
	return paymentFor(u, charge, stickerbot.ProOffer())
}

func paymentFor(u stickerbot.User, charge string, o stickerbot.Offer) stickerbot.Payment {
	return stickerbot.Payment{
		User: u.ID, TgUserID: u.TgID, ChargeID: charge, Payload: stickerbot.InvoicePayload(o.Product, u.TgID, clockStart),
		Currency: stars.Currency, Amount: o.Price,
	}
}

// fiveMosaics is the pack of mosaics. It is not on sale in the default env: a
// charge for it settles all the same.
func fiveMosaics() stickerbot.Offer {
	return stickerbot.Offer{Product: stickerbot.MosaicPackProduct, Price: stickerbot.MosaicPackPrice, Units: stickerbot.MosaicPackUnits}
}

// paidFive delivers alice's charge for five mosaics.
func paidFive(charge string) func(t *testing.T, e *env) {
	return func(t *testing.T, e *env) {
		_, err := e.svc.CompletePayment(t.Context(), paymentFor(alice, charge, fiveMosaics()))
		require.NoError(t, err)
	}
}

const day = 24 * time.Hour

// legacyPaid records a charge from before grants were stored: Pro for d, no grant.
func legacyPaid(charge string, d time.Duration) func(t *testing.T, e *env) {
	return func(t *testing.T, e *env) {
		p := proPayment(alice, charge)
		p.Payload = stickerbot.ProProduct
		_, err := e.repo.AddPayment(context.Background(), p, 0, e.clock())
		require.NoError(t, err)
		e.repo.SettingsByUser[alice.ID] = stickerbot.Settings{ProUntil: e.clock().Add(d)}
	}
}

// paidAmount delivers alice's charge for an amount the offer does not have.
func paidAmount(charge string, amount int) func(t *testing.T, e *env) {
	return func(t *testing.T, e *env) {
		p := proPayment(alice, charge)
		p.Amount = amount
		_, err := e.svc.CompletePayment(context.Background(), p)
		require.NoError(t, err)
	}
}

func paidBy(u stickerbot.User, charge string) func(t *testing.T, e *env) {
	return func(t *testing.T, e *env) {
		_, err := e.svc.CompletePayment(context.Background(), proPayment(u, charge))
		require.NoError(t, err)
	}
}

// registered makes alice a user, as her first update does.
func registered(_ *testing.T, e *env) { e.repo.TgUsers[alice.ID] = alice.TgID }

func deletedData(t *testing.T, e *env) {
	st, err := e.svc.Status(context.Background(), alice)
	require.NoError(t, err)
	require.NoError(t, e.svc.DeleteData(context.Background(), alice, st.Losses()))
}

// grantDays lists the recorded grants in days since start; nil if none.
func grantDays(r *stickerbottest.FakeRepo, start time.Time) map[string][2]int {
	var out map[string][2]int
	for charge, p := range r.PaymentsByCharge {
		if p.Grant.IsZero() {
			continue
		}
		if out == nil {
			out = map[string][2]int{}
		}
		out[charge] = [2]int{daysSince(start, p.Grant.Start), daysSince(start, p.Grant.End)}
	}
	return out
}

// proDays lists each user's Pro end in days since start; nil if none.
func proDays(r *stickerbottest.FakeRepo, start time.Time) map[stickerbot.UserID]int {
	var out map[stickerbot.UserID]int
	for user, s := range r.SettingsByUser {
		if s.ProUntil.IsZero() {
			continue
		}
		if out == nil {
			out = map[stickerbot.UserID]int{}
		}
		out[user] = daysSince(start, s.ProUntil)
	}
	return out
}

// daysSince is t in whole days since start; 0 for the zero time.
func daysSince(start, t time.Time) int {
	if t.IsZero() {
		return 0
	}
	return int(t.Sub(start) / day)
}
