package starstest

import (
	"encoding/json"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

// UncertainBody is an answer that is not the Bot API's JSON (a proxy's error
// page, a cut connection): the caller cannot tell what Telegram did. Its text
// stands in for private data that must reach no error and no log.
const UncertainBody = "<html>502 Bad Gateway: private text</html>"

// invoicePayment is the transaction type of an invoice charge and its refund.
// A copy of the value platform/tg reads: the tests of tg import this package,
// so it cannot import tg.
const invoicePayment = "invoice_payment"

// LedgerPayment is a user's payment of one of the bot's one-time invoices as
// the ledger lists it.
func LedgerPayment(charge, payload string, payer int64, amount int) models.StarTransaction {
	return models.StarTransaction{
		ID: charge, Amount: amount,
		Source: userPartner(payer, payload),
	}
}

// LedgerSubscription is a subscription payment as the ledger lists it: with
// its period, but without is_recurring or the expiration date.
func LedgerSubscription(charge, payload string, payer int64, amount int) models.StarTransaction {
	tx := LedgerPayment(charge, payload, payer, amount)
	tx.Source.User.SubscriptionPeriod = int(stars.SubscriptionPeriod.Seconds())
	return tx
}

// LedgerRefund is the bot's refund of a charge: the same id, and the payer is
// the receiver.
func LedgerRefund(charge string, payer int64) models.StarTransaction {
	return models.StarTransaction{ID: charge, Receiver: userPartner(payer, "")}
}

// LedgerOther is a transaction that is no invoice charge: a Fragment
// withdrawal.
func LedgerOther(id string) models.StarTransaction {
	return models.StarTransaction{ID: id, Source: &models.TransactionPartner{Type: models.TransactionPartnerTypeFragment}}
}

// userPartner is the user side of an invoice charge or of its refund.
func userPartner(payer int64, payload string) *models.TransactionPartner {
	return &models.TransactionPartner{Type: models.TransactionPartnerTypeUser, User: &models.TransactionPartnerUser{
		Type: models.TransactionPartnerTypeUser, TransactionType: invoicePayment, User: models.User{ID: payer},
		InvoicePayload: payload,
	}}
}

// Page is a ledger page of n transactions: rows, then ones that are no invoice
// charges. A page of fewer transactions than asked for is partial: the ledger
// ends there.
func Page(n int, rows ...models.StarTransaction) []models.StarTransaction {
	page := make([]models.StarTransaction, n)
	copy(page, rows)
	for i := len(rows); i < n; i++ {
		page[i] = LedgerOther("other")
	}
	return page
}

// LateRefund is the ledger of a charge refunded after it was settled, read in
// pages of limit: the payment fills the first page, the refund opens the next.
func LateRefund(charge, payload string, payer int64, amount, limit int) [][]models.StarTransaction {
	return [][]models.StarTransaction{
		Page(limit, LedgerPayment(charge, payload, payer, amount)),
		{LedgerRefund(charge, payer)},
	}
}

// Wire renders a transaction as the Bot API sends it. The SDK reads a
// partner's fields at the top level of its object but does not write them so,
// so a fake API cannot marshal the models as they are.
func Wire(tx models.StarTransaction) map[string]any {
	row := map[string]any{"id": tx.ID, "amount": tx.Amount, "date": tx.Date}
	if tx.NanostarAmount != 0 {
		row["nanostar_amount"] = tx.NanostarAmount
	}
	if tx.Source != nil {
		row["source"] = wirePartner(*tx.Source)
	}
	if tx.Receiver != nil {
		row["receiver"] = wirePartner(*tx.Receiver)
	}
	return row
}

// wirePartner renders a partner by its concrete type, whose own fields carry
// the type; the fixtures build no partner but a user with fields.
func wirePartner(p models.TransactionPartner) any {
	if p.User != nil {
		return p.User
	}
	return map[string]string{"type": string(p.Type)}
}

// LedgerBody is the Bot API's answer to getStarTransactions listing txs.
func LedgerBody(t testing.TB, txs ...models.StarTransaction) string {
	t.Helper()
	rows := make([]map[string]any, 0, len(txs))
	for _, tx := range txs {
		rows = append(rows, Wire(tx))
	}
	body, err := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"transactions": rows}})
	require.NoError(t, err)
	return string(body)
}
