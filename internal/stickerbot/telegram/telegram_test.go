package telegram_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

// proTerms is what Pro costs and how long it lasts, as /pro says it.
func proTerms() string {
	return fmt.Sprintf("%d\u00a0⭐ на %d\u00a0дней", stickerbot.ProPrice, int(stickerbot.ProPeriod.Hours()/24))
}

// The help names its button, so every way to it has the button, and what it says
// of mosaics holds whether the bot sends them assembled or not.
func TestHelp(t *testing.T) {
	for _, message := range []bool{true, false} {
		for _, cmd := range []string{"/help", "/unknown", "/refund ch1"} { // the last is not for a user
			t.Run(fmt.Sprintf("%s, assembled mosaics: %t", cmd, message), func(t *testing.T) {
				e := newEnvWith(t, fakeConverter(800, 600), func(d *telegram.Deps) { d.MosaicMessage = message })

				e.text(cmd)

				help := e.api.lastText(t)
				require.Contains(t, help.form["text"], "Удалить свои данные у меня — кнопка ниже.")
				require.Contains(t, help.form["text"], "отправлять можно только с Telegram Premium")
				require.Contains(t, help.form["text"], "Telegram Premium в него не входит")
				require.Contains(t, help.form["text"], "/paysupport")
				require.Equal(t, []string{"🗑 Удалить мои данные"}, help.labels(t))
				e.press(help.data(t)[0])
				ask := e.api.lastText(t)
				require.Contains(t, ask.form["text"], "Удалить твои данные в Most Stickers?")
				require.Equal(t, []string{"🗑 Да, удалить данные", "Отмена"}, ask.labels(t))
			})
		}
	}
}

// Wherever Pro is offered or described, it is not Telegram Premium, and a mosaic
// is never promised to put itself together.
func TestProIsNotTelegramPremium(t *testing.T) {
	const (
		excluded = "Telegram Premium в Pro не входит"
		replaced = "Это подписка самого Telegram, Most Stickers Pro её не заменяет."
	)
	tests := []struct {
		name  string
		setup func(*env)
		show  func(*env) call
		want  []string
	}{
		{name: "/start", show: func(e *env) call { e.text("/start"); return e.api.lastText(e.t) }, want: []string{
			"картинку можно собрать в сообщении", "Отправлять такие эмодзи можно только с Telegram Premium.",
		}},
		{name: "/pro", show: func(e *env) call { e.text("/pro"); return e.api.lastText(e.t) }, want: []string{proTerms(), excluded, "Оплата разовая"}},
		{
			name: "/pro with Pro", setup: func(e *env) { e.paid("ch1") }, show: func(e *env) call { e.text("/pro"); return e.api.lastText(e.t) },
			want: []string{excluded, "Pro не продлевается сам: каждая покупка разовая, на 30\u00a0дней."},
		},
		{
			name: "/pro after Pro ended", setup: func(e *env) { e.paid("ch1"); e.now = e.now.Add(stickerbot.ProPeriod + time.Second) },
			show: func(e *env) call { e.text("/pro"); return e.api.lastText(e.t) }, want: []string{proTerms(), excluded, "Оплата разовая"},
		},
		{name: "a mosaic with Pro", setup: func(e *env) { e.paid("ch1") }, show: func(e *env) call { return e.mosaicOf("ph1") }, want: []string{replaced}},
		{name: "/terms", show: func(e *env) call { e.text("/terms"); return e.api.lastText(e.t) }, want: []string{
			"разовая покупка на 30\u00a0дней", "Telegram Premium в неё не входит", "/paysupport",
		}},
		{name: "a mosaic", show: func(e *env) call { return e.mosaicOf("ph1") }, want: []string{replaced}},
		{name: "a mosaic with nothing left", setup: (*env).useUpFree, show: func(e *env) call { return e.mosaicOf("ph1") }, want: []string{replaced}},
	}
	for _, tt := range tests {
		for _, message := range []bool{true, false} {
			for _, sales := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s, assembled mosaics: %t, on sale: %t", tt.name, message, sales), func(t *testing.T) {
					e := newEnvWith(t, fakeConverter(800, 600), func(d *telegram.Deps) { d.MosaicMessage = message }, stickerbot.WithMosaicSales(sales))
					if tt.setup != nil {
						tt.setup(e)
					}

					text := tt.show(e).form["text"]

					for _, want := range tt.want {
						require.Contains(t, text, want)
					}
				})
			}
		}
	}
}

// The invoices say the same before the Stars are paid.
func TestInvoiceNamesTelegramPremium(t *testing.T) {
	for product, want := range map[string]string{
		"pro30": "Telegram Premium не входит", "mosaic1": "только с Telegram Premium", "mosaic5": "только с Telegram Premium",
	} {
		t.Run(product, func(t *testing.T) {
			e := salesEnv(t, true)
			e.press("st:buy:" + product + ":command")
			require.Contains(t, e.api.last(t, "sendInvoice").form["description"], want)
		})
	}
}
