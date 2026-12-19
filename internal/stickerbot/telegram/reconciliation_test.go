package telegram_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func TestReconcilePass(t *testing.T) {
	now := ledgerNow()
	term := now.Add(stickerbot.ProPeriod)
	invalid := invoicePayment("wrong-price", 400)
	invalid["amount"] = 1
	subscription := invoicePayment("subscription", 700)
	subscription["source"].(map[string]any)["subscription_period"] = 2592000
	tests := []struct {
		name       string
		paid       []stickerbot.Payment // recorded before the pass
		concurrent stickerbot.Payment   // recorded by another request right after the first lookup, if set
		users      ledgerUsers
		ledger     map[int][]ledgerRow
		send       []answer // Telegram's answers to the notices, ok once used up
		pass       telegram.Pass
		want       ledgerDB
		notices    map[int64]string // a part of the one notice each payer gets
		lookups    int              // one per page with a charge
	}{
		{
			name: "every kind of missed charge and refund",
			paid: []stickerbot.Payment{
				{ChargeID: "unlinked", TgUserID: 200},
				{ChargeID: "active", TgUserID: 500, User: "active-user"},
			},
			concurrent: stickerbot.Payment{ChargeID: "concurrent", TgUserID: 600, User: "late-user"},
			users:      payers(100, 400, 700),
			ledger: map[int][]ledgerRow{
				0: fullPage(
					invoiceRefund("refunded", 300), invoicePayment("unlinked", 200),
					invoiceRefund("active", 500), invoiceRefund("concurrent", 600),
				),
				100: {
					invoicePayment("missing", 100), invoicePayment("refunded", 300), invoicePayment("concurrent", 600),
					invalid, subscription,
				},
			},
			pass: telegram.Pass{Restored: 1, Refunded: 3, Cases: 2, OpenCases: 2},
			want: ledgerDB{
				refunded: map[string]bool{
					"unlinked": false, "active": true, "refunded": true, "concurrent": true,
					"missing": false, "wrong-price": false, "subscription": false,
				},
				issues: map[string]stickerbot.PaymentIssue{
					"wrong-price": stickerbot.IssueUnknownOffer, "subscription": stickerbot.IssueUnknownOffer,
				},
				pro: map[stickerbot.UserID]time.Time{"active-user": now, "late-user": now, "100": term},
			},
			notices: map[int64]string{
				100: "Нашёл твою оплату — Pro активен до 12.01.2027", 400: "/paysupport", 700: "/paysupport",
			},
			lookups: 2,
		},
		{
			name:  "page boundary: a purchase refunded on the next page, a refund before its purchase",
			users: payers(100, 200),
			ledger: map[int][]ledgerRow{
				0:   fullPage(invoicePayment("refunded-later", 100), invoiceRefund("refunded-first", 200)),
				100: {invoiceRefund("refunded-later", 100), invoicePayment("refunded-first", 200)},
			},
			pass: telegram.Pass{Restored: 1, Refunded: 2},
			want: ledgerDB{
				refunded: map[string]bool{"refunded-later": true, "refunded-first": true},
				pro:      map[stickerbot.UserID]time.Time{"100": now},
			},
			notices: map[int64]string{100: "Нашёл твою оплату"},
			lookups: 2,
		},
		{
			name:   "a payer without a profile: recorded unlinked for support",
			users:  payers(),
			ledger: map[int][]ledgerRow{0: {invoicePayment("orphan", 300)}},
			pass:   telegram.Pass{Cases: 1, OpenCases: 1},
			want: ledgerDB{
				refunded: map[string]bool{"orphan": false},
				issues:   map[string]stickerbot.PaymentIssue{"orphan": stickerbot.IssueNoProfile},
			},
			notices: map[int64]string{300: "/paysupport"},
			lookups: 1,
		},
		{
			name:    "a notice that fails is not retried",
			users:   payers(100),
			ledger:  map[int][]ledgerRow{0: {invoicePayment("quiet", 100)}},
			send:    []answer{serverError()},
			pass:    telegram.Pass{Restored: 1},
			want:    ledgerDB{refunded: map[string]bool{"quiet": false}, pro: map[stickerbot.UserID]time.Time{"100": term}},
			lookups: 1,
		},
		{
			name:   "open cases include those recorded before",
			paid:   []stickerbot.Payment{{ChargeID: "old-case", TgUserID: 400, Issue: stickerbot.IssueNoProfile}},
			users:  payers(),
			ledger: map[int][]ledgerRow{0: {invoicePayment("old-case", 400)}},
			pass:   telegram.Pass{OpenCases: 1},
			want: ledgerDB{
				refunded: map[string]bool{"old-case": false},
				issues:   map[string]stickerbot.PaymentIssue{"old-case": stickerbot.IssueNoProfile},
			},
			lookups: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			repo := &ledgerRepo{FakeRepo: stickerbottest.NewFakeRepo(ledgerNow), concurrent: tt.concurrent}
			for _, p := range tt.paid {
				_, err := repo.AddPayment(ctx, p, stickerbot.ProPeriod, now)
				require.NoError(t, err)
			}
			ledger := ledgerAPI(t, tt.ledger)
			ledger.api.script("sendMessage", tt.send...)
			deps := ledgerDeps(ledger, repo, tt.users)

			pass, err := ledger.Reconcile(ctx, deps, 0)

			require.NoError(t, err)
			require.Equal(t, tt.pass, pass)
			require.Equal(t, tt.want, dbOf(repo.FakeRepo))
			require.Equal(t, tt.lookups, repo.lookups)
			delivered := ledger.delivered(t)
			require.Len(t, delivered, len(tt.notices))
			for payer, part := range tt.notices {
				require.Contains(t, delivered[payer], part)
				require.NotContains(t, delivered[payer], "0001", "no zero date")
			}

			notices := len(ledger.api.all("sendMessage"))
			again, err := ledger.Reconcile(ctx, deps, pass.Next)
			require.NoError(t, err)
			require.Equal(t, telegram.Pass{Next: pass.Next, OpenCases: pass.OpenCases}, again, "a rerun changes nothing")
			require.Equal(t, tt.want, dbOf(repo.FakeRepo))
			require.Len(t, ledger.api.all("sendMessage"), notices, "each notice is tried once")
		})
	}
}

