package telegram_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func TestReconcilePaymentHistory(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	laterPayment := stickerbot.Payment{ChargeID: "concurrent", TgUserID: 600, User: "late-user"}
	repo := &ledgerRepo{FakeRepo: stickerbottest.NewFakeRepo(clock), concurrent: laterPayment}
	_, err := repo.AddPayment(ctx, stickerbot.Payment{ChargeID: "unlinked", TgUserID: 200}, stickerbot.ProPeriod, now)
	require.NoError(t, err)
	activePaid, err := repo.AddPayment(ctx, stickerbot.Payment{ChargeID: "active", TgUserID: 500, User: "active-user"}, stickerbot.ProPeriod, now)
	require.NoError(t, err)

	// A purchase may be returned on a later page of the ledger.
	first := make([]ledgerRow, 100)
	first[0] = invoiceRefund("refunded", 300)
	first[1] = invoicePayment("unlinked", 200)
	first[2] = invoiceRefund("active", 500)
	first[3] = invoiceRefund("concurrent", 600)
	for i := 4; i < len(first); i++ {
		first[i] = ledgerRow{"id": "other", "source": map[string]string{"type": "fragment"}}
	}
	invalid := invoicePayment("wrong-price", 400)
	invalid["amount"] = 1
	subscription := invoicePayment("subscription", 700)
	subscription["source"].(map[string]any)["subscription_period"] = 2592000
	payments := ledgerAPI(t, map[int][]ledgerRow{
		0: first,
		100: {
			invoicePayment("missing", 100), invoicePayment("refunded", 300), invoicePayment("concurrent", 600),
			invalid, subscription,
		},
	})
	users := &ledgerUsers{accounts: map[int64]string{}}
	deps := telegram.Reconciliation{Users: users, Repo: repo, Service: stickerbot.NewService(
		stickerbot.Ports{Repo: repo, Payments: payments}, botName, stickerbot.Titles{}, stickerbot.WithClock(clock),
	)}
	for range 2 {
		require.NoError(t, payments.Reconcile(ctx, deps))
	}
	require.Equal(t, map[int64]string{100: "100", 400: "400", 700: "700"}, users.accounts)
	payment, err := repo.Payment(ctx, "missing")
	require.NoError(t, err)
	require.Equal(t, stickerbot.UserID("100"), payment.User)
	require.Equal(t, int64(100), payment.TgUserID)
	settings, err := repo.Settings(ctx, payment.User)
	require.NoError(t, err)
	require.Equal(t, now.Add(stickerbot.ProPeriod), settings.ProUntil)
	unlinked, err := repo.Payment(ctx, "unlinked")
	require.NoError(t, err)
	require.Empty(t, unlinked.User)
	refund, err := repo.Payment(ctx, "refunded")
	require.NoError(t, err)
	require.Equal(t, int64(300), refund.TgUserID)
	require.Equal(t, now, refund.RefundedAt)
	require.Empty(t, refund.User)
	active, err := repo.Payment(ctx, "active")
	require.NoError(t, err)
	require.Equal(t, now, active.RefundedAt)
	activeSettings, err := repo.Settings(ctx, active.User)
	require.NoError(t, err)
	require.Equal(t, activePaid.ProUntil.Add(-stickerbot.ProPeriod), activeSettings.ProUntil)
	concurrent, err := repo.Payment(ctx, "concurrent")
	require.NoError(t, err)
	require.Equal(t, now, concurrent.RefundedAt)
	require.Equal(t, 4, repo.lookups)
	for _, charge := range []string{"wrong-price", "subscription"} {
		recorded, err := repo.Payment(ctx, charge)
		require.NoError(t, err)
		require.Equal(t, stickerbot.IssueUnknownOffer, recorded.Issue, "%s waits for support", charge)
		require.True(t, recorded.Grant.IsZero())
		payer, err := repo.Settings(ctx, recorded.User)
		require.NoError(t, err)
		require.True(t, payer.ProUntil.IsZero(), "%s grants no Pro", charge)
	}
}

