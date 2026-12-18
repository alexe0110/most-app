package telegram_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

func (e *env) preCheckout(payload, currency string, amount int) call {
	e.send(&models.Update{PreCheckoutQuery: &models.PreCheckoutQuery{
		ID: "pcq", From: &models.User{ID: userTg}, Currency: currency, TotalAmount: amount, InvoicePayload: payload,
	}})
	return e.api.last(e.t, "answerPreCheckoutQuery")
}

func payment(charge string) *models.Update {
	return &models.Update{Message: &models.Message{ID: 1, From: &models.User{ID: userTg}, Chat: private(),
		SuccessfulPayment: &models.SuccessfulPayment{
			Currency: stickerbot.StarsCurrency, TotalAmount: stickerbot.ProPrice,
			InvoicePayload: stickerbot.InvoicePayload(userTg), TelegramPaymentChargeID: charge,
		}}}
}

func (e *env) paid(charge string) { e.send(payment(charge)) }

func TestBuyPro(t *testing.T) {
	e := defaultEnv(t)
	e.text("/pro")
	offer := e.api.last(t, "sendMessage")
	require.Contains(t, offer.form["text"], "99 ⭐ на 30 дней")
	e.press(offer.button(t, "st:buy"))

	inv := e.api.last(t, "sendInvoice")
	require.Equal(t, "XTR", inv.form["currency"])
	require.Equal(t, stickerbot.InvoicePayload(userTg), inv.form["payload"], "the invoice is bound to the buyer")
	require.Empty(t, inv.form["provider_token"])
	var prices []models.LabeledPrice
	require.NoError(t, json.Unmarshal([]byte(inv.form["prices"]), &prices))
	require.Equal(t, []models.LabeledPrice{{Label: "Pro на 30 дней", Amount: 99}}, prices)

	require.Equal(t, "true", e.preCheckout(inv.form["payload"], "XTR", 99).form["ok"])

	e.paid("ch1")
	until := e.now.Add(stickerbot.ProPeriod)
	paid := "⭐ Спасибо! Pro активен до " + until.Format("02.01.2006") + "."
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

func TestPreCheckoutRefusesStaleInvoice(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		amount  int
	}{
		{"legacy unbound invoice", stickerbot.ProProduct, stickerbot.ProPrice},
		{"another payer's invoice", stickerbot.InvoicePayload(userTg + 1), stickerbot.ProPrice},
		{"unknown payload", "old", stickerbot.ProPrice},
		{"price changed", stickerbot.InvoicePayload(userTg), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			answer := e.preCheckout(tt.payload, "XTR", tt.amount)
			require.Equal(t, "false", answer.form["ok"])
			require.Equal(t, "Это предложение устарело. Открой /pro ещё раз.", answer.form["error_message"])
		})
	}
}

func TestPaymentReplies(t *testing.T) {
	tests := []struct {
		name string
		// before runs ahead of the delivery of ch1, if set.
		before  func(e *env)
		payment func(sp *models.SuccessfulPayment)
		want    string
		pro     bool
	}{
		{
			name:    "legacy unbound invoice",
			payment: func(sp *models.SuccessfulPayment) { sp.InvoicePayload = stickerbot.ProProduct },
			want:    "⭐ Спасибо! Pro активен до 12.01.2027.", pro: true,
		},
		{
			name:    "charge off the offer waits for support",
			payment: func(sp *models.SuccessfulPayment) { sp.TotalAmount = 149 },
			want:    "Оплату получил, но включить Pro сам не могу. Напиши в /paysupport — разберусь или верну звёзды.",
		},
		{
			name: "delivered again after the user's data was deleted",
			before: func(e *env) {
				e.paid("ch1")
				require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID))
			},
			want: "Этот платёж уже учтён.",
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
				tt.payment(upd.Message.SuccessfulPayment)
			}

			e.send(upd)

			require.Equal(t, tt.want, e.api.lastText(t).form["text"])
			require.Equal(t, tt.pro, !e.repo.SettingsByUser[userID].ProUntil.IsZero())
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
			require.Contains(t, e.api.lastText(t).form["text"], "Оплата прошла, но я не смог её записать")
			require.True(t, e.repo.SettingsByUser[userID].ProUntil.IsZero())

			e.paid("ch1") // Telegram delivers the update again
			until := e.now.Add(stickerbot.ProPeriod)
			require.Equal(t, "⭐ Спасибо! Pro активен до "+until.Format("02.01.2006")+".", e.api.lastText(t).form["text"])
			require.Equal(t, until, e.repo.SettingsByUser[userID].ProUntil)
		})
	}
}

func TestPaySupportAndTerms(t *testing.T) {
	e := defaultEnv(t)
	e.text("/paysupport")
	require.Contains(t, e.api.lastText(t).form["text"], "@most_support")
	e.text("/terms")
	require.Contains(t, e.api.lastText(t).form["text"], "Условия")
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
		{"Pro left: its end", func(e *env) { e.paid("ch1"); e.paid("ch2") }, "Вернул звёзды. Pro плательщика — до 12.01.2027."},
		{"Pro over", func(e *env) { e.paid("ch1") }, "Вернул звёзды. Pro у плательщика нет."},
		{"charge unlinked by a data deletion", func(e *env) {
			e.paid("ch1")
			require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID))
		}, "Вернул звёзды. Платёж не привязан к аккаунту, так что Pro не трогал."},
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
	require.Equal(t, "Вернул звёзды. Pro у плательщика нет.", e.api.lastText(t).form["text"])
	require.False(t, e.repo.SettingsByUser[userID].ProUntil.After(e.now), "Pro taken back")
	require.Equal(t, 2, e.pay.Count("Refund"))
	require.Equal(t, []string{"ch1"}, e.pay.Refunded, "the Stars are returned once")
}
