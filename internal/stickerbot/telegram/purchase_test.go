package telegram_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
	"github.com/alexe0110/most-app/internal/platform/stars/starstest"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

const (
	fiveButton = "🧩 5\u00a0мозаик за 49\u00a0звёзд"
	toMosaic   = "🧩 Вернуться к мозаике"
	comeBack   = "\n\nМожно вернуться к мозаике, которую ты смотрел. Сделаю её, когда подтвердишь."
)

// paidFive delivers a paid invoice for five mosaics.
func (e *env) paidFive(charge string) {
	e.send(paymentFor(charge, stickerbot.MosaicPackProduct, stickerbot.MosaicPackPrice))
}

// unsettledPaid leaves the user a mosaic whose outcome is unknown, taken from a
// purchase if they have nothing cheaper.
func (e *env) unsettledPaid() {
	e.t.Helper()
	e.repo.Fail("CreatePack", errors.New("db down"))
	defer e.repo.Fail("CreatePack", nil)
	_, err := e.svc.MakeMosaic(e.t.Context(), stickerbot.User{ID: userID, TgID: userTg}, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UsePaid)
	require.ErrorIs(e.t, err, stickerbot.ErrMosaicPending)
}

// spent lists what the user's mosaics took, oldest first, those given back too.
func (e *env) spent() []stickerbot.UseSource {
	var out []stickerbot.UseSource
	for _, u := range e.repo.Uses(userID) {
		out = append(out, u.Source)
	}
	return out
}

// events lists the recorded events as «name entry product reason», oldest first.
func (e *env) events() []string {
	var out []string
	for _, ev := range e.repo.Events {
		require.Contains(e.t, []stickerbot.UserID{userID, ""}, ev.User)
		out = append(out, strings.Join(strings.Fields(fmt.Sprint(ev.Name, " ", ev.Props.Entry, " ", ev.Props.Product, " ", ev.Props.Reason)), " "))
	}
	return out
}

// From a mosaic there is nothing left for, through the purchase, back to it.
// Nothing is taken from the purchase until the button that says so is pressed.
func TestBuyMosaics(t *testing.T) {
	e := salesEnv(t, true)
	e.useUpFree()
	e.repo.Events = nil
	limit := e.mosaicOf("ph1")

	e.press(limit.named(t, fiveButton))

	inv := e.api.last(t, "sendInvoice")
	require.Equal(t, "5\u00a0мозаик из эмодзи", inv.form["title"])
	require.Contains(t, inv.form["description"], "предупреждаю об этом до создания мозаики")
	require.LessOrEqual(t, len([]rune(inv.form["description"])), 255, "Telegram's limit")
	require.Equal(t, "pro", inv.form["start_parameter"], "a forwarded copy leads to /pro")
	var prices []models.LabeledPrice
	require.NoError(t, json.Unmarshal([]byte(inv.form["prices"]), &prices))
	require.Equal(t, []models.LabeledPrice{{Label: "5\u00a0мозаик", Amount: 49}}, prices)
	ref, ok := stars.ParseOrderRef(inv.form["payload"])
	require.True(t, ok)
	require.Equal(t, stars.OrderRef{
		Bot: stickerbot.BotName, Product: "mosaic5", Payer: userTg, Expires: e.now.Add(stickerbot.OfferTTL),
	}, ref)
	require.Equal(t, "true", e.preCheckout(inv.form["payload"], 49).form["ok"])

	e.paidFive("ch1")
	thanks := e.api.lastText(t)
	require.Equal(t, "✅ Спасибо! Куплено: 5\u00a0мозаик.\n\n"+
		"Бесплатных мозаик осталось: 0 из 3 за 30\u00a0дней.\nКупленных мозаик осталось: 5."+comeBack, thanks.form["text"])
	require.Equal(t, []string{toMosaic}, thanks.labels(t))

	e.press(thanks.named(t, toMosaic))
	preview := e.api.lastText(t)
	require.Equal(t, "sendPhoto", preview.method)
	require.Greater(t, preview.msg, thanks.msg, "below the thanks, where the user is")
	require.Contains(t, preview.form["text"], "на эту уйдёт одна купленная. Купленных осталось: 5.")
	var gone []int
	for _, c := range e.api.all("deleteMessage") {
		gone = append(gone, c.msg)
	}
	require.Contains(t, gone, limit.msg, "the earlier preview goes away")
	require.Equal(t, []stickerbot.UseSource{"free", "free", "free"}, e.spent(), "looking takes nothing")

	e.press(preview.named(t, makePaid))
	require.Equal(t, []stickerbot.UseSource{"free", "free", "free", "paid"}, e.spent())
	require.Len(t, e.repo.Live(userID), 4)
	require.Contains(t, e.mosaicOf("ph2").form["text"], "Купленных осталось: 4.")
	require.Equal(t, []string{
		"mosaic_offered", "free_limit_hit", "invoice_sent limit mosaic5", "mosaic_offered",
	}, e.events())
}