func TestReconcileRerunConvergesAfterFailure(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	term := now.Add(stickerbot.ProPeriod)
	tests := []struct {
		name string
		paid []stickerbot.Payment // recorded before the run
		// ledger is Telegram's history by page offset; a page it lacks fails
		// to load. rerun, if set, is the history the rerun reads.
		ledger, rerun map[int][]ledgerRow
		// fault breaks the database with err; a nil err repairs it.
		fault   func(r *ledgerRepo, err error)
		wantErr string
		failed  ledgerDB // after the failed run
		done    ledgerDB // after the rerun
		calls   map[string]int
	}{
		{
			name:    "ledger page fails: nothing is restored before every page is read",
			ledger:  map[int][]ledgerRow{0: fullPage(invoicePayment("missing", 100))},
			rerun:   map[int][]ledgerRow{0: fullPage(invoicePayment("missing", 100)), 100: nil},
			wantErr: "getStarTransactions",
			done: ledgerDB{
				accounts: []int64{100}, refunded: map[string]bool{"missing": false},
				pro: map[stickerbot.UserID]time.Time{"100": term},
			},
			calls: map[string]int{"AddPayment": 1},
		},
		{
			name:    "lookup of a later page fails",
			ledger:  map[int][]ledgerRow{0: fullPage(invoicePayment("a", 100)), 100: {invoicePayment("b", 200)}},
			fault:   func(r *ledgerRepo, err error) { r.failSecond = err },
			wantErr: "lookup stars ledger payments",
			done: ledgerDB{
				accounts: []int64{100, 200}, refunded: map[string]bool{"a": false, "b": false},
				pro: map[stickerbot.UserID]time.Time{"100": term, "200": term},
			},
			calls: map[string]int{"AddPayment": 2},
		},
		{
			name:    "payment answer lost after commit",
			ledger:  map[int][]ledgerRow{0: {invoicePayment("a", 100), invoicePayment("b", 200)}},
			fault:   func(r *ledgerRepo, err error) { r.Lose("AddPayment", err) },
			wantErr: "restore stars payment",
			failed: ledgerDB{
				accounts: []int64{100}, refunded: map[string]bool{"a": false},
				pro: map[stickerbot.UserID]time.Time{"100": term},
			},
			done: ledgerDB{
				accounts: []int64{100, 200}, refunded: map[string]bool{"a": false, "b": false},
				pro: map[stickerbot.UserID]time.Time{"100": term, "200": term},
			},
			calls: map[string]int{"AddPayment": 2},
		},
		{
			name:    "refund write fails",
			paid:    []stickerbot.Payment{{ChargeID: "active", TgUserID: 500, User: "active-user"}},
			ledger:  map[int][]ledgerRow{0: {invoiceRefund("active", 500), invoicePayment("active", 500)}},
			fault:   func(r *ledgerRepo, err error) { r.Fail("RefundPayment", err) },
			wantErr: "restore stars refund",
			failed: ledgerDB{
				refunded: map[string]bool{"active": false}, pro: map[stickerbot.UserID]time.Time{"active-user": term},
			},
			done: ledgerDB{
				refunded: map[string]bool{"active": true}, pro: map[stickerbot.UserID]time.Time{"active-user": now},
			},
			calls: map[string]int{"RefundPayment": 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			repo := &ledgerRepo{FakeRepo: stickerbottest.NewFakeRepo(clock)}
			for _, p := range tt.paid {
				_, err := repo.AddPayment(ctx, p, stickerbot.ProPeriod, now)
				require.NoError(t, err)
			}
			payments := ledgerAPI(t, tt.ledger)
			users := &ledgerUsers{accounts: map[int64]string{}}
			deps := telegram.Reconciliation{Users: users, Repo: repo, Service: stickerbot.NewService(
				stickerbot.Ports{Repo: repo, Payments: payments}, botName, stickerbot.Titles{}, stickerbot.WithClock(clock),
			)}
			if tt.fault != nil {
				tt.fault(repo, errors.New("db down"))
			}

			err := payments.Reconcile(ctx, deps)

			require.ErrorContains(t, err, tt.wantErr)
			require.NotContains(t, err.Error(), ledgerFailureBody)
			require.Equal(t, tt.failed, dbOf(users, repo.FakeRepo), "nothing is granted wrongly")

			if tt.fault != nil {
				tt.fault(repo, nil)
			}
			if tt.rerun != nil {
				payments = ledgerAPI(t, tt.rerun)
			}
			require.NoError(t, payments.Reconcile(ctx, deps))
			require.Equal(t, tt.done, dbOf(users, repo.FakeRepo), "each charge applied once")
			for method, n := range tt.calls {
				require.Equal(t, n, repo.Count(method), "%s calls", method)
			}
		})
	}
}

