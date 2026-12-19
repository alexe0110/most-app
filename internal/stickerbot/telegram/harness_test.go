package telegram_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

const (
	botName = "most_stickers_bot"
	userTg  = 100
	adminTg = 999
	userID  = stickerbot.UserID("user-1")
)

type env struct {
	t    *testing.T
	b    *bot.Bot
	api  *api
	repo *stickerbottest.FakeRepo
	sets *stickerbottest.FakeSets
	pay  *stickerbottest.FakePayments
	now  time.Time
}

// newEnv runs the adapter over the fake API and the domain over fakes.
// Handlers run synchronously, so a test asserts right after an update.
func newEnv(t *testing.T, conv stickerbottest.FakeConverter) *env {
	t.Helper()
	e := &env{t: t, api: &api{}, now: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	ts := httptest.NewServer(e.api)
	t.Cleanup(ts.Close)
	t.Cleanup(e.api.releaseAll) // runs first: a held call would keep Close waiting
	b, err := bot.New("123:ABC", bot.WithServerURL(ts.URL), bot.WithSkipGetMe(), bot.WithNotAsyncHandlers())
	require.NoError(t, err)
	e.b = b
	clock := func() time.Time { return e.now }
	e.repo = stickerbottest.NewFakeRepo(clock)
	e.sets = stickerbottest.NewFakeSets()
	e.pay = &stickerbottest.FakePayments{}
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: conv, Sets: e.sets, Payments: e.pay,
	}, botName, stickerbot.Titles{Stickers: telegram.TitleStickers, Mosaic: telegram.TitleMosaic}, stickerbot.WithClock(clock))
	telegram.Register(b, telegram.Deps{
		Log: slog.New(slog.DiscardHandler), Svc: svc, Support: "@most_support", AdminTgID: adminTg, MosaicMessage: true,
	})
	return e
}

func defaultEnv(t *testing.T) *env { return newEnv(t, stickerbottest.FakeConverter{W: 800, H: 600}) }

func (e *env) send(u *models.Update) { e.sendCtx(e.t.Context(), u) }

// sendCtx processes u under ctx, so a test can cancel an update in flight.
func (e *env) sendCtx(ctx context.Context, u *models.Update) {
	e.b.ProcessUpdate(tg.ContextWithUserID(ctx, string(userID)), u)
}

func private() models.Chat { return models.Chat{ID: userTg, Type: models.ChatTypePrivate} }

func (e *env) text(s string) { e.textFrom(userTg, s) }

func (e *env) textFrom(from int64, s string) { e.send(textUpdate(from, s)) }

// textUpdate is a text message; one starting with "/" is a command.
func textUpdate(from int64, s string) *models.Update {
	m := &models.Message{ID: 1, From: &models.User{ID: from}, Chat: private(), Text: s}
	if strings.HasPrefix(s, "/") {
		cmd, _, _ := strings.Cut(s, " ")
		m.Entities = []models.MessageEntity{{Type: models.MessageEntityTypeBotCommand, Length: len(cmd)}}
	}
	return &models.Update{Message: m}
}

func (e *env) photo(fileID, caption string) {
	e.send(&models.Update{Message: &models.Message{
		ID: 1, From: &models.User{ID: userTg}, Chat: private(), Caption: caption,
		Photo: []models.PhotoSize{{FileID: fileID + "-small"}, {FileID: fileID}},
	}})
}

func (e *env) sticker(s models.Sticker) {
	e.send(&models.Update{Message: &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: private(), Sticker: &s}})
}

// press taps a button on message 50.
func (e *env) press(data string) { e.pressOn(50, data) }

func (e *env) pressOn(msg int, data string) {
	e.pressMsg(&models.Message{ID: msg, Chat: private()}, data)
}

// pressOnSticker taps a button under a sticker message.
func (e *env) pressOnSticker(msg int, data string) {
	e.pressMsg(&models.Message{ID: msg, Chat: private(), Sticker: &models.Sticker{FileID: "s"}}, data)
}

func (e *env) pressMsg(m *models.Message, data string) {
	e.send(&models.Update{CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: userTg}, Data: data,
		Message: models.MaybeInaccessibleMessage{Message: m},
	}})
}

// lastToast is the text of the newest callback answer.
func (e *env) lastToast() string {
	cs := e.api.all("answerCallbackQuery")
	require.NotEmpty(e.t, cs)
	return cs[len(cs)-1].form["text"]
}

func stickerbottestConverterErr() stickerbottest.FakeConverter {
	return stickerbottest.FakeConverter{W: 800, H: 600, Err: stickerbot.ErrUnsupportedImage}
}

func fakeConverter(w, h int) stickerbottest.FakeConverter {
	return stickerbottest.FakeConverter{W: w, H: h}
}

// strangerPress is a tap by another user (a forwarded message's buttons).
func strangerPress(data string) *models.Update {
	return &models.Update{CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: 555}, Data: data,
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: 50, Chat: models.Chat{ID: 555, Type: models.ChatTypePrivate}}},
	}}
}

// ledger is the fake Bot API of reconciliation: the Stars ledger by page
// offset, which a test may change between passes, in front of the fake api,
// which answers every other method.
type ledger struct {
	telegram.Payments
	api   *api
	mu    sync.Mutex // guards pages and reads; the bot and the test use them at once
	pages map[int][]ledgerRow
	reads int
}