func TestReconcileResumesAtCursor(t *testing.T) {
	ctx := t.Context()
	ledger := ledgerAPI(t, map[int][]ledgerRow{0: fullPage(), 100: fullPage(), 200: ledgerPage(50)})
	repo := stickerbottest.NewFakeRepo(ledgerNow)
	deps := ledgerDeps(ledger, repo, payers(100))

	pass, err := ledger.Reconcile(ctx, deps, 0)
	require.NoError(t, err)
	require.Equal(t, telegram.Pass{Next: 100}, pass, "the next pass rereads the tail page and the one before")

	ledger.setPage(200, ledgerPage(51, invoicePayment("appended", 100)))
	reads := ledger.readCount()
	pass, err = ledger.Reconcile(ctx, deps, pass.Next)
	require.NoError(t, err)
	require.Equal(t, telegram.Pass{Next: 100, Restored: 1}, pass)
	require.Equal(t, 2, ledger.readCount()-reads, "the head of the ledger is not read again")
	appended, err := repo.Payment(ctx, "appended")
	require.NoError(t, err)
	require.Equal(t, stickerbot.UserID("100"), appended.User)
	require.Contains(t, ledger.delivered(t)[100], "Нашёл твою оплату")
}

// The cursor points at the last page read, so an exact multiple of the page
// size must not skip a transaction appended to a full tail page.
func TestReconcileCursor(t *testing.T) {
	tests := []struct {
		name   string
		from   int
		ledger map[int][]ledgerRow
		next   int
		reads  int
	}{
		{name: "empty ledger", ledger: map[int][]ledgerRow{0: {}}, next: 0, reads: 1},
		{name: "one page short of full", ledger: map[int][]ledgerRow{0: ledgerPage(99)}, next: 0, reads: 1},
		{name: "exactly one page", ledger: map[int][]ledgerRow{0: fullPage(), 100: {}}, next: 0, reads: 2},
		{name: "exactly two pages", ledger: map[int][]ledgerRow{0: fullPage(), 100: fullPage(), 200: {}}, next: 100, reads: 3},
		{name: "page and one more", ledger: map[int][]ledgerRow{0: fullPage(), 100: ledgerPage(1)}, next: 0, reads: 2},
		{name: "ledger shrank below the cursor", from: 300, ledger: map[int][]ledgerRow{300: {}}, next: 200, reads: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ledger := ledgerAPI(t, tt.ledger)
			deps := ledgerDeps(ledger, stickerbottest.NewFakeRepo(ledgerNow), payers(100))

			pass, err := ledger.Reconcile(t.Context(), deps, tt.from)

			require.NoError(t, err)
			require.Equal(t, tt.next, pass.Next)
			require.Equal(t, tt.reads, ledger.readCount())
		})
	}
}