// Every screen with something to buy, for both states of the switch. While it is
// off no screen mentions mosaics by the piece, but to a user who has some.
func TestMosaicSales_screens(t *testing.T) {
	const (
		oneData, fiveData, proData = "st:buy:mosaic1:", "st:buy:mosaic5:", "st:buy:pro30:"
		pieces                     = "Мозаики можно купить и отдельно"
		terms                      = "Купленные мозаики со временем не сгорают"
	)
	none := func(*env) {}
	tests := []struct {
		name    string
		setup   func(*env)
		show    func(*env)
		off, on []string // data of the buttons that sell
		say     string   // said only while on sale
		always  string   // said in both states
	}{
		{
			name: "/pro", setup: none, show: func(e *env) { e.text("/pro") },
			off: []string{proData + "command"}, on: []string{proData + "command", oneData + "command", fiveData + "command"},
			say: pieces, always: "Бесплатных мозаик осталось: 3 из 3 за 30\u00a0дней.",
		},
		{
			name: "/start pro", setup: none, show: func(e *env) { e.text("/start pro") },
			off: []string{proData + "start"}, on: []string{proData + "start", oneData + "start", fiveData + "start"},
			say: pieces, always: "Most Stickers Pro — 99\u00a0⭐",
		},
		{
			name: "/pro with Pro", setup: func(e *env) { e.paid("ch1") }, show: func(e *env) { e.text("/pro") },
			off: []string{proData + "command"}, on: []string{proData + "command"}, always: "⭐ Pro до 12.01.2027",
		},
		{
			name: "/pro with purchased mosaics", setup: func(e *env) { e.paidFive("ch1") }, show: func(e *env) { e.text("/pro") },
			off: []string{proData + "command"}, on: []string{proData + "command", oneData + "command", fiveData + "command"},
			say: pieces, always: "\nКупленных мозаик осталось: 5.",
		},
		{
			name: "/pro with both", setup: func(e *env) { e.paidFive("ch1"); e.paid("ch2") }, show: func(e *env) { e.text("/pro") },
			off: []string{proData + "command"}, on: []string{proData + "command"},
			always: "Купленных мозаик осталось: 5. Пока действует Pro, они не тратятся.",
		},
		{
			name: "a mosaic with nothing left", setup: (*env).useUpFree, show: func(e *env) { e.mosaicOf("ph1") },
			off: []string{proData + "limit"}, on: []string{oneData + "limit", fiveData + "limit", proData + "limit"},
			say: "Можно купить ещё", always: "Бесплатные мозаики закончились",
		},
		{name: "/terms", setup: none, show: func(e *env) { e.text("/terms") }, say: terms, always: "разовая покупка на 30\u00a0дней"},
		{name: "/terms with purchased mosaics", setup: func(e *env) { e.paidFive("ch1") }, show: func(e *env) { e.text("/terms") }, always: terms},
	}
	for _, tt := range tests {
		for _, sales := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, on sale: %t", tt.name, sales), func(t *testing.T) {
				e := salesEnv(t, sales)
				tt.setup(e)

				tt.show(e)

				shown := e.api.lastText(t)
				var sells []string
				for _, d := range shown.data(t) {
					if strings.HasPrefix(d, "st:buy") {
						sells = append(sells, d)
					}
				}
				want := tt.off
				if sales {
					want = tt.on
				}
				require.Equal(t, want, sells)
				require.Contains(t, shown.form["text"], tt.always)
				if tt.say != "" {
					require.Equal(t, sales, strings.Contains(shown.form["text"], tt.say), shown.form["text"])
				}
			})
		}
	}
}