const ledgerFailureBody = "invalid response with private text"

// ledgerRepo is the database as reconciliation sees it, with events keyed to
// the second lookup of ledger charges, the one of the second page.
type ledgerRepo struct {
	*stickerbottest.FakeRepo
	concurrent stickerbot.Payment // recorded by another request right before the second lookup, if set
	failSecond error              // fails the second lookup, if set
	lookups    int
}

func (r *ledgerRepo) Payments(ctx context.Context, chargeIDs []string) ([]stickerbot.Payment, error) {
	r.lookups++
	if r.lookups == 2 && r.failSecond != nil {
		return nil, r.failSecond
	}
	if r.lookups == 2 && r.concurrent.ChargeID != "" {
		if _, err := r.AddPayment(ctx, r.concurrent, stickerbot.ProPeriod, r.Now()); err != nil {
			return nil, fmt.Errorf("record concurrent payment: %w", err)
		}
	}
	return r.FakeRepo.Payments(ctx, chargeIDs)
}

// ledgerDB is what reconciliation leaves: the accounts it made, each recorded
// charge and whether it is refunded, and each user's Pro.
type ledgerDB struct {
	accounts []int64
	refunded map[string]bool
	pro      map[stickerbot.UserID]time.Time
}

// dbOf reads the state; an empty part is nil, like a row that lists none.
func dbOf(users *ledgerUsers, r *stickerbottest.FakeRepo) ledgerDB {
	db := ledgerDB{accounts: slices.Sorted(maps.Keys(users.accounts))}
	if len(r.PaymentsByCharge) > 0 {
		db.refunded = make(map[string]bool, len(r.PaymentsByCharge))
	}
	for charge, p := range r.PaymentsByCharge {
		db.refunded[charge] = !p.RefundedAt.IsZero()
	}
	if len(r.SettingsByUser) > 0 {
		db.pro = make(map[stickerbot.UserID]time.Time, len(r.SettingsByUser))
	}
	for user, s := range r.SettingsByUser {
		db.pro[user] = s.ProUntil
	}
	return db
}

// fullPage is a whole ledger page, so the next one is read too: rows, then
// transactions that are not Pro purchases.
func fullPage(rows ...ledgerRow) []ledgerRow {
	page := make([]ledgerRow, 100)
	copy(page, rows)
	for i := len(rows); i < len(page); i++ {
		page[i] = ledgerRow{"id": "other", "source": map[string]string{"type": "fragment"}}
	}
	return page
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

func ledgerAPI(t *testing.T, pages map[int][]ledgerRow) telegram.Payments {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		offset, _ := strconv.Atoi(r.FormValue("offset")) // offset 0 is omitted by the SDK.
		page, found := pages[offset]
		if !found {
			if _, err := io.WriteString(w, ledgerFailureBody); err != nil {
				t.Error(err)
			}
			return
		}
		err := json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "result": map[string]any{"transactions": page},
		})
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	client, err := bot.New("123:ABC", bot.WithServerURL(server.URL), bot.WithSkipGetMe())
	require.NoError(t, err)
	return telegram.NewPayments(client, slog.New(slog.DiscardHandler))
}

type ledgerUsers struct{ accounts map[int64]string }

func (u *ledgerUsers) Ensure(_ context.Context, id int64, _ string) (string, error) {
	account := strconv.FormatInt(id, 10)
	u.accounts[id] = account
	return account, nil
}

func (u *ledgerUsers) Lookup(_ context.Context, id int64) (string, bool, error) {
	account, found := u.accounts[id]
	return account, found, nil
}
