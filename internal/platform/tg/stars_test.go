package tg

import (
	"log/slog"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
	"github.com/alexe0110/most-app/internal/platform/stars/starstest"
)

const okTrue = `{"ok":true,"result":true}`

func newStarsEnv(t *testing.T) (Stars, *sendServer) {
	t.Helper()
	s, srv, _ := newSendEnv(t, slog.LevelDebug)
	return NewStars(s.api, s.log), srv
}

func TestPaymentCharge(t *testing.T) {
	t.Parallel()
	ref := starstest.Ref("stickers", "pro30", 100, starstest.Now().Add(24*time.Hour))
	end := starstest.Now().Add(stars.SubscriptionPeriod)
	charge := stars.Charge{
		ID: "ch1", Payer: 100, Payload: ref, Currency: stars.Currency, Amount: 99, Source: stars.SourceUpdate,
	}
	recurring := charge
	recurring.Recurring, recurring.ExpiresAt = true, end
	first := recurring
	first.FirstRecurring = true
	undated := starstest.Renewal("ch1", ref, 99, end)
	undated.SubscriptionExpirationDate = 0
	tests := []struct {
		name    string
		updates []models.SuccessfulPayment // each one reads as want
		want    stars.Charge
		kind    stars.Kind
		until   time.Time // zero: PaidUntil reports insufficient facts
	}{
		{"one-time", []models.SuccessfulPayment{starstest.Payment("ch1", ref, 99)}, charge, stars.KindInitial, time.Time{}},
		{"duplicate update: one charge id", starstest.Duplicate(starstest.Payment("ch1", ref, 99)), charge, stars.KindInitial, time.Time{}},
		{"first recurring", []models.SuccessfulPayment{starstest.FirstRecurring("ch1", ref, 99, end)}, first, stars.KindInitial, end},
		{"recurring renewal", []models.SuccessfulPayment{starstest.Renewal("ch1", ref, 99, end)}, recurring, stars.KindRenewal, end},
		{
			"renewal without an expiration date", []models.SuccessfulPayment{undated},
			stars.Charge{ID: "ch1", Payer: 100, Payload: ref, Currency: stars.Currency, Amount: 99, Recurring: true, Source: stars.SourceUpdate},
			stars.KindRenewal, time.Time{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, sp := range tt.updates {
				got := PaymentCharge(100, sp)

				require.Equal(t, tt.want, got)
				require.Equal(t, tt.kind, stars.Classify(got))
				until, ok := got.PaidUntil()
				require.Equal(t, !tt.until.IsZero(), ok)
				require.Equal(t, tt.until, until)
			}
		})
	}
}

func TestLedgerCharge(t *testing.T) {
	t.Parallel()
	ref := starstest.Ref("stickers", "pro30", 100, starstest.Now().Add(24*time.Hour))
	payment := stars.Charge{
		ID: "ch1", Payer: 100, Payload: ref, Currency: stars.Currency, Amount: 99, Source: stars.SourceLedger,
	}
	subscription := payment
	subscription.SubscriptionPeriod = stars.SubscriptionPeriod
	fractional := payment
	fractional.Fractional = true
	// edit changes a fresh payment: its partners are pointers, shared by copies.
	edit := func(f func(*models.StarTransaction)) models.StarTransaction {
		tx := starstest.LedgerPayment("ch1", ref, 100, 99)
		f(&tx)
		return tx
	}
	tests := []struct {
		name string
		tx   models.StarTransaction
		want stars.Charge
		ok   bool
		kind stars.Kind
	}{
		{"one-time payment", starstest.LedgerPayment("ch1", ref, 100, 99), payment, true, stars.KindInitial},
		{"subscription: no is_recurring", starstest.LedgerSubscription("ch1", ref, 100, 99), subscription, true, stars.KindUnknown},
		{"fractional: kept for the bot to decide", edit(func(tx *models.StarTransaction) { tx.NanostarAmount = 5 }), fractional, true, stars.KindInitial},
		{"refund", starstest.LedgerRefund("ch1", 100), stars.Charge{ID: "ch1", Payer: 100, Refund: true, Source: stars.SourceLedger}, true, stars.KindRefund},
		{"Fragment withdrawal", starstest.LedgerOther("w1"), stars.Charge{}, false, ""},
		{"paid media", edit(func(tx *models.StarTransaction) { tx.Source.User.TransactionType = "paid_media_payment" }), stars.Charge{}, false, ""},
		{"no id", edit(func(tx *models.StarTransaction) { tx.ID = "" }), stars.Charge{}, false, ""},
		{"no payer", edit(func(tx *models.StarTransaction) { tx.Source.User.User.ID = 0 }), stars.Charge{}, false, ""},
		{
			"receiver is no user", edit(func(tx *models.StarTransaction) {
				tx.Receiver = &models.TransactionPartner{Type: models.TransactionPartnerTypeFragment}
			}), stars.Charge{}, false, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ledgerCharge(tt.tx)
			require.Equal(t, tt.ok, ok)
			require.Equal(t, tt.want, got)
			if ok {
				require.Equal(t, tt.kind, stars.Classify(got))
			}
		})
	}
}