func TestBuyButton(t *testing.T) {
	const (
		ended = "Этого предложения больше нет — загляни в /pro"
		busy  = "Сейчас не могу принять оплату — попробуй через минуту. Звёзды не списаны"
	)
	down := errors.New("db down")
	tests := []struct {
		name    string
		data    string
		sales   bool
		before  func(*env)
		product string
		event   string
		toast   string
		sent    bool // an invoice Telegram did not take
	}{
		{name: "an old button is Pro", data: "st:buy", product: "pro30", event: "invoice_sent pro30"},
		{name: "an old button while mosaics are sold", data: "st:buy", sales: true, product: "pro30", event: "invoice_sent pro30"},
		{name: "Pro", data: "st:buy:pro30:command", product: "pro30", event: "invoice_sent command pro30"},
		{name: "one mosaic", data: "st:buy:mosaic1:start", sales: true, product: "mosaic1", event: "invoice_sent start mosaic1"},
		{name: "mosaics no longer on sale", data: "st:buy:mosaic5:limit", toast: ended},
		{name: "an unknown product", data: "st:buy:mosaic9:limit", sales: true, toast: ended},
		{name: "an unknown screen", data: "st:buy:mosaic1:else", sales: true, toast: ended},
		{name: "cut short", data: "st:buy:mosaic1", sales: true, toast: ended},
		{name: "an empty product", data: "st:buy::limit", sales: true, toast: ended},
		{name: "nothing after the colon", data: "st:buy:", sales: true, toast: ended},
		{name: "a part too many", data: "st:buy:mosaic1:limit:x", sales: true, toast: ended},
		{name: "glued to the prefix", data: "st:buymosaic1", sales: true, toast: ended},
		{name: "oversized", data: "st:buy:" + strings.Repeat("m", 4096) + ":limit", sales: true, toast: ended},
		{name: "not sent", data: "st:buy:mosaic1:limit", sales: true, sent: true, before: func(e *env) { e.api.script("sendInvoice", serverError()) },
			toast: "Счёт мог не отправиться, звёзды не списаны. Если его нет, попробуй ещё раз чуть позже"},
		// Not knowing if an earlier charge is unresolved, the bot sells nothing and says so.
		{name: "the payments are not read", data: "st:buy:pro30:command", before: func(e *env) { e.repo.Fail("HasOpenPaymentCase", down) }, toast: busy},
		{name: "a missed charge is not looked up", data: "st:buy", before: func(e *env) { e.notRecorded("ch1"); e.repo.Fail("Payments", down) }, toast: busy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := salesEnv(t, tt.sales)
			if tt.before != nil {
				tt.before(e)
			}

			e.press(tt.data)

			require.Equal(t, tt.toast, e.lastToast())
			if tt.product == "" {
				require.Empty(t, e.events())
				require.Equal(t, tt.sent, len(e.api.all("sendInvoice")) == 1)
				return
			}
			ref, ok := stars.ParseOrderRef(e.api.last(t, "sendInvoice").form["payload"])
			require.True(t, ok)
			require.Equal(t, tt.product, ref.Product)
			require.Equal(t, []string{tt.event}, e.events())
		})
	}
}