// ledgerFailureBody is what a ledger page that fails to load answers; it
// must never reach an error.
const ledgerFailureBody = "invalid response with private text"

// ledgerAPI serves the pages; a page it lacks fails to load.
func ledgerAPI(t *testing.T, pages map[int][]ledgerRow) *ledger {
	t.Helper()
	l := &ledger{api: &api{}, pages: map[int][]ledgerRow{}}
	maps.Copy(l.pages, pages)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/getStarTransactions") {
			l.api.ServeHTTP(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		offset, _ := strconv.Atoi(r.FormValue("offset")) // offset 0 is omitted by the SDK.
		page, found := l.page(offset)
		if !found {
			if _, err := io.WriteString(w, ledgerFailureBody); err != nil {
				t.Error(err)
			}
			return
		}
		err := json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"transactions": page}})
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	client, err := bot.New("123:ABC", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	l.Payments = telegram.NewPayments(client, slog.New(slog.DiscardHandler))
	return l
}

func (l *ledger) page(offset int) ([]ledgerRow, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reads++
	page, found := l.pages[offset]
	return page, found
}

// setPage makes the page at offset load as rows.
func (l *ledger) setPage(offset int, rows []ledgerRow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pages[offset] = rows
}

// readCount is how many pages were requested so far, failed ones included.
func (l *ledger) readCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reads
}

// delivered returns the text of each notice Telegram accepted, by chat; a
// chat gets at most one.
func (l *ledger) delivered(t *testing.T) map[int64]string {
	t.Helper()
	out := map[int64]string{}
	for _, c := range l.api.all("sendMessage") {
		if c.failed {
			continue
		}
		chat, err := strconv.ParseInt(c.form["chat_id"], 10, 64)
		require.NoError(t, err)
		require.NotContains(t, out, chat, "one notice per payer")
		out[chat] = c.form["text"]
	}
	return out
}

type ledgerRow map[string]any

func invoicePayment(charge string, payer int) ledgerRow {
	return ledgerRow{
		"id": charge, "amount": stickerbot.ProPrice,
		"source": map[string]any{
			"type": "user", "transaction_type": "invoice_payment", "invoice_payload": stickerbot.InvoicePayload(int64(payer)),
			"user": map[string]int{"id": payer},
		},
	}
}

func invoiceRefund(charge string, payer int) ledgerRow {
	return ledgerRow{
		"id": charge,
		"receiver": map[string]any{
			"type": "user", "transaction_type": "invoice_payment", "user": map[string]int{"id": payer},
		},
	}
}

// ledgerPage is a page of n transactions: rows, then ones that are not Pro
// purchases.
func ledgerPage(n int, rows ...ledgerRow) []ledgerRow {
	page := make([]ledgerRow, n)
	copy(page, rows)
	for i := len(rows); i < n; i++ {
		page[i] = ledgerRow{"id": "other", "source": map[string]string{"type": "fragment"}}
	}
	return page
}

// fullPage is a whole ledger page, so the next one is read too.
func fullPage(rows ...ledgerRow) []ledgerRow { return ledgerPage(100, rows...) }

// ledgerNow is the clock of reconciliation.
func ledgerNow() time.Time { return time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) }

// ledgerDeps reconciles into repo, with the use cases at ledgerNow.
func ledgerDeps(l *ledger, repo stickerbot.Repo, users ledgerUsers) telegram.Reconciliation {
	return telegram.Reconciliation{Users: users, Repo: repo, Service: stickerbot.NewService(
		stickerbot.Ports{Repo: repo, Payments: l.Payments}, botName, stickerbot.Titles{}, stickerbot.WithClock(ledgerNow),
	)}
}

// ledgerUsers is the payers that have an account: Telegram id → account id.
type ledgerUsers map[int64]string

// payers gives each Telegram id an account named after it.
func payers(ids ...int64) ledgerUsers {
	users := make(ledgerUsers, len(ids))
	for _, id := range ids {
		users[id] = strconv.FormatInt(id, 10)
	}
	return users
}

func (u ledgerUsers) Lookup(_ context.Context, id int64) (string, bool, error) {
	account, found := u[id]
	return account, found, nil
}

// ledgerDB is what reconciliation leaves: each recorded charge, whether it is
// refunded and its issue, and each user's Pro.
type ledgerDB struct {
	refunded map[string]bool
	issues   map[string]stickerbot.PaymentIssue
	pro      map[stickerbot.UserID]time.Time
}

// dbOf reads the state; an empty part is nil, like a row that lists none.
func dbOf(r *stickerbottest.FakeRepo) ledgerDB {
	var db ledgerDB
	for charge, p := range r.PaymentsByCharge {
		if db.refunded == nil {
			db.refunded = map[string]bool{}
		}
		db.refunded[charge] = !p.RefundedAt.IsZero()
		if p.Issue != "" {
			if db.issues == nil {
				db.issues = map[string]stickerbot.PaymentIssue{}
			}
			db.issues[charge] = p.Issue
		}
	}
	for user, s := range r.SettingsByUser {
		if db.pro == nil {
			db.pro = map[stickerbot.UserID]time.Time{}
		}
		db.pro[user] = s.ProUntil
	}
	return db
}
