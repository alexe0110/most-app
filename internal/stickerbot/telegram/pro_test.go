package telegram_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/stars"
	"github.com/alexe0110/most-app/internal/platform/stars/starstest"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func preCheckout(payload string, amount int) *models.Update {
	return &models.Update{PreCheckoutQuery: &models.PreCheckoutQuery{
		ID: "pcq", From: &models.User{ID: userTg}, Currency: "XTR", TotalAmount: amount, InvoicePayload: payload,
	}}
}

func (e *env) preCheckout(payload string, amount int) call {
	e.send(preCheckout(payload, amount))
	return e.api.last(e.t, "answerPreCheckoutQuery")
}

// sendPicture ends the thanks to a payer with no mosaic to go back to.
const sendPicture = "\n\nПришли картинку — сделаю мозаику."

func payment(charge string) *models.Update {
	return paymentFor(charge, stickerbot.ProProduct, stickerbot.ProPrice)
}

// paymentFor is a paid invoice for a product at its price.
func paymentFor(charge, product string, price int) *models.Update {
	sp := starstest.Payment(charge, stickerbot.InvoicePayload(product, userTg, starstest.Now()), price)
	return &models.Update{Message: &models.Message{
		ID: 1, From: &models.User{ID: userTg}, Chat: private(), SuccessfulPayment: &sp,
	}}
}

func (e *env) paid(charge string) { e.send(payment(charge)) }

func TestBuyPro(t *testing.T) {
	e := defaultEnv(t)
	e.text("/pro")
	offer := e.api.last(t, "sendMessage")
	require.Contains(t, offer.form["text"], "99\u00a0⭐ на 30\u00a0дней")
	e.press(offer.button(t, "st:buy"))

	inv := e.api.last(t, "sendInvoice")
	require.Equal(t, "XTR", inv.form["currency"])
	ref, ok := stars.ParseOrderRef(inv.form["payload"])
	require.True(t, ok, "the invoice carries an order reference")
	require.Equal(t, stars.OrderRef{
		Bot: stickerbot.BotName, Product: stickerbot.ProProduct, Payer: userTg, Expires: e.now.Add(stickerbot.OfferTTL),
	}, ref, "the invoice is bound to the buyer and goes stale a day after it was issued")
	require.Equal(t, "pro", inv.form["start_parameter"], "a forwarded copy leads to the bot, not to paying")
	require.Empty(t, inv.form["provider_token"])
	var prices []models.LabeledPrice
	require.NoError(t, json.Unmarshal([]byte(inv.form["prices"]), &prices))
	require.Equal(t, []models.LabeledPrice{{Label: "Pro на 30\u00a0дней", Amount: 99}}, prices)

	require.Equal(t, "true", e.preCheckout(inv.form["payload"], 99).form["ok"])

	e.paid("ch1")
	until := e.now.Add(stickerbot.ProPeriod)
	paid := "⭐ Спасибо! Pro активен до " + until.Format("02.01.2006") + "." + sendPicture
	require.Equal(t, paid, e.api.lastText(t).form["text"])
	e.paid("ch1") // Telegram may repeat an update
	require.Equal(t, until, e.repo.SettingsByUser[userID].ProUntil)
	require.Equal(t, paid, e.api.lastText(t).form["text"], "the repeat shows the same date")

	e.text("/pro")
	on := e.api.last(t, "sendMessage")
	require.Contains(t, on.form["text"], "Pro до "+until.Format("02.01.2006"))
	require.Contains(t, on.markup(t).InlineKeyboard[0][0].Text, "Продлить")

	e.mosaic("ph1")
	require.False(t, strings.Contains(e.repo.Live(userID)[0].Title, "@"), "Pro titles have no bot name")
}

