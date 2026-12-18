package telegram

import (
	"context"
	"errors"
	"fmt"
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

// Reconciliation contains the storage and use case shared with live payments.
type Reconciliation struct {
	Users   tg.Users
	Repo    stickerbot.Repo
	Service *stickerbot.Service
}

// Reconcile records invoice charges missed by the update handler: a valid one
// grants Pro, any other waits for support.
func (p Payments) Reconcile(ctx context.Context, d Reconciliation) error {
	history, err := p.scanHistory(ctx, d.Repo)
	if err != nil {
		return err
	}
	for charge, payer := range history.activeRefunds {
		if err := d.recordRefund(ctx, charge, payer); err != nil {
			return err
		}
	}
	for _, payment := range history.missing {
		if _, refunded := history.refunds[payment.ChargeID]; refunded {
			if err := d.recordRefund(ctx, payment.ChargeID, payment.TgUserID); err != nil {
				return err
			}
			continue
		}
		if err := d.restore(ctx, payment); err != nil {
			return err
		}
	}
	return nil
}

type starHistory struct {
	missing       []stickerbot.Payment
	refunds       map[string]struct{}
	activeRefunds map[string]int64
}

func (p Payments) scanHistory(ctx context.Context, repo stickerbot.Repo) (starHistory, error) {
	history := starHistory{refunds: make(map[string]struct{}), activeRefunds: make(map[string]int64)}
	for offset := 0; ; offset += starPageSize {
		page, err := p.starPage(ctx, offset)
		if err != nil {
			return starHistory{}, err
		}
		if err := history.addPage(ctx, repo, page); err != nil {
			return starHistory{}, err
		}
		if len(page) < starPageSize {
			return history, nil
		}
	}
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

func (h *starHistory) addPage(ctx context.Context, repo stickerbot.Repo, page []models.StarTransaction) error {
	var purchases []stickerbot.Payment
	ids := make([]string, 0, len(page))
	for _, tx := range page {
		if tx.ID != "" && tx.Receiver != nil && tx.Receiver.User != nil {
			h.refunds[tx.ID] = struct{}{}
			ids = append(ids, tx.ID)
		} else if payment, ok := invoiceCharge(tx); ok {
			purchases = append(purchases, payment)
			ids = append(ids, payment.ChargeID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	rows, err := repo.Payments(ctx, ids)
	if err != nil {
		return fmt.Errorf("lookup stars ledger payments: %w", err)
	}
	existing := make(map[string]struct{}, len(rows))
	for _, payment := range rows {
		existing[payment.ChargeID] = struct{}{}
		if _, refunded := h.refunds[payment.ChargeID]; refunded && payment.RefundedAt.IsZero() {
			h.activeRefunds[payment.ChargeID] = payment.TgUserID
		}
	}
	for _, payment := range purchases {
		if _, hasRow := existing[payment.ChargeID]; !hasRow {
			h.missing = append(h.missing, payment)
		}
	}
	return nil
}

func (d Reconciliation) recordRefund(ctx context.Context, charge string, payer int64) error {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	if _, err := d.Service.RecordRefund(ctx, charge, payer); err != nil && !errors.Is(err, stickerbot.ErrAlreadyRefunded) {
		return fmt.Errorf("restore stars refund: %w", err)
	}
	return nil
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

func (d Reconciliation) restore(ctx context.Context, payment stickerbot.Payment) error {
	ctx, cancel := context.WithTimeout(ctx, ledgerCallTimeout)
	defer cancel()
	user, found, err := d.Users.Lookup(ctx, payment.TgUserID)
	if err != nil {
		return fmt.Errorf("lookup stars payer: %w", err)
	}
	if !found {
		user, err = d.Users.Ensure(ctx, payment.TgUserID, "")
		if err != nil {
			return fmt.Errorf("restore stars payer: %w", err)
		}
	}
	payment.User = stickerbot.UserID(user)
	if _, err := d.Service.CompletePayment(ctx, payment); err != nil && !errors.Is(err, stickerbot.ErrAlreadyRefunded) {
		return fmt.Errorf("restore stars payment: %w", err)
	}
	return nil
}
