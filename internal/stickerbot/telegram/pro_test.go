package telegram_test

import (
	"encoding/json"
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
			InvoicePayload: stickerbot.ProPayload, TelegramPaymentChargeID: charge,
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
	require.Equal(t, stickerbot.ProPayload, inv.form["payload"])
	require.Empty(t, inv.form["provider_token"])
	var prices []models.LabeledPrice
	require.NoError(t, json.Unmarshal([]byte(inv.form["prices"]), &prices))
	require.Equal(t, []models.LabeledPrice{{Label: "Pro на 30 дней", Amount: 99}}, prices)

	require.Equal(t, "true", e.preCheckout(stickerbot.ProPayload, "XTR", 99).form["ok"])
	stale := e.preCheckout("old", "XTR", 99)
	require.Equal(t, "false", stale.form["ok"])
	require.Contains(t, stale.form["error_message"], "устарело")
	require.Equal(t, "false", e.preCheckout(stickerbot.ProPayload, "XTR", 1).form["ok"])

	e.paid("ch1")
	until := e.now.Add(stickerbot.ProPeriod)
	require.Equal(t, "⭐ Спасибо! Pro активен до "+until.Format("02.01.2006")+".", e.api.lastText(t).form["text"])
	e.paid("ch1") // Telegram may repeat an update
	require.Equal(t, until, e.repo.SettingsByUser[userID].ProUntil)

	e.text("/pro")
	on := e.api.last(t, "sendMessage")
	require.Contains(t, on.form["text"], "Pro до "+until.Format("02.01.2006"))
	require.Contains(t, on.markup(t).InlineKeyboard[0][0].Text, "Продлить")

	e.mosaic("ph1")
	require.False(t, strings.Contains(e.repo.Live(userID)[0].Title, "@"), "Pro titles have no bot name")
}

func TestPaymentWithoutAccount(t *testing.T) {
	e := defaultEnv(t)
	// The user store failed: the middleware passes the payment on with no id.
	e.b.ProcessUpdate(t.Context(), payment("ch1"))

	require.Contains(t, e.api.lastText(t).form["text"], "Оплата прошла, но я не смог её записать")
	require.True(t, e.repo.SettingsByUser[userID].ProUntil.IsZero())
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
	require.Contains(t, e.api.lastText(t).form["text"], "Платежа не было в базе")
	require.Equal(t, []string{"ch1", "lost"}, e.pay.Refunded)
	e.paid("lost")
	require.Contains(t, e.api.lastText(t).form["text"], "платёж уже возвращён")
	require.False(t, e.repo.SettingsByUser[userID].ProUntil.After(e.now))
}
