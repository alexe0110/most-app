package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/alexe0110/most-app/internal/platform/stars"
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
	Restored  int // missed charges recorded with what they bought
	Refunded  int // missed refunds recorded
	Cases     int // missed charges recorded for support
	Failed    int // charges whose write failed; the next pass retries them
	OpenCases int // charges waiting for support, missed or not
}

// Reconcile records the invoice charges and refunds the update handler
// missed, reading the Stars ledger page by page from offset from. A valid
// charge gives what it bought, any other waits for support, and the payer hears
// of it once. Every write is idempotent, so a failed pass is simply repeated: it
// returns an error with Next = from.
func (p Payments) Reconcile(ctx context.Context, d Reconciliation, from int) (Pass, error) {
	pass := Pass{Next: from}
	for offset := from; ; offset += starPageSize {
		page, err := p.stars.Page(ctx, offset, starPageSize)
		if err != nil {
			return pass, err
		}
		if err := p.reconcilePage(ctx, d, page.Charges, &pass); err != nil {
			return pass, err
		}
		if !page.Full {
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

// reconcilePage applies one page with one lookup of its charges and keeps
// nothing of it, so a pass holds one page at a time. Refunds go first and
// a purchase refunded on the same page is skipped: the refund's marker
// blocks it, and a refund that failed must not leave it granted. A purchase
// refunded on a later page is granted and then retracted in the same pass.
func (p Payments) reconcilePage(ctx context.Context, d Reconciliation, page []stars.Charge, pass *Pass) error {
	var refunds, purchases []stickerbot.Payment
	for _, c := range page {
		if c.Refund {
			refunds = append(refunds, paymentOf(c))
		} else {
			purchases = append(purchases, paymentOf(c))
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

// paymentOf reads a charge as the bot records it: a purchase of one of its
// invoices, or the refund of one (then only the charge id and the payer
// count). Every purchase is settled, so one the bot cannot have priced is
// recorded for support rather than skipped: the bot sells only one-time
// charges in whole Stars, and without a currency settlement records any other
// as an unknown offer.
func paymentOf(c stars.Charge) stickerbot.Payment {
	p := stickerbot.Payment{
		TgUserID: c.Payer, ChargeID: c.ID, Payload: c.Payload, Currency: c.Currency, Amount: c.Amount,
	}
	if c.Fractional || c.SubscriptionPeriod != 0 || c.Recurring {
		p.Currency = ""
	}
	return p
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
	case st.Payment.HasMosaics():
		pass.Restored++
		text = p.foundMosaics(ctx, d, st.Payment)
	default:
		return
	}
	p.notify(ctx, st.Payment, text)
}

// foundMosaics tells the payer about a missed purchase of mosaics and, if it can
// be read, what they have now.
func (p Payments) foundMosaics(ctx context.Context, d Reconciliation, payment stickerbot.Payment) string {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	has := ""
	st, err := d.Service.Status(ctx, stickerbot.User{ID: payment.User, TgID: payment.TgUserID})
	if err != nil {
		p.log.WarnContext(ctx, "status after a restored payment", "err", err, "charge_id", payment.ChargeID)
	} else {
		has = balance(st)
	}
	return paragraphs(fmt.Sprintf(textPaidFound, mosaicsText(payment.Units)), has, textPaidNext)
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
