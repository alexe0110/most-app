package stickerbot_test

import (
	"sync"
	"time"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

const bot = "most_stickers_bot"

var alice = stickerbot.User{ID: "user-1", TgID: 101}

// hangGuard only fails a test that would otherwise hang; nothing waits for it
// to pass.
const hangGuard = 5 * time.Second

// env is a service over fakes with a movable clock.
type env struct {
	svc  *stickerbot.Service
	repo *stickerbottest.FakeRepo
	sets *stickerbottest.FakeSets
	pay  *stickerbottest.FakePayments
	mu   sync.Mutex
	now  time.Time
}

func newEnv(conv stickerbottest.FakeConverter) *env {
	e := &env{now: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	e.repo = stickerbottest.NewFakeRepo(e.clock)
	e.sets = stickerbottest.NewFakeSets()
	e.pay = &stickerbottest.FakePayments{}
	e.svc = stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: conv, Sets: e.sets, Payments: e.pay,
	}, "@"+bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"}, stickerbot.WithClock(e.clock))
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
	return stickerbot.Payment{
		User: u.ID, TgUserID: u.TgID, ChargeID: charge, Payload: stickerbot.ProPayload,
		Currency: stickerbot.StarsCurrency, Amount: stickerbot.ProPrice,
	}
}