func TestPreCheckoutRefuses(t *testing.T) {
	const (
		stale = "Это предложение устарело. Открой /pro ещё раз."
		busy  = "Сейчас не могу принять оплату — попробуй через минуту. Звёзды не списаны."
	)
	now := starstest.Now()
	bound := stickerbot.InvoicePayload(stickerbot.ProProduct, userTg, now)
	otherBot, _ := starstest.TwoBots("tools", stickerbot.BotName, stickerbot.ProProduct, userTg, now.Add(time.Hour))
	tests := []struct {
		name    string
		payload string
		amount  int
		fails   string // the database call that fails
		hangs   bool   // it waits at a gate before it fails
		want    string
	}{
		{"legacy unbound invoice", stickerbot.ProProduct, stickerbot.ProPrice, "", false, stale},
		{"legacy bound invoice", "pro30:100", stickerbot.ProPrice, "", false, stale},
		{"another payer's invoice", stickerbot.InvoicePayload(stickerbot.ProProduct, userTg+1, now), stickerbot.ProPrice, "", false, stale},
		{"expired offer", starstest.StaleRef(stickerbot.BotName, stickerbot.ProProduct, userTg, now), stickerbot.ProPrice, "", false, stale},
		{"another bot's offer", otherBot, stickerbot.ProPrice, "", false, stale},
		{"old product", starstest.Ref(stickerbot.BotName, starstest.RetiredProduct, userTg, now.Add(time.Hour)), stickerbot.ProPrice, "", false, stale},
		{"unknown payload", "old", stickerbot.ProPrice, "", false, stale},
		{"price changed", bound, 1, "", false, stale},
		{"mosaics that left the sale after the invoice", stickerbot.InvoicePayload(stickerbot.MosaicProduct, userTg, now), stickerbot.MosaicPrice, "", false, stale},
		{"database down", bound, stickerbot.ProPrice, "Ready", false, busy},
		{"database hangs: the wait is bounded", bound, stickerbot.ProPrice, "Ready", true, busy},
		{"earlier charges are not read", bound, stickerbot.ProPrice, "HasOpenPaymentCase", false, busy},
		{"earlier charges hang: the wait is bounded", bound, stickerbot.ProPrice, "HasOpenPaymentCase", true, busy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			if tt.fails != "" {
				e.repo.Fail(tt.fails, errors.New("db down"))
			}
			var gate *stickerbottest.Gate
			if tt.hangs {
				gate = e.repo.Block(tt.fails)
			}
			done := make(chan error, 1)
			go func() {
				e.send(preCheckout(tt.payload, tt.amount))
				done <- nil
			}()
			if gate != nil {
				deadline := gate.RequireEntered(t)
				require.False(t, deadline.IsZero(), "the database check has a deadline")
				require.LessOrEqual(t, time.Until(deadline), telegram.CheckoutTimeout)
				gate.Release() // instead of waiting the deadline out
			}
			require.NoError(t, stickerbottest.RequireReturn(t, done))

			answer := e.api.last(t, "answerPreCheckoutQuery")
			require.Equal(t, "false", answer.form["ok"])
			require.Equal(t, tt.want, answer.form["error_message"])
			why := "checkout_rejected stale_offer"
			if tt.want == busy {
				why = "checkout_rejected unavailable"
			}
			require.Equal(t, []string{why}, e.events())
		})
	}
}

func TestStartDeepLink(t *testing.T) {
	tests := []struct {
		name, text, want string
	}{
		{"plain start", "/start", "Привет! Я Most Stickers"},
		{"from a forwarded invoice", "/start pro", "Most Stickers Pro — 99\u00a0⭐ на 30\u00a0дней"},
		{"another parameter", "/start ads", "Привет! Я Most Stickers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			e.text(tt.text)
			require.True(t, strings.HasPrefix(e.api.lastText(t).form["text"], tt.want), e.api.lastText(t).form["text"])
		})
	}
}