func TestReconcileRerunConvergesAfterFailure(t *testing.T) {
	now := ledgerNow()
	term := now.Add(stickerbot.ProPeriod)
	const from = 100 // a cursor inside the ledger, so that a failed pass visibly keeps it
	tests := []struct {
		name string
		paid []stickerbot.Payment // recorded before the run
		// ledger is Telegram's history by page offset; a page it lacks fails
		// to load. rerun, if set, adds pages before the rerun.
		ledger, rerun map[int][]ledgerRow
		// fault breaks the database with err; a nil err repairs it.
		fault       func(r *ledgerRepo, err error)
		wantErr     string
		notRecorded int      // charges the failed pass counts as failed
		failed      ledgerDB // after the failed run
		done        ledgerDB // after the rerun
		calls       map[string]int
	}{
		{
			name:    "ledger page fails: the pass ends there",
			ledger:  map[int][]ledgerRow{100: fullPage(invoicePayment("missing", 100))},
			rerun:   map[int][]ledgerRow{200: nil},
			wantErr: "getStarTransactions",
			failed: ledgerDB{
				refunded: map[string]bool{"missing": false}, pro: map[stickerbot.UserID]time.Time{"100": term},
			},
			done: ledgerDB{
				refunded: map[string]bool{"missing": false}, pro: map[stickerbot.UserID]time.Time{"100": term},
			},
			calls: map[string]int{"AddPayment": 1},
		},
		{
			name:    "lookup of a later page fails",
			ledger:  map[int][]ledgerRow{100: fullPage(invoicePayment("a", 100)), 200: {invoicePayment("b", 200)}},
			fault:   func(r *ledgerRepo, err error) { r.failSecond = err },
			wantErr: "lookup stars ledger payments",
			failed: ledgerDB{
				refunded: map[string]bool{"a": false}, pro: map[stickerbot.UserID]time.Time{"100": term},
			},
			done: ledgerDB{
				refunded: map[string]bool{"a": false, "b": false},
				pro:      map[stickerbot.UserID]time.Time{"100": term, "200": term},
			},
			calls: map[string]int{"AddPayment": 2},
		},
		{
			name:        "payment answer lost after commit",
			ledger:      map[int][]ledgerRow{100: {invoicePayment("a", 100), invoicePayment("b", 200)}},
			fault:       func(r *ledgerRepo, err error) { r.Lose("AddPayment", err) },
			wantErr:     "2 stars charges not recorded",
			notRecorded: 2,
			failed: ledgerDB{
				refunded: map[string]bool{"a": false, "b": false},
				pro:      map[stickerbot.UserID]time.Time{"100": term, "200": term},
			},
			done: ledgerDB{
				refunded: map[string]bool{"a": false, "b": false},
				pro:      map[stickerbot.UserID]time.Time{"100": term, "200": term},
			},
			calls: map[string]int{"AddPayment": 2},
		},
		{
			name:        "refund write fails",
			paid:        []stickerbot.Payment{{ChargeID: "active", TgUserID: 500, User: "active-user"}},
			ledger:      map[int][]ledgerRow{100: {invoiceRefund("active", 500), invoicePayment("active", 500)}},
			fault:       func(r *ledgerRepo, err error) { r.Fail("RefundPayment", err) },
			wantErr:     "1 stars charges not recorded",
			notRecorded: 1,
			failed: ledgerDB{
				refunded: map[string]bool{"active": false}, pro: map[stickerbot.UserID]time.Time{"active-user": term},
			},
			done: ledgerDB{
				refunded: map[string]bool{"active": true}, pro: map[stickerbot.UserID]time.Time{"active-user": now},
			},
			calls: map[string]int{"RefundPayment": 2},
		},
		{
			name:        "refund write fails: its purchase on the same page is not granted",
			ledger:      map[int][]ledgerRow{100: {invoiceRefund("returned", 100), invoicePayment("returned", 100)}},
			fault:       func(r *ledgerRepo, err error) { r.Fail("RefundPayment", err) },
			wantErr:     "1 stars charges not recorded",
			notRecorded: 1,
			done:        ledgerDB{refunded: map[string]bool{"returned": true}},
			calls:       map[string]int{"RefundPayment": 2, "AddPayment": 0},
		},
		{
			name: "one charge fails, the others are recorded",
			ledger: map[int][]ledgerRow{100: {
				invoicePayment("a", 100), invoicePayment("b", 200), invoicePayment("c", 300),
			}},
			fault:       func(r *ledgerRepo, err error) { r.failCharge, r.failErr = "b", err },
			wantErr:     "1 stars charges not recorded",
			notRecorded: 1,
			failed: ledgerDB{
				refunded: map[string]bool{"a": false, "c": false},
				pro:      map[stickerbot.UserID]time.Time{"100": term, "300": term},
			},
			done: ledgerDB{
				refunded: map[string]bool{"a": false, "b": false, "c": false},
				pro:      map[stickerbot.UserID]time.Time{"100": term, "200": term, "300": term},
			},
			calls: map[string]int{"AddPayment": 3},
		},
		{
			name:    "open cases cannot be counted",
			ledger:  map[int][]ledgerRow{100: {invoicePayment("a", 100)}},
			fault:   func(r *ledgerRepo, err error) { r.Fail("OpenPaymentCases", err) },
			wantErr: "open cases",
			failed: ledgerDB{
				refunded: map[string]bool{"a": false}, pro: map[stickerbot.UserID]time.Time{"100": term},
			},
			done: ledgerDB{
				refunded: map[string]bool{"a": false}, pro: map[stickerbot.UserID]time.Time{"100": term},
			},
			calls: map[string]int{"AddPayment": 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			repo := &ledgerRepo{FakeRepo: stickerbottest.NewFakeRepo(ledgerNow)}
			for _, p := range tt.paid {
				_, err := repo.AddPayment(ctx, p, stickerbot.ProPeriod, now)
				require.NoError(t, err)
			}
			ledger := ledgerAPI(t, tt.ledger)
			deps := ledgerDeps(ledger, repo, payers(100, 200, 300))
			if tt.fault != nil {
				tt.fault(repo, errors.New("db down"))
			}

			pass, err := ledger.Reconcile(ctx, deps, from)

			require.ErrorContains(t, err, tt.wantErr)
			require.NotContains(t, err.Error(), ledgerFailureBody)
			require.Equal(t, from, pass.Next, "the next pass repeats this one")
			require.Equal(t, tt.notRecorded, pass.Failed)
			require.Equal(t, tt.failed, dbOf(repo.FakeRepo), "nothing is granted wrongly")

			if tt.fault != nil {
				tt.fault(repo, nil)
			}
			for offset, rows := range tt.rerun {
				ledger.setPage(offset, rows)
			}
			_, err = ledger.Reconcile(ctx, deps, from)
			require.NoError(t, err)
			require.Equal(t, tt.done, dbOf(repo.FakeRepo), "each charge applied once")
			for method, n := range tt.calls {
				require.Equal(t, n, repo.Count(method), "%s calls", method)
			}
		})
	}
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
