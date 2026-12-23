package telegram_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

const (
	unrecorded = "Прошлую оплату я ещё не записал, поэтому новый счёт не выставляю"
	openCase   = "По прошлой оплате я не смог выдать покупку, и, пока это не решено, новый счёт не выставляю."
)

// notRecorded delivers a paid Pro invoice while the database fails.
func (e *env) notRecorded(charge string) {
	e.repo.Fail("AddPayment", errors.New("db down"))
	e.paid(charge)
	e.repo.Fail("AddPayment", nil)
}

// chargeCase delivers ch1 at a price no offer explains: it waits for support.
func (e *env) chargeCase() { e.send(paymentFor("ch1", stickerbot.ProProduct, stickerbot.ProPrice+1)) }

// reconcile records what Telegram's ledger has and the database lacks.
func (e *env) reconcile(rows ...ledgerRow) error {
	l := ledgerAPI(e.t, map[int][]ledgerRow{0: rows})
	_, err := l.Reconcile(e.t.Context(), ledgerDeps(l, e.repo, ledgerUsers{userTg: string(userID)}), 0)
	return err
}

// While an earlier charge of the user is unresolved no button sells anything, an
// old one and one of another product included. Once it is recorded, whatever
// recorded it, they sell again.
func TestNoPurchaseWhileUnresolved(t *testing.T) {
	buttons := []string{"st:buy", "st:buy:pro30:command", "st:buy:pro30:start", "st:buy:mosaic1:limit", "st:buy:mosaic5:command"}
	tests := []struct {
		name  string
		setup func(*env)
		want  string // the refusal; "": an invoice comes
	}{
		{name: "nothing was paid", setup: func(*env) {}},
		{name: "a settled charge", setup: func(e *env) { e.paid("ch1") }},
		{name: "not recorded", setup: func(e *env) { e.notRecorded("ch1") }, want: unrecorded},
		{name: "not recorded: the payer has no account", setup: func(e *env) {
			e.b.ProcessUpdate(e.t.Context(), payment("ch1"))
		}, want: unrecorded},
		{name: "not recorded, another lease since", setup: func(e *env) { e.notRecorded("ch1"); e.resetDialogs() }, want: unrecorded},
		{name: "not recorded, data deleted since", setup: func(e *env) { e.notRecorded("ch1"); e.press("st:wy") }, want: unrecorded},
		{name: "one of two recorded", setup: func(e *env) { e.notRecorded("ch1"); e.notRecorded("ch2"); e.paid("ch1") }, want: unrecorded},
		{name: "only the answer was lost", setup: func(e *env) {
			e.repo.Lose("AddPayment", errors.New("connection reset"))
			e.paid("ch1")
			require.Contains(e.t, e.api.lastText(e.t).form["text"], "Спасибо! Pro активен")
		}},
		{name: "recorded when delivered again", setup: func(e *env) { e.notRecorded("ch1"); e.paid("ch1") }},
		{name: "recorded by reconciliation", setup: func(e *env) {
			e.notRecorded("ch1")
			require.NoError(e.t, e.reconcile(invoicePayment("ch1", userTg)))
		}},
		{name: "refunded by the admin", setup: func(e *env) { e.notRecorded("ch1"); e.textFrom(adminTg, "/refund ch1 100") }},
		{name: "refunded in Telegram", setup: func(e *env) { e.notRecorded("ch1"); e.send(refunded("ch1")) }},
		{name: "waiting for support", setup: func(e *env) { e.chargeCase() }, want: openCase},
		{name: "waiting for support, data deleted since", setup: func(e *env) { e.chargeCase(); e.press("st:wy") }, want: openCase},
		{name: "recorded as a case", setup: func(e *env) { e.notRecorded("ch1"); e.chargeCase() }, want: openCase},
		{name: "a case refunded", setup: func(e *env) { e.chargeCase(); e.textFrom(adminTg, "/refund ch1") }},
		{name: "another payer's", setup: func(e *env) {
			upd := payment("ch1")
			upd.Message.From = &models.User{ID: 555}
			e.repo.Fail("AddPayment", errors.New("db down"))
			e.send(upd)
			e.repo.Fail("AddPayment", nil)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := salesEnv(t, true)
			e.press("st:buy:mosaic5:command")
			old := e.api.last(t, "sendInvoice").form["payload"]
			tt.setup(e)
			e.repo.Events = nil

			checkout := e.preCheckout(old, stickerbot.MosaicPackPrice).form
			if tt.want == "" {
				require.Equal(t, "true", checkout["ok"], "an invoice from before")
			} else {
				require.Equal(t, "false", checkout["ok"], "an invoice from before")
				require.Contains(t, checkout["error_message"], "Прошлая оплата ещё не разобрана")
				require.Equal(t, []string{"checkout_rejected unresolved"}, e.events())
			}
			e.repo.Events = nil
			for i, data := range buttons {
				told := len(e.api.all("sendMessage"))

				e.press(data)

				require.Empty(t, e.lastToast(), data)
				if tt.want == "" {
					require.Len(t, e.api.all("sendInvoice"), i+2, data)
					continue
				}
				require.Len(t, e.api.all("sendMessage"), told+1, data)
				refusal := e.api.last(t, "sendMessage")
				require.Contains(t, refusal.form["text"], tt.want, data)
				require.Contains(t, refusal.form["text"], "/paysupport", "a message, where the command can be tapped")
				require.Empty(t, refusal.data(t))
			}
			if tt.want != "" {
				require.Len(t, e.api.all("sendInvoice"), 1, "only the one from before")
				require.Empty(t, e.events())
			}
		})
	}
}