func TestPaymentReplies(t *testing.T) {
	tests := []struct {
		name string
		// before runs ahead of the delivery of ch1, if set.
		before  func(e *env)
		payment func(m *models.Message)
		want    string
		pro     bool
	}{
		{
			name:    "legacy unbound invoice",
			payment: func(m *models.Message) { m.SuccessfulPayment.InvoicePayload = stickerbot.ProProduct },
			want:    "⭐ Спасибо! Pro активен до 12.01.2027." + sendPicture, pro: true,
		},
		{
			name:    "legacy bound invoice",
			payment: func(m *models.Message) { m.SuccessfulPayment.InvoicePayload = "pro30:100" },
			want:    "⭐ Спасибо! Pro активен до 12.01.2027." + sendPicture, pro: true,
		},
		{
			name: "offer expired before the charge: the Stars are taken",
			payment: func(m *models.Message) {
				m.SuccessfulPayment.InvoicePayload = starstest.StaleRef(stickerbot.BotName, stickerbot.ProProduct, userTg, starstest.Now())
			},
			want: "⭐ Спасибо! Pro активен до 12.01.2027." + sendPicture, pro: true,
		},
		{
			name: "another bot's reference waits for support",
			payment: func(m *models.Message) {
				_, m.SuccessfulPayment.InvoicePayload = starstest.TwoBots(stickerbot.BotName, "tools", stickerbot.ProProduct, userTg, starstest.Now())
			},
			want: "Оплату получил, но выдать покупку сам не могу. Напиши в /paysupport — разберусь или верну звёзды.",
		},
		{
			name:    "charge off the offer waits for support",
			payment: func(m *models.Message) { m.SuccessfulPayment.TotalAmount = 149 },
			want:    "Оплату получил, но выдать покупку сам не могу. Напиши в /paysupport — разберусь или верну звёзды.",
		},
		{
			name: "delivered again after the user's data was deleted",
			before: func(e *env) {
				e.paid("ch1")
				require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID))
			},
			want: "Этот платёж уже учтён.",
		},
		{
			name: "delivered again after its Pro ended: no past date",
			before: func(e *env) {
				e.paid("ch1")
				e.now = e.now.Add(stickerbot.ProPeriod + time.Hour)
			},
			want: "Этот платёж уже учтён.", pro: true, // the lapsed end stays stored
		},
		{
			name:   "paid while writing to support: still a payment, not a request",
			before: func(e *env) { e.text("/feedback") },
			want:   "⭐ Спасибо! Pro активен до 12.01.2027." + sendPicture, pro: true,
		},
		{
			name:   "paid while picking a payment for support",
			before: func(e *env) { e.paid("ch0"); e.text("/paysupport") },
			want:   "⭐ Спасибо! Pro активен до 11.02.2027." + sendPicture, pro: true,
		},
		{
			name:    "paid in a group: the payer is answered privately",
			payment: func(m *models.Message) { m.Chat = models.Chat{ID: -500, Type: models.ChatTypeGroup} },
			want:    "⭐ Спасибо! Pro активен до 12.01.2027." + sendPicture, pro: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			if tt.before != nil {
				tt.before(e)
			}
			upd := payment("ch1")
			if tt.payment != nil {
				tt.payment(upd.Message)
			}

			e.send(upd)

			require.Equal(t, tt.want, e.api.lastText(t).form["text"])
			require.Equal(t, tt.pro, !e.repo.SettingsByUser[userID].ProUntil.IsZero())
			requireOnlyPrivate(t, e)
		})
	}
}

// requireOnlyPrivate checks that every message went to a private chat: their
// ids are positive, those of groups negative.
func requireOnlyPrivate(t *testing.T, e *env) {
	t.Helper()
	for _, c := range e.api.all("sendMessage") {
		id, err := strconv.ParseInt(c.form["chat_id"], 10, 64)
		require.NoError(t, err)
		require.Positive(t, id, "nothing is sent into a group")
	}
}

func refunded(charge string) *models.Update {
	return &models.Update{Message: &models.Message{ID: 2, From: &models.User{ID: userTg}, Chat: private(),
		RefundedPayment: &models.RefundedPayment{
			Currency: stars.Currency, TotalAmount: stickerbot.ProPrice,
			InvoicePayload: stickerbot.InvoicePayload(stickerbot.ProProduct, userTg, starstest.Now()), TelegramPaymentChargeID: charge,
		}}}
}

