package tg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/alexe0110/most-app/internal/platform/stars"
)

// starsCallTimeout bounds one call to a Stars method; a ledger page of 100
// transactions is the largest answer.
const starsCallTimeout = 15 * time.Second

// errSubscriptionPeriod refuses a subscription link Telegram would refuse.
var errSubscriptionPeriod = errors.New("stars subscription period must be 30 days")

// Stars is the bot's Telegram Stars account: refunds, the ledger and
// subscriptions. Each call has its own timeout and is traced; it logs nothing
// and returns the error, which never carries the bot token. Invoices and
// pre-checkout answers are messages: they are on Sender.
type Stars struct {
	api *bot.Bot
	log *slog.Logger
}

// NewStars makes the Stars account over api, tracing calls to log.
func NewStars(api *bot.Bot, log *slog.Logger) Stars { return Stars{api: api, log: log} }

// Refund returns a Stars payment to its payer. Telegram's description stays in
// the error, so the caller can tell CHARGE_ALREADY_REFUNDED.
func (s Stars) Refund(ctx context.Context, user int64, chargeID string) error {
	ctx, cancel := context.WithTimeout(ctx, starsCallTimeout)
	defer cancel()
	start := time.Now()
	_, err := s.api.RefundStarPayment(ctx, &bot.RefundStarPaymentParams{UserID: user, TelegramPaymentChargeID: chargeID})
	TraceAPI(ctx, s.log, "refundStarPayment", start)
	return APIError("refundStarPayment", err)
}

// StarsPage is one page of the bot's Stars ledger.
type StarsPage struct {
	// Charges are the page's invoice charges and refunds, in ledger order;
	// every other transaction is dropped.
	Charges []stars.Charge
	// Full means the page had as many transactions as asked for: the ledger
	// may go on.
	Full bool
}

// Page reads up to limit transactions of the bot's Stars ledger from offset.
// The error omits the answer: an unreadable one may carry payment details.
func (s Stars) Page(ctx context.Context, offset, limit int) (StarsPage, error) {
	ctx, cancel := context.WithTimeout(ctx, starsCallTimeout)
	defer cancel()
	start := time.Now()
	page, err := s.api.GetStarTransactions(ctx, &bot.GetStarTransactionsParams{Offset: offset, Limit: limit})
	TraceAPI(ctx, s.log, "getStarTransactions", start)
	if err != nil {
		return StarsPage{}, PrivateAPIError("getStarTransactions", err)
	}
	out := StarsPage{Full: len(page.Transactions) >= limit}
	for _, tx := range page.Transactions {
		if c, ok := ledgerCharge(tx); ok {
			out.Charges = append(out.Charges, c)
		}
	}
	return out, nil
}

// StarsSubscription is an invoice link for a Stars subscription: Telegram
// charges Amount every Period until the payer or the bot cancels it.
type StarsSubscription struct {
	Title, Description, Payload, Label string
	Amount                             int
	// Period must be stars.SubscriptionPeriod: Telegram allows no other.
	Period time.Duration
}

// CreateSubscriptionLink makes an invoice link for a Stars subscription. A
// period other than 30 days is refused before any call.
func (s Stars) CreateSubscriptionLink(ctx context.Context, sub StarsSubscription) (string, error) {
	if sub.Period != stars.SubscriptionPeriod {
		return "", fmt.Errorf("createInvoiceLink: %w, got %s", errSubscriptionPeriod, sub.Period)
	}
	ctx, cancel := context.WithTimeout(ctx, starsCallTimeout)
	defer cancel()
	start := time.Now()
	link, err := s.api.CreateInvoiceLink(ctx, &bot.CreateInvoiceLinkParams{
		Title: sub.Title, Description: sub.Description, Payload: sub.Payload,
		Currency: stars.Currency, Prices: []models.LabeledPrice{{Label: sub.Label, Amount: sub.Amount}},
		SubscriptionPeriod: int(sub.Period.Seconds()),
	})
	TraceAPI(ctx, s.log, "createInvoiceLink", start)
	if err != nil {
		return "", APIError("createInvoiceLink", err)
	}
	return link, nil
}

// EditSubscription cancels the renewal of a payer's subscription (canceled
// true), identified by the charge id of one of its payments, or restores one
// the bot canceled. A canceled subscription keeps its access until the paid
// period ends.
func (s Stars) EditSubscription(ctx context.Context, user int64, chargeID string, canceled bool) error {
	ctx, cancel := context.WithTimeout(ctx, starsCallTimeout)
	defer cancel()
	start := time.Now()
	_, err := s.api.EditUserStarSubscription(ctx, &bot.EditUserStarSubscriptionParams{
		UserID: user, TelegramPaymentChargeID: chargeID, IsCanceled: canceled,
	})
	TraceAPI(ctx, s.log, "editUserStarSubscription", start)
	return APIError("editUserStarSubscription", err)
}