// The screens that sell say why nothing is on sale instead of offering it. If the
// payments cannot be read they offer as usual: the button looks once more.
func TestNoPurchaseWhileUnresolved_screens(t *testing.T) {
	pro := func(e *env) { e.text("/pro") }
	tests := []struct {
		name   string
		setup  func(*env)
		show   func(*env)
		always string
		offer  string // said only with something on sale
	}{
		{name: "/pro", show: pro, always: proTerms(), offer: "Мозаики можно купить и отдельно"},
		{name: "/start pro", show: func(e *env) { e.text("/start pro") }, always: proTerms(), offer: "Мозаики можно купить и отдельно"},
		{name: "/pro with Pro", setup: func(e *env) { e.paid("ch0") }, show: pro, always: "⭐ Pro до 12.01.2027"},
		{
			name: "a mosaic with nothing left", setup: (*env).useUpFree, show: func(e *env) { e.mosaicOf("ph1") },
			always: "Бесплатные мозаики закончились: 3 за 30\u00a0дней.", offer: "Можно купить ещё",
		},
	}
	states := []struct {
		name  string
		setup func(*env)
		note  string // "": it sells
	}{
		{name: "nothing unresolved", setup: func(*env) {}},
		{name: "a charge not recorded", setup: func(e *env) { e.notRecorded("ch1") }, note: unrecorded},
		{name: "a case", setup: func(e *env) { e.chargeCase() }, note: openCase},
		{name: "the payments are not read", setup: func(e *env) { e.repo.Fail("HasOpenPaymentCase", errors.New("db down")) }},
	}
	for _, tt := range tests {
		for _, state := range states {
			t.Run(tt.name+", "+state.name, func(t *testing.T) {
				e := salesEnv(t, true)
				if tt.setup != nil {
					tt.setup(e)
				}
				state.setup(e)

				tt.show(e)

				shown := e.api.lastText(t)
				require.Contains(t, shown.form["text"], tt.always)
				require.Equal(t, state.note == "", strings.Contains(strings.Join(shown.data(t), " "), "st:buy"))
				if state.note != "" {
					require.Contains(t, shown.form["text"], state.note)
				}
				if tt.offer != "" {
					require.Equal(t, state.note == "", strings.Contains(shown.form["text"], tt.offer), shown.form["text"])
				}
			})
		}
	}
}

// A preview with nothing on sale does not count as an offer: the event waits for
// the first one that is made.
func TestNoPurchaseWhileUnresolved_offerEvent(t *testing.T) {
	e := salesEnv(t, true)
	e.useUpFree()
	e.chargeCase()
	e.repo.Events = nil

	preview := e.mosaicOf("ph1")
	require.Equal(t, []string{"mosaic_offered"}, e.events())

	e.textFrom(adminTg, "/refund ch1")
	e.press(preview.named(t, "8×6 · 48"))
	require.Equal(t, []string{"mosaic_offered", "free_limit_hit"}, e.events())
}

// A checkout that cannot look up a missed charge takes nothing, and the mark
// stays until the payments are read again.
func TestNoPurchaseWhileUnresolved_checkoutLookupFails(t *testing.T) {
	e := salesEnv(t, true)
	e.press("st:buy:pro30:command")
	invoice := e.api.last(t, "sendInvoice").form["payload"]
	e.notRecorded("ch1")
	e.repo.Events = nil
	e.repo.Fail("Payments", errors.New("db down"))

	answer := e.preCheckout(invoice, stickerbot.ProPrice).form

	require.Equal(t, "false", answer["ok"])
	require.Contains(t, answer["error_message"], "Звёзды не списаны.")
	require.Equal(t, []string{"checkout_rejected unavailable"}, e.events())
	e.repo.Fail("Payments", nil)
	require.Contains(t, e.preCheckout(invoice, stickerbot.ProPrice).form["error_message"], "Прошлая оплата ещё не разобрана")
}