// Telegram reports a refund made anywhere; the bot applies it once, by charge
// id, and tells the payer their plan.
func TestRefundedPayment(t *testing.T) {
	const (
		withPro = "Звёзды за Pro вернулись. Pro активен до 12.01.2027."
		noPro   = "Звёзды за Pro вернулись, Pro выключен."
	)
	tests := []struct {
		name string
		// before runs ahead of the refund notice for ch1, if set.
		before func(e *env)
		dbDown bool   // recording the refund fails
		want   string // the notice; "" for none
		days   int    // the payer's Pro left, in days
		stars  int    // Stars API refund calls
		// after runs once the notice is checked, if set.
		after func(t *testing.T, e *env)
	}{
		{name: "running grant: the next one moves back", before: func(e *env) { e.paid("ch1"); e.paid("ch2") }, want: withPro, days: 30},
		{name: "only grant: Pro over", before: func(e *env) { e.paid("ch1") }, want: noPro},
		{
			name:   "while writing to support: still a refund, not a request",
			before: func(e *env) { e.paid("ch1"); e.paid("ch2"); e.text("/feedback") },
			want:   withPro, days: 30,
		},
		{
			name:   "after the admin's /refund: applied once",
			before: func(e *env) { e.paid("ch1"); e.paid("ch2"); e.textFrom(adminTg, "/refund ch1") },
			want:   withPro, days: 30, stars: 1,
		},
		{
			name:   "reported twice: applied once",
			before: func(e *env) { e.paid("ch1"); e.paid("ch2"); e.send(refunded("ch1")) },
			want:   withPro, days: 30,
		},
		{name: "charge never recorded: a marker blocks the late payment", want: "Звёзды вернулись.", after: func(t *testing.T, e *env) {
			e.paid("ch1")
			require.Equal(t, "Этот платёж уже возвращён.", e.api.lastText(t).form["text"])
			require.True(t, e.repo.SettingsByUser[userID].ProUntil.IsZero(), "no Pro")
		}},
		{
			name: "a case that gave nothing: only the Stars",
			before: func(e *env) {
				e.paid("ch2")
				upd := payment("ch1")
				upd.Message.SuccessfulPayment.TotalAmount = 149
				e.send(upd)
			},
			want: "Звёзды вернулись.", days: 30,
		},
		{name: "database fails: nothing sent", before: func(e *env) { e.paid("ch1") }, dbDown: true, days: 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			if tt.before != nil {
				tt.before(e)
			}
			if tt.dbDown {
				e.repo.Fail("RefundPayment", errors.New("db down"))
			}
			sent := len(e.api.all("sendMessage"))

			e.send(refunded("ch1"))

			if tt.want == "" {
				require.Len(t, e.api.all("sendMessage"), sent, "nothing is sent")
			} else {
				require.Equal(t, tt.want, e.api.lastText(t).form["text"])
			}
			days := 0
			if until := e.repo.SettingsByUser[userID].ProUntil; until.After(e.now) {
				days = int(until.Sub(e.now) / (24 * time.Hour))
			}
			require.Equal(t, tt.days, days, "days of Pro left")
			require.Equal(t, tt.stars, e.pay.Count("Refund"), "Stars API refund calls")
			requireOnlyPrivate(t, e)
			if tt.after != nil {
				tt.after(t, e)
			}
		})
	}
}

func TestPaymentNotRecordedUntilRedelivered(t *testing.T) {
	tests := []struct {
		name string
		// deliver delivers ch1 so that it is not recorded, then repairs the bot.
		deliver func(e *env)
	}{
		{"no account", func(e *env) {
			// The user store failed: the middleware passes the payment on with no id.
			e.b.ProcessUpdate(e.t.Context(), payment("ch1"))
		}},
		{"write fails", func(e *env) {
			e.repo.Fail("AddPayment", errors.New("db down"))
			e.paid("ch1")
			e.repo.Fail("AddPayment", nil)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			tt.deliver(e)
			require.Contains(t, e.api.lastText(t).form["text"], "Второй раз не плати")
			require.True(t, e.repo.SettingsByUser[userID].ProUntil.IsZero())

			e.paid("ch1") // Telegram delivers the update again
			until := e.now.Add(stickerbot.ProPeriod)
			require.Equal(t, "⭐ Спасибо! Pro активен до "+until.Format("02.01.2006")+"."+sendPicture, e.api.lastText(t).form["text"])
			require.Equal(t, until, e.repo.SettingsByUser[userID].ProUntil)
		})
	}
}

// Payment help goes through the bot's own support flow, never to a person.
func TestPaySupportAndTerms(t *testing.T) {
	tests := []struct {
		cmd  string
		want string
	}{
		{"/terms", "/paysupport"},
		{"/paysupport", "Опиши, что случилось с оплатой"},
	}
	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			e := defaultEnv(t)

			e.text(tt.cmd)

			text := e.api.lastText(t).form["text"]
			require.Contains(t, text, tt.want)
			require.NotContains(t, text, "@", "no personal handle")
		})
	}
}

