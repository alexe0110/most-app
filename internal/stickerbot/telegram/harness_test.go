package telegram_test

import (
	"context"
	"encoding/json"
	"fmt"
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

	"github.com/alexe0110/most-app/internal/platform/stars/starstest"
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
	// supportChat is the support group; fallback is the non-personal contact.
	supportChat = int64(-1001)
	fallback    = "support@most.example"
)

type env struct {
	resetDialogs func()
	deps         telegram.Deps
	url          string // of the fake API
	t            *testing.T
	b            *bot.Bot
	api          *api
	repo         *stickerbottest.FakeRepo
	sets         *stickerbottest.FakeSets
	pay          *stickerbottest.FakePayments
	svc          *stickerbot.Service
	timer        *albumTimer
	files        *stickerbottest.Script // of the downloads
	now          time.Time
}

// newEnv runs the adapter over the fake API and the domain over fakes, with
// the support chat set. Handlers run synchronously, so a test asserts right
// after an update.
func newEnv(t *testing.T, conv stickerbot.Converter) *env {
	return newEnvChat(t, conv, supportChat)
}

// newEnvChat is newEnv with the given support chat; zero: none configured.
func newEnvChat(t *testing.T, conv stickerbot.Converter, chat int64) *env {
	return newEnvWith(t, conv, func(d *telegram.Deps) { d.FeedbackChatID = chat })
}

// newEnvWith is newEnv with changed Deps and options of the service.
func newEnvWith(t *testing.T, conv stickerbot.Converter, change func(*telegram.Deps), opts ...stickerbot.Option) *env {
	t.Helper()
	e := &env{t: t, api: &api{}, timer: &albumTimer{}, files: &stickerbottest.Script{}, now: starstest.Now()}
	ts := httptest.NewServer(e.api)
	e.url = ts.URL
	t.Cleanup(ts.Close)
	t.Cleanup(e.api.releaseAll) // before it: a held call would keep Close waiting
	t.Cleanup(func() { e.api.requireTidyTexts(t) })
	clock := func() time.Time { return e.now }
	e.repo = stickerbottest.NewFakeRepo(clock)
	e.repo.TgUsers[userID] = userTg
	e.sets = stickerbottest.NewFakeSets()
	e.pay = &stickerbottest.FakePayments{}
	e.svc = stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{Script: e.files}, Converter: conv, Sets: e.sets, Payments: e.pay, Feedback: e.repo,
	}, botName, stickerbot.Titles{Stickers: telegram.TitleStickers, Mosaic: telegram.TitleMosaic},
		append(opts, stickerbot.WithClock(clock))...)
	e.deps = telegram.Deps{
		Log: slog.New(slog.DiscardHandler), Svc: e.svc, Support: fallback, FeedbackChatID: supportChat, AlbumTimer: e.timer.after,
		AdminTgID: adminTg, MosaicMessage: true,
	}
	change(&e.deps)
	e.restart()
	return e
}

// restart is the bot in a new process: its memory is gone, the database, Telegram
// and the settings are the same.
func (e *env) restart() {
	b, err := bot.New("123:ABC", bot.WithServerURL(e.url), bot.WithSkipGetMe(), bot.WithNotAsyncHandlers())
	require.NoError(e.t, err)
	e.b, e.resetDialogs = b, telegram.Register(b, e.deps)
}

// salesEnv is defaultEnv with mosaics by the piece on sale or not.
func salesEnv(t *testing.T, on bool) *env {
	return newEnvWith(t, fakeConverter(800, 600), func(*telegram.Deps) {}, stickerbot.WithMosaicSales(on))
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

// ledgerAPI serves the pages; a page it lacks fails to load with an uncertain
// response, which must never reach an error.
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
			if _, err := io.WriteString(w, starstest.UncertainBody); err != nil {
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

// ledgerRow is a transaction as the Bot API sends it.
type ledgerRow map[string]any

// row renders a fixture as the fake ledger serves it.
func row(tx models.StarTransaction) ledgerRow { return ledgerRow(starstest.Wire(tx)) }

// pageOf renders fixtures as the fake ledger serves them.
func pageOf(txs []models.StarTransaction) []ledgerRow {
	page := make([]ledgerRow, len(txs))
	for i, tx := range txs {
		page[i] = row(tx)
	}
	return page
}

// proRef is the reference of the invoice /pro issued to payer at ledgerNow.
func proRef(payer int64) string {
	return stickerbot.InvoicePayload(stickerbot.ProProduct, payer, ledgerNow())
}

func invoicePayment(charge string, payer int) ledgerRow {
	return row(starstest.LedgerPayment(charge, proRef(int64(payer)), int64(payer), stickerbot.ProPrice))
}

func invoiceRefund(charge string, payer int) ledgerRow {
	return row(starstest.LedgerRefund(charge, int64(payer)))
}

// ledgerPage is a page of n transactions: rows, then ones that are not Pro
// purchases.
func ledgerPage(n int, rows ...ledgerRow) []ledgerRow {
	page := pageOf(starstest.Page(n))
	copy(page, rows)
	return page
}

// fullPage is a whole ledger page, so the next one is read too.
func fullPage(rows ...ledgerRow) []ledgerRow { return ledgerPage(100, rows...) }

// ledgerNow is the clock of reconciliation.
func ledgerNow() time.Time { return starstest.Now() }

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
// refunded, its mosaics and its issue, and each user's Pro.
type ledgerDB struct {
	refunded map[string]bool
	units    map[string]int // mosaics by charge, of those that bought some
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
		if p.Units > 0 {
			if db.units == nil {
				db.units = map[string]int{}
			}
			db.units[charge] = p.Units
		}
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

// ledgerRepo is the database as reconciliation sees it, with events keyed to
// the lookups of ledger charges, one per page.
type ledgerRepo struct {
	*stickerbottest.FakeRepo
	concurrent stickerbot.Payment // recorded by another request right after the first lookup answers, if set
	failSecond error              // fails the second lookup, if set
	failCharge string             // the charge whose write fails with failErr, if that is set
	failErr    error
	lookups    int
}

func (r *ledgerRepo) Payments(ctx context.Context, chargeIDs []string) ([]stickerbot.Payment, error) {
	r.lookups++
	if r.lookups == 2 && r.failSecond != nil {
		return nil, r.failSecond
	}
	rows, err := r.FakeRepo.Payments(ctx, chargeIDs)
	if err == nil && r.lookups == 1 && r.concurrent.ChargeID != "" {
		if _, err := r.AddPayment(ctx, r.concurrent, stickerbot.ProPeriod, r.Now()); err != nil {
			return nil, fmt.Errorf("record concurrent payment: %w", err)
		}
	}
	return rows, err
}

func (r *ledgerRepo) AddPayment(
	ctx context.Context, p stickerbot.Payment, period time.Duration, at time.Time,
) (stickerbot.Settlement, error) {
	if r.failErr != nil && p.ChargeID == r.failCharge {
		return stickerbot.Settlement{}, r.failErr
	}
	return r.FakeRepo.AddPayment(ctx, p, period, at)
}

// pressUpdate is a tap on a button of message 50, to send under its own ctx.
func pressUpdate(data string) *models.Update {
	return &models.Update{CallbackQuery: &models.CallbackQuery{
		ID: "cb", From: models.User{ID: userTg}, Data: data,
		Message: models.MaybeInaccessibleMessage{Message: &models.Message{ID: 50, Chat: private()}},
	}}
}

func awaitReturn(t *testing.T, returned <-chan error) error {
	t.Helper()
	return stickerbottest.RequireReturn(t, returned)
}