// What the payer of mosaics hears. The charge settles on its terms whatever is on
// sale now.
func TestMosaicsPaid(t *testing.T) {
	const (
		bought = "✅ Спасибо! Куплено: 5\u00a0мозаик."
		again  = "Этот платёж уже учтён."
		free   = "\n\nБесплатных мозаик осталось: 3 из 3 за 30\u00a0дней."
		five   = "\nКупленных мозаик осталось: 5."
	)
	tests := []struct {
		name   string
		before func(*env)
		want   string
		back   bool // with the button to the mosaic
		left   int
	}{
		{name: "no picture", want: bought + free + five + sendPicture, left: 5},
		{name: "a picture without its mosaic", before: func(e *env) { e.photo("ph1", "") }, want: bought + free + five + sendPicture, left: 5},
		{name: "a mosaic on the screen", before: func(e *env) { e.mosaicOf("ph1") }, want: bought + free + five + comeBack, back: true, left: 5},
		{
			name:   "back at the emoji from the mosaic",
			before: func(e *env) { e.press(e.mosaicOf("ph1").named(e.t, backIt)) }, want: bought + free + five + comeBack, back: true, left: 5,
		},
		{
			name:   "the picture is gone after a restart",
			before: func(e *env) { e.mosaicOf("ph1"); e.resetDialogs() }, want: bought + free + five + sendPicture, left: 5,
		},
		{name: "delivered twice", before: func(e *env) { e.paidFive("ch1") }, want: again + free + five + sendPicture, left: 5},
		{
			name:   "delivered again after the user's data was deleted",
			before: func(e *env) { e.paidFive("ch1"); require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID)) }, want: again,
		},
		{
			name: "with Pro", before: func(e *env) { e.paid("ch0") },
			want: bought + "\n\nКупленных мозаик осталось: 5. Пока действует Pro, они не тратятся." + sendPicture, left: 5,
		},
		{
			name: "while a mosaic is unsettled", before: func(e *env) { e.abandon(userID, userTg) },
			want: bought + "\n\nБесплатных мозаик осталось: 2 из 3 за 30\u00a0дней." + five +
				"\nЕщё проверяю, создались ли мозаики: 1. За несозданную ничего не спишется." + sendPicture, left: 5,
		},
		{name: "the balance is not read", before: func(e *env) { e.repo.Fail("Allowance", errors.New("db down")) }, want: bought + sendPicture, left: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t) // not on sale
			if tt.before != nil {
				tt.before(e)
			}

			e.paidFive("ch1")

			reply := e.api.lastText(t)
			require.Equal(t, tt.want, reply.form["text"])
			require.Equal(t, tt.back, len(reply.labels(t)) == 1)
			e.repo.Fail("Allowance", nil)
			plan, err := e.svc.Status(t.Context(), stickerbot.User{ID: userID, TgID: userTg})
			require.NoError(t, err)
			require.Equal(t, tt.left, plan.PaidLeft)
			require.Empty(t, e.api.all("editMessageMedia"), "no screen is touched")
		})
	}
}