func TestStars_Page(t *testing.T) {
	t.Parallel()
	ref := starstest.Ref("stickers", "pro30", 100, starstest.Now().Add(24*time.Hour))
	pay := stars.Charge{ID: "ch1", Payer: 100, Payload: ref, Currency: stars.Currency, Amount: 99, Source: stars.SourceLedger}
	refund := stars.Charge{ID: "ch0", Payer: 200, Refund: true, Source: stars.SourceLedger}
	tests := []struct {
		name    string
		body    string // the answer; "" fails with a Telegram error
		charges []stars.Charge
		full    bool
		err     bool
	}{
		{
			name:    "full page: the ledger may go on",
			body:    starstest.LedgerBody(t, starstest.Page(3, starstest.LedgerPayment("ch1", ref, 100, 99), starstest.LedgerRefund("ch0", 200))...),
			charges: []stars.Charge{pay, refund}, full: true,
		},
		{
			name:    "partial page: the ledger ends",
			body:    starstest.LedgerBody(t, starstest.Page(2, starstest.LedgerPayment("ch1", ref, 100, 99))...),
			charges: []stars.Charge{pay},
		},
		{name: "empty ledger", body: starstest.LedgerBody(t)},
		{name: "uncertain response", body: starstest.UncertainBody, err: true},
		{name: "Telegram error", err: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st, srv := newStarsEnv(t)
			if tt.body == "" {
				srv.fail = &apiFailure{code: 500, desc: "Internal Server Error"}
			} else {
				srv.bodies = map[string]string{"getStarTransactions": tt.body}
			}

			page, err := st.Page(t.Context(), 200, 3)

			req := srv.last(t)
			require.Equal(t, "getStarTransactions", req.method)
			require.Equal(t, "200", req.form["offset"])
			require.Equal(t, "3", req.form["limit"])
			if tt.err {
				require.ErrorContains(t, err, "getStarTransactions")
				require.NotContains(t, err.Error(), "private text", "the answer never reaches the error")
				return
			}
			require.NoError(t, err)
			require.Equal(t, StarsPage{Charges: tt.charges, Full: tt.full}, page)
		})
	}
}

func TestStars_Page_lateRefund(t *testing.T) {
	t.Parallel()
	st, srv := newStarsEnv(t)
	ref := starstest.Ref("stickers", "pro30", 100, starstest.Now().Add(24*time.Hour))
	pages := starstest.LateRefund("late", ref, 100, 99, 2)
	var got []stars.Charge
	for i, txs := range pages {
		srv.bodies = map[string]string{"getStarTransactions": starstest.LedgerBody(t, txs...)}
		page, err := st.Page(t.Context(), 2*i, 2)
		require.NoError(t, err)
		require.Equal(t, i == 0, page.Full, "page %d", i)
		got = append(got, page.Charges...)
	}
	require.Equal(t, []stars.Kind{stars.KindInitial, stars.KindRefund}, []stars.Kind{stars.Classify(got[0]), stars.Classify(got[1])})
	require.Equal(t, got[0].ID, got[1].ID, "the refund keeps the charge's id")
}

