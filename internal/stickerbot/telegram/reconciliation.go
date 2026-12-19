package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/tg"
	"github.com/alexe0110/most-app/internal/stickerbot"
)

const (
	starPageSize      = 100
	ledgerCallTimeout = 15 * time.Second
)

// Payers finds a payer's account without creating one: a charge found for
// someone who deleted their data is recorded unlinked rather than bringing
// the account back.
type Payers interface {
	Lookup(ctx context.Context, tgUserID int64) (id string, found bool, err error)
}

// Reconciliation contains the storage and use case shared with live payments.
type Reconciliation struct {
	Users   Payers
	Repo    stickerbot.Repo
	Service *stickerbot.Service
}

// Pass is what one reconciliation pass did.
type Pass struct {
	Next      int // the ledger offset the next pass reads from
	Restored  int // missed charges recorded with Pro
	Refunded  int // missed refunds recorded
	Cases     int // missed charges recorded for support
	Failed    int // charges whose write failed; the next pass retries them
	OpenCases int // charges waiting for support, missed or not
}

// Reconcile records the invoice charges and refunds the update handler
// missed, reading the Stars ledger page by page from offset from. A valid
// charge grants Pro, any other waits for support, and the payer hears of it
// once. Every write is idempotent, so a failed pass is simply repeated: it
// returns an error with Next = from.
func (p Payments) Reconcile(ctx context.Context, d Reconciliation, from int) (Pass, error) {
	pass := Pass{Next: from}
	for offset := from; ; offset += starPageSize {
		page, err := p.starPage(ctx, offset)
		if err != nil {
			return pass, err
		}
		if err := p.reconcilePage(ctx, d, page, &pass); err != nil {
			return pass, err
		}
		if len(page) < starPageSize {
			// Telegram lists transactions in chronological order, so new
			// ones land at the tail: the next pass rereads the last page and
			// the one before it.
			pass.Next = max(0, offset-starPageSize)
			break
		}
	}
	if pass.Failed > 0 {
		pass.Next = from
		return pass, fmt.Errorf("%d stars charges not recorded", pass.Failed)
	}
	open, err := d.openCases(ctx)
	if err != nil {
		pass.Next = from
		return pass, err
	}
	pass.OpenCases = open
	return pass, nil
}

func (p Payments) starPage(ctx context.Context, offset int) ([]models.StarTransaction, error) {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	start := time.Now()
	page, err := p.api.GetStarTransactions(ctx, &bot.GetStarTransactionsParams{Offset: offset, Limit: starPageSize})
	tg.TraceAPI(ctx, p.log, "getStarTransactions", start)
	if err != nil {
		return nil, tg.PrivateAPIError("getStarTransactions", err)
	}
	return page.Transactions, nil
}

// reconcilePage applies one page with one lookup of its charges and keeps
// nothing of it, so a pass holds one page at a time. Refunds go first and
// a purchase refunded on the same page is skipped: the refund's marker
// blocks it, and a refund that failed must not leave it granted. A purchase
// refunded on a later page is granted and then retracted in the same pass.
func (p Payments) reconcilePage(ctx context.Context, d Reconciliation, page []models.StarTransaction, pass *Pass) error {
	var refunds, purchases []stickerbot.Payment
	for _, tx := range page {
		if refund, ok := chargeRefund(tx); ok {
			refunds = append(refunds, refund)
		} else if payment, ok := invoiceCharge(tx); ok {
			purchases = append(purchases, payment)
		}
	}
	if len(refunds)+len(purchases) == 0 {
		return nil
	}
	recorded, err := d.recorded(ctx, slices.Concat(refunds, purchases))
	if err != nil {
		return err
	}
	refunded := make(map[string]struct{}, len(refunds))
	for _, refund := range refunds {
		refunded[refund.ChargeID] = struct{}{}
		if row, ok := recorded[refund.ChargeID]; !ok || row.RefundedAt.IsZero() {
			p.applyRefund(ctx, d, refund, pass)
		}
	}
	for _, payment := range purchases {
		_, hasRow := recorded[payment.ChargeID]
		if _, isRefunded := refunded[payment.ChargeID]; !hasRow && !isRefunded {
			p.restore(ctx, d, payment, pass)
		}
	}
	return nil
}

// recorded returns the rows of the charges, by charge id.
func (d Reconciliation) recorded(ctx context.Context, charges []stickerbot.Payment) (map[string]stickerbot.Payment, error) {
	ids := make([]string, 0, len(charges))
	for _, c := range charges {
		ids = append(ids, c.ChargeID)
	}
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	rows, err := d.Repo.Payments(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lookup stars ledger payments: %w", err)
	}
	byCharge := make(map[string]stickerbot.Payment, len(rows))
	for _, row := range rows {
		byCharge[row.ChargeID] = row
	}
	return byCharge, nil
}

