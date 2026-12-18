package telegram_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	_, _, err := repo.AddPayment(ctx, stickerbot.Payment{ChargeID: "unlinked", TgUserID: 200}, stickerbot.ProPeriod)
	require.NoError(t, err)
	activeUntil, _, err := repo.AddPayment(ctx, stickerbot.Payment{ChargeID: "active", TgUserID: 500, User: "active-user"}, stickerbot.ProPeriod)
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
	payments := ledgerAPI(t, map[int][]ledgerRow{
		0:   first,
		100: {invoicePayment("missing", 100), invoicePayment("refunded", 300), invoicePayment("concurrent", 600), invalid},
	})
	users := &ledgerUsers{accounts: map[int64]string{}}
	deps := telegram.Reconciliation{Users: users, Repo: repo, Service: stickerbot.NewService(
		stickerbot.Ports{Repo: repo, Payments: payments}, botName, stickerbot.Titles{}, stickerbot.WithClock(clock),
	)}
	for range 2 {
		require.NoError(t, payments.Reconcile(ctx, deps))
	}
	require.Equal(t, map[int64]string{100: "100"}, users.accounts)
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
	require.Equal(t, activeUntil.Add(-stickerbot.ProPeriod), activeSettings.ProUntil)
	concurrent, err := repo.Payment(ctx, "concurrent")
	require.NoError(t, err)
	require.Equal(t, now, concurrent.RefundedAt)
	require.Equal(t, 4, repo.lookups)
	_, err = repo.Payment(ctx, "wrong-price")
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

func TestReconcileWaitsForAllPagesBeforeRestoring(t *testing.T) {
	ctx := t.Context()
	repo := stickerbottest.NewFakeRepo(time.Now)
	first := make([]ledgerRow, 100)
	first[0] = invoicePayment("missing", 100)
	payments := ledgerAPI(t, map[int][]ledgerRow{0: first})
	users := &ledgerUsers{accounts: map[int64]string{}}
	deps := telegram.Reconciliation{Users: users, Repo: repo, Service: stickerbot.NewService(
		stickerbot.Ports{Repo: repo, Payments: payments}, botName, stickerbot.Titles{},
	)}

	err := payments.Reconcile(ctx, deps)
	require.ErrorContains(t, err, "getStarTransactions")
	require.NotContains(t, err.Error(), ledgerFailureBody)
	require.Empty(t, users.accounts)
	_, err = repo.Payment(ctx, "missing")
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

const ledgerFailureBody = "invalid response with private text"

type ledgerRepo struct {
	*stickerbottest.FakeRepo
	concurrent stickerbot.Payment
	lookups    int
}

func (r *ledgerRepo) Payments(ctx context.Context, chargeIDs []string) ([]stickerbot.Payment, error) {
	r.lookups++
	if r.lookups == 2 {
		if _, _, err := r.AddPayment(ctx, r.concurrent, stickerbot.ProPeriod); err != nil {
			return nil, fmt.Errorf("record concurrent payment: %w", err)
		}
	}
	return r.FakeRepo.Payments(ctx, chargeIDs)
}

type ledgerRow map[string]any

func invoicePayment(charge string, payer int) ledgerRow {
	return ledgerRow{
		"id": charge, "amount": stickerbot.ProPrice,
		"source": map[string]any{
			"type": "user", "transaction_type": "invoice_payment", "invoice_payload": stickerbot.ProPayload,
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