// A charge is recorded once and the payer hears of it, though the first write lost
// its answer or the time to handle the charge ran out while it was being written.
func TestPaymentRecordedOnTheSecondTry(t *testing.T) {
	const five = "\n\nБесплатных мозаик осталось: 3 из 3 за 30\u00a0дней.\nКупленных мозаик осталось: 5." + sendPicture
	products := []struct {
		name        string
		product     string
		price       int
		live, found string // what the payer hears of the charge from its update and from reconciliation
		want        stickerbot.ProStatus
	}{
		{
			"Pro", stickerbot.ProProduct, stickerbot.ProPrice,
			"⭐ Спасибо! Pro активен до 12.01.2027." + sendPicture, "⭐ Нашёл твою оплату — Pro активен до 12.01.2027.",
			stickerbot.ProStatus{Until: starstest.Now().Add(stickerbot.ProPeriod), FreeLeft: -1},
		},
		{
			"mosaics", stickerbot.MosaicPackProduct, stickerbot.MosaicPackPrice,
			"✅ Спасибо! Куплено: 5\u00a0мозаик." + five, "✅ Нашёл твою оплату. Куплено: 5\u00a0мозаик." + five,
			stickerbot.ProStatus{FreeLeft: stickerbot.FreeMosaics, PaidLeft: stickerbot.MosaicPackUnits},
		},
	}
	lost := func(e *env, _ context.CancelFunc, handle func()) {
		e.repo.Lose("AddPayment", errors.New("connection reset"))
		handle()
	}
	expired := func(e *env, expire context.CancelFunc, handle func()) {
		gate := e.repo.Block("AddPayment")
		defer gate.Release()
		returned := make(chan error, 1)
		go func() {
			handle()
			returned <- nil
		}()
		gate.RequireEntered(e.t)
		expire()
		gate.RequireEntered(e.t) // the second try, under its own budget
		gate.Release()
		require.NoError(e.t, awaitReturn(e.t, returned))
	}
	for _, p := range products {
		for name, fault := range map[string]func(*env, context.CancelFunc, func()){"answer lost": lost, "time ran out": expired} {
			t.Run(p.name+", "+name+": the update", func(t *testing.T) {
				e := defaultEnv(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				fault(e, cancel, func() { e.sendCtx(ctx, paymentFor("ch1", p.product, p.price)) })

				require.Equal(t, p.live, e.api.lastText(t).form["text"])
				require.Len(t, e.api.all("sendMessage"), 1)
				e.requirePlan(p.want)
			})
			t.Run(p.name+", "+name+": reconciliation", func(t *testing.T) {
				e := defaultEnv(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ledger := ledgerAPI(t, map[int][]ledgerRow{0: {row(starstest.LedgerPayment(
					"ch1", stickerbot.InvoicePayload(p.product, userTg, starstest.Now()), userTg, p.price))}})
				deps := ledgerDeps(ledger, e.repo, ledgerUsers{userTg: string(userID)})
				var pass telegram.Pass

				fault(e, cancel, func() {
					pass, _ = ledger.Reconcile(ctx, deps, 0) // an expired pass still fails, after the charge
				})

				require.Equal(t, 1, pass.Restored)
				require.Zero(t, pass.Failed)
				require.Equal(t, map[int64]string{userTg: p.found}, ledger.delivered(t))
				e.requirePlan(p.want)
			})
		}
	}
}

// requirePlan checks what the user has: Pro, free mosaics and purchased ones.
func (e *env) requirePlan(want stickerbot.ProStatus) {
	e.t.Helper()
	plan, err := e.svc.Status(e.t.Context(), stickerbot.User{ID: userID, TgID: userTg})
	require.NoError(e.t, err)
	require.Equal(e.t, want, plan)
}

// The live update and reconciliation may find a charge in either order: it gives
// its mosaics once, and the payer is never told they got more.
func TestMosaicsPaidAndReconciled(t *testing.T) {
	const has = "\n\nБесплатных мозаик осталось: 3 из 3 за 30\u00a0дней.\nКупленных мозаик осталось: 5."
	charge := row(starstest.LedgerPayment(
		"ch1", stickerbot.InvoicePayload(stickerbot.MosaicPackProduct, userTg, starstest.Now()), userTg, stickerbot.MosaicPackPrice))
	tests := []struct {
		name            string
		reconcileFirst  bool
		restored        int
		updateSays      string
		reconcileNotice string // "" for none
	}{
		{name: "the update first", updateSays: "✅ Спасибо! Куплено: 5\u00a0мозаик." + has + sendPicture},
		{
			name: "reconciliation first", reconcileFirst: true, restored: 1,
			updateSays:      "Этот платёж уже учтён." + has + sendPicture,
			reconcileNotice: "✅ Нашёл твою оплату. Куплено: 5\u00a0мозаик." + has + sendPicture,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			ledger := ledgerAPI(t, map[int][]ledgerRow{0: {charge}})
			deps := ledgerDeps(ledger, e.repo, ledgerUsers{userTg: string(userID)})
			var pass telegram.Pass
			reconcile := func() {
				var err error
				pass, err = ledger.Reconcile(t.Context(), deps, 0)
				require.NoError(t, err)
			}

			if tt.reconcileFirst {
				reconcile()
				e.paidFive("ch1")
			} else {
				e.paidFive("ch1")
				reconcile()
			}

			require.Equal(t, tt.restored, pass.Restored)
			require.Equal(t, tt.updateSays, e.api.lastText(t).form["text"])
			require.Equal(t, tt.reconcileNotice, ledger.delivered(t)[userTg])
			plan, err := e.svc.Status(t.Context(), stickerbot.User{ID: userID, TgID: userTg})
			require.NoError(t, err)
			require.Equal(t, stickerbot.MosaicPackUnits, plan.PaidLeft)
		})
	}
}

// The way back from a purchase is offered only to the picture the user sent last,
// and only while its draft is alive.
func TestPurchaseWayBack(t *testing.T) {
	tests := []struct {
		name   string
		since  func(*env) // after the limit screen, before the payment
		labels []string
	}{
		{name: "the same picture", since: func(*env) {}, labels: []string{toMosaic}},
		{name: "another picture since", since: func(e *env) { e.photo("ph2", "") }},
		// An album has its own buttons and leaves the picture's draft alive.
		{name: "an album since", since: func(e *env) { e.album("g", 1, 2) }, labels: []string{toMosaic}},
		{name: "the choice was closed by /newpack", since: func(e *env) { e.text("/newpack") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := salesEnv(t, true)
			e.useUpFree()
			e.mosaicOf("ph1")
			tt.since(e)

			e.paidFive("ch1")

			thanks := e.api.lastText(t)
			if tt.labels == nil {
				require.True(t, strings.HasSuffix(thanks.form["text"], sendPicture), thanks.form["text"])
				require.NotContains(t, thanks.form, "reply_markup")
				return
			}
			require.Equal(t, tt.labels, thanks.labels(t))
		})
	}
}

// The button back to the mosaic moves the preview below each time and never
// makes anything; once another picture came it does nothing.
func TestPurchaseWayBack_pressedAgain(t *testing.T) {
	e := salesEnv(t, true)
	e.useUpFree()
	e.mosaicOf("ph1")
	e.paidFive("ch1")
	back := e.api.lastText(t).named(t, toMosaic)
	e.repo.Events = nil
	spent := e.spent()

	e.press(back)
	first := e.api.lastText(t)
	e.press(back)
	second := e.api.lastText(t)

	require.Equal(t, "sendPhoto", second.method)
	require.Greater(t, second.msg, first.msg)
	var gone []int
	for _, c := range e.api.all("deleteMessage") {
		gone = append(gone, c.msg)
	}
	require.Contains(t, gone, first.msg, "one preview stays")
	require.Equal(t, spent, e.spent())
	require.Empty(t, e.events(), "the picture's story is told already")

	e.photo("ph2", "")
	photos := len(e.api.all("sendPhoto"))
	e.press(back)
	require.NotEmpty(t, e.lastToast())
	require.Len(t, e.api.all("sendPhoto"), photos)
}

// Events describe the way to a purchase and never change it.
func TestEvents(t *testing.T) {
	walk := func(e *env) {
		e.useUpFree()
		e.repo.Events = nil
		first := e.mosaicOf("ph1")
		e.press(first.named(e.t, "8×6 · 48"))
		e.press(e.api.lastText(e.t).named(e.t, backIt))
		e.press(first.button(e.t, "st:g:"))
		e.press(e.api.lastText(e.t).named(e.t, fiveButton))
		e.preCheckout(e.api.last(e.t, "sendInvoice").form["payload"], 1)
		e.repo.Fail("Ready", errors.New("db down"))
		e.preCheckout(e.api.last(e.t, "sendInvoice").form["payload"], 49)
		e.repo.Fail("Ready", nil)
		e.text("/pro")
		e.press(e.api.lastText(e.t).button(e.t, "st:buy:pro30"))
		e.paidFive("ch1")
		e.press(e.api.lastText(e.t).named(e.t, toMosaic))
		e.send(refunded("ch1"))
		e.press(first.button(e.t, "st:g:"))
		require.NotEmpty(e.t, e.api.lastText(e.t).named(e.t, fiveButton), "nothing left again")
	}
	shown := func(e *env) []string { // with the ids that differ from run to run cut out
		e.api.mu.Lock()
		defer e.api.mu.Unlock()
		var out []string
		for _, c := range e.api.calls {
			out = append(out, fmt.Sprint(c.method, c.msg, c.form["text"], c.form["error_message"]))
		}
		return out
	}
	e, failing := salesEnv(t, true), salesEnv(t, true)
	failing.repo.Fail("RecordEvent", errors.New("db down"))

	walk(e)
	walk(failing)

	require.Equal(t, []string{
		"mosaic_offered", "free_limit_hit", // once a picture, whatever grids are looked at and whatever is bought meanwhile
		"invoice_sent limit mosaic5", "checkout_rejected stale_offer", "checkout_rejected unavailable", "invoice_sent command pro30",
	}, e.events())
	require.Empty(t, failing.events())
	require.Equal(t, shown(e), shown(failing))
}