func TestRefund(t *testing.T) {
	e := defaultEnv(t)
	e.paid("ch1")

	e.text("/refund ch1")
	require.Contains(t, e.api.lastText(t).form["text"], "Что я умею", "not the admin: no such command")
	require.Empty(t, e.pay.Refunded)

	e.textFrom(adminTg, "/refund")
	require.Contains(t, e.api.lastText(t).form["text"], "Формат")
	e.textFrom(adminTg, "/refund nope")
	require.Contains(t, e.api.lastText(t).form["text"], "не найден")
	e.textFrom(adminTg, "/refund ch1")
	require.Contains(t, e.api.lastText(t).form["text"], "Вернул звёзды")
	require.Equal(t, []string{"ch1"}, e.pay.Refunded)
	require.True(t, e.repo.SettingsByUser[userID].ProUntil.Before(e.now.Add(time.Second)), "Pro taken back")
	e.textFrom(adminTg, "/refund ch1")
	require.Contains(t, e.api.lastText(t).form["text"], "уже возвращён")

	e.textFrom(adminTg, "/refund lost x")
	require.Contains(t, e.api.lastText(t).form["text"], "Формат")
	e.textFrom(adminTg, "/refund lost 555")
	require.Contains(t, e.api.lastText(t).form["text"], "Платёж не привязан к аккаунту")
	require.Equal(t, []string{"ch1", "lost"}, e.pay.Refunded)
	e.paid("lost")
	require.Contains(t, e.api.lastText(t).form["text"], "платёж уже возвращён")
	require.False(t, e.repo.SettingsByUser[userID].ProUntil.After(e.now))
}

func TestRefundReplies(t *testing.T) {
	tests := []struct {
		name string
		// before pays and arranges; then the admin refunds ch1.
		before func(e *env)
		want   string
	}{
		{"Pro left: its end", func(e *env) { e.paid("ch1"); e.paid("ch2") }, "Вернул звёзды за Pro. У плательщика Pro до 12.01.2027."},
		{"Pro over", func(e *env) { e.paid("ch1") }, "Вернул звёзды за Pro. Сейчас Pro у плательщика нет."},
		{"charge unlinked by a data deletion", func(e *env) {
			e.paid("ch1")
			require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID))
		}, "Вернул звёзды. Платёж не привязан к аккаунту, так что больше ничего не поменялось."},
		{"a case that gave nothing", func(e *env) {
			upd := payment("ch1")
			upd.Message.SuccessfulPayment.TotalAmount = 149
			e.send(upd)
		}, "Вернул звёзды. По этому платежу ничего не выдавалось, так что больше ничего не поменялось."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			tt.before(e)

			e.textFrom(adminTg, "/refund ch1")

			require.Equal(t, tt.want, e.api.lastText(t).form["text"])
			require.Equal(t, []string{"ch1"}, e.pay.Refunded)
		})
	}
}

func TestRefundRecordFailsAfterStarsReturned(t *testing.T) {
	e := defaultEnv(t)
	e.paid("ch1")
	until := e.repo.SettingsByUser[userID].ProUntil
	e.repo.Fail("RefundPayment", errors.New("db down"))

	e.textFrom(adminTg, "/refund ch1")

	// The Stars are back, the database missed it: the admin sees a failure
	// and repeats the command, which catches the database up.
	require.Contains(t, e.api.lastText(t).form["text"], "Что-то пошло не так")
	require.Equal(t, []string{"ch1"}, e.pay.Refunded)
	require.Equal(t, until, e.repo.SettingsByUser[userID].ProUntil, "Pro is still on")

	e.repo.Fail("RefundPayment", nil)
	e.textFrom(adminTg, "/refund ch1")
	require.Equal(t, "Вернул звёзды за Pro. Сейчас Pro у плательщика нет.", e.api.lastText(t).form["text"])
	require.False(t, e.repo.SettingsByUser[userID].ProUntil.After(e.now), "Pro taken back")
	require.Equal(t, 2, e.pay.Count("Refund"))
	require.Equal(t, []string{"ch1"}, e.pay.Refunded, "the Stars are returned once")
}
