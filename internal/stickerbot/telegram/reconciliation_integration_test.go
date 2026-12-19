//go:build integration

package telegram_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/db/dbtest"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func TestReconcileWritesPaymentAndProTogether(t *testing.T) {
	ctx := t.Context()
	pool := dbtest.New(t)
	users, repo := postgres.NewUsers(pool), postgres.NewRepo(pool)
	account, err := users.Ensure(ctx, 100, "")
	require.NoError(t, err)
	ledger := ledgerAPI(t, map[int][]ledgerRow{0: {invoicePayment("recovered", 100)}})
	d := telegram.Reconciliation{Users: users, Repo: repo, Service: stickerbot.NewService(
		stickerbot.Ports{Repo: repo, Payments: ledger.Payments}, botName, stickerbot.Titles{},
	)}

	pass, err := ledger.Reconcile(ctx, d, 0)
	require.NoError(t, err)
	require.Equal(t, telegram.Pass{Restored: 1}, pass)
	payment, err := repo.Payment(ctx, "recovered")
	require.NoError(t, err)
	require.Equal(t, stickerbot.UserID(account), payment.User)
	require.Equal(t, int64(100), payment.TgUserID)
	initial, err := repo.Settings(ctx, payment.User)
	require.NoError(t, err)
	require.False(t, initial.ProUntil.IsZero())

	_, err = ledger.Reconcile(ctx, d, 0)
	require.NoError(t, err)
	after, err := repo.Settings(ctx, payment.User)
	require.NoError(t, err)
	require.Equal(t, initial.ProUntil, after.ProUntil)
}