// chargeRefund reads the bot's refund of a charge: the transaction keeps the
// charge's id, and the payer is its receiver.
func chargeRefund(tx models.StarTransaction) (stickerbot.Payment, bool) {
	if tx.ID == "" || tx.Receiver == nil || tx.Receiver.User == nil {
		return stickerbot.Payment{}, false
	}
	return stickerbot.Payment{ChargeID: tx.ID, TgUserID: tx.Receiver.User.User.ID}, true
}

// invoiceCharge reads a user's payment of one of the bot's invoices. Every one
// is settled, so a charge that matches no offer is recorded for support rather
// than skipped.
func invoiceCharge(tx models.StarTransaction) (stickerbot.Payment, bool) {
	if tx.Source == nil || tx.Source.User == nil || tx.Receiver != nil || tx.ID == "" {
		return stickerbot.Payment{}, false
	}
	source := tx.Source.User
	if source.TransactionType != "invoice_payment" || source.User.ID <= 0 {
		return stickerbot.Payment{}, false
	}
	payment := stickerbot.Payment{
		TgUserID: source.User.ID, ChargeID: tx.ID, Payload: source.InvoicePayload,
		Currency: stickerbot.StarsCurrency, Amount: tx.Amount,
	}
	if tx.NanostarAmount != 0 || source.SubscriptionPeriod != 0 {
		// The bot sells only one-time charges in whole Stars. Without a
		// currency, settlement records this one as an unknown offer.
		payment.Currency = ""
	}
	return payment, true
}

// applyRefund records a refund through the one idempotent refund path. A
// failure is logged here and counted, and the pass goes on.
func (p Payments) applyRefund(ctx context.Context, d Reconciliation, refund stickerbot.Payment, pass *Pass) {
	writeCtx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	_, err := d.Service.RecordRefund(writeCtx, refund.ChargeID, refund.TgUserID)
	switch {
	case errors.Is(err, stickerbot.ErrAlreadyRefunded):
	case err != nil:
		pass.Failed++
		p.log.ErrorContext(ctx, "restore stars refund", "err", err, "charge_id", refund.ChargeID)
	default:
		pass.Refunded++
	}
}

// restore records a missed charge and tells the payer what it did. A failure
// is logged here and counted, and the pass goes on.
func (p Payments) restore(ctx context.Context, d Reconciliation, payment stickerbot.Payment, pass *Pass) {
	st, err := d.complete(ctx, payment)
	switch {
	case errors.Is(err, stickerbot.ErrAlreadyRefunded):
		return
	case err != nil:
		pass.Failed++
		p.log.ErrorContext(ctx, "restore stars payment", "err", err, "charge_id", payment.ChargeID)
		return
	case !st.Added:
		return
	}
	var text string
	switch {
	case st.Payment.Issue != "":
		pass.Cases++
		text = textPaidCase
	case !st.ProUntil.IsZero():
		pass.Restored++
		text = fmt.Sprintf(textPaidRecovered, st.ProUntil.UTC().Format(dateLayout))
	default:
		return
	}
	p.notify(ctx, st.Payment, text)
}

// complete settles a charge for the payer's account, if they still have one.
func (d Reconciliation) complete(ctx context.Context, payment stickerbot.Payment) (stickerbot.Settlement, error) {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	user, found, err := d.Users.Lookup(ctx, payment.TgUserID)
	if err != nil {
		return stickerbot.Settlement{}, fmt.Errorf("lookup stars payer: %w", err)
	}
	if found {
		payment.User = stickerbot.UserID(user)
	}
	st, err := d.Service.CompletePayment(ctx, payment)
	if err != nil {
		return stickerbot.Settlement{}, fmt.Errorf("restore stars payment: %w", err)
	}
	return st, nil
}

// notify tells the payer privately about a charge just recorded. It is sent
// at most once: the charge is recorded either way, and a rerun finds its row.
func (p Payments) notify(ctx context.Context, payment stickerbot.Payment, text string) {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	out := tg.NewSender(p.api, p.log)
	_, err := out.TrySend(ctx, payment.TgUserID, text)
	out.LogFailure(ctx, slog.LevelWarn, "notify restored payment", err, "charge_id", payment.ChargeID)
}

func (d Reconciliation) openCases(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	n, err := d.Repo.OpenPaymentCases(ctx)
	if err != nil {
		return 0, fmt.Errorf("stars reconcile open cases: %w", err)
	}
	return n, nil
}