func TestStars_Refund(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
		fail *apiFailure
		err  string // a part of the error; "" for none
	}{
		{name: "refunded", body: okTrue},
		{
			name: "already refunded: Telegram's description stays for the bot",
			fail: &apiFailure{code: 400, desc: "Bad Request: CHARGE_ALREADY_REFUNDED"}, err: "CHARGE_ALREADY_REFUNDED",
		},
		{name: "uncertain response", body: starstest.UncertainBody, err: "refundStarPayment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st, srv := newStarsEnv(t)
			srv.fail, srv.bodies = tt.fail, map[string]string{"refundStarPayment": tt.body}

			err := st.Refund(t.Context(), 7, "ch1")

			req := srv.last(t)
			require.Equal(t, "refundStarPayment", req.method)
			require.Equal(t, "7", req.form["user_id"])
			require.Equal(t, "ch1", req.form["telegram_payment_charge_id"])
			if tt.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.err)
			require.ErrorContains(t, err, "refundStarPayment")
			require.NotContains(t, err.Error(), sendTestToken)
		})
	}
}

func TestStars_CreateSubscriptionLink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		period time.Duration
		fail   *apiFailure
		err    error // by errors.Is
		called bool  // the request reached Telegram
	}{
		{name: "30 days", period: stars.SubscriptionPeriod, called: true},
		{name: "no period: not a subscription", err: errSubscriptionPeriod},
		{name: "a week", period: 7 * 24 * time.Hour, err: errSubscriptionPeriod},
		{name: "31 days", period: 31 * 24 * time.Hour, err: errSubscriptionPeriod},
		{name: "Telegram refuses", period: stars.SubscriptionPeriod, fail: &apiFailure{code: 400, desc: "Bad Request: SUBSCRIPTION_PRICE_INVALID"}, err: bot.ErrorBadRequest, called: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st, srv := newStarsEnv(t)
			srv.fail, srv.bodies = tt.fail, map[string]string{"createInvoiceLink": `{"ok":true,"result":"https://t.me/$sub"}`}
			ref := starstest.Ref("tools", "credits", 100, starstest.Now().Add(24*time.Hour))

			link, err := st.CreateSubscriptionLink(t.Context(), StarsSubscription{
				Title: "Pro", Description: "Pro for 30 days", Payload: ref, Label: "Pro", Amount: 99, Period: tt.period,
			})

			srv.mu.Lock()
			calls := len(srv.reqs)
			srv.mu.Unlock()
			require.Equal(t, tt.called, calls > 0)
			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
				require.ErrorContains(t, err, "createInvoiceLink")
				return
			}
			require.NoError(t, err)
			require.Equal(t, "https://t.me/$sub", link)
			req := srv.last(t)
			require.Equal(t, "createInvoiceLink", req.method)
			require.Equal(t, stars.Currency, req.form["currency"])
			require.Equal(t, "2592000", req.form["subscription_period"])
			require.Equal(t, ref, req.form["payload"])
			require.JSONEq(t, `[{"label":"Pro","amount":99}]`, req.form["prices"])
			require.Empty(t, req.form["provider_token"])
		})
	}
}

func TestStars_EditSubscription(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		canceled bool
		fail     *apiFailure
		want     string // is_canceled on the wire
	}{
		{name: "cancel: access stays until the period ends", canceled: true, want: "true"},
		{name: "restore one the bot canceled", canceled: false, want: "false"},
		{name: "Telegram refuses", canceled: true, fail: &apiFailure{code: 400, desc: "Bad Request: SUBSCRIPTION_NOT_FOUND"}, want: "true"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st, srv := newStarsEnv(t)
			srv.fail, srv.bodies = tt.fail, map[string]string{"editUserStarSubscription": okTrue}

			err := st.EditSubscription(t.Context(), 7, "ch1", tt.canceled)

			req := srv.last(t)
			require.Equal(t, "editUserStarSubscription", req.method)
			require.Equal(t, "7", req.form["user_id"])
			require.Equal(t, "ch1", req.form["telegram_payment_charge_id"])
			require.Equal(t, tt.want, req.form["is_canceled"])
			if tt.fail != nil {
				require.ErrorIs(t, err, bot.ErrorBadRequest)
				require.ErrorContains(t, err, "editUserStarSubscription")
				return
			}
			require.NoError(t, err)
			if tt.canceled {
				// What the bot records after the call: canceled, paid ahead.
				sub := starstest.CanceledWithAccess(starstest.Now(), 10*24*time.Hour)
				kind, _ := sub.Event(starstest.Now())
				require.Equal(t, stars.KindCancellation, kind)
				require.True(t, sub.Active(starstest.Now()), "access stays until the paid period ends")
			}
		})
	}
}
