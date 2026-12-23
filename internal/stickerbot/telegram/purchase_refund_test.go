package telegram_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// Refunds name what was bought, what stays and what is gone, to the admin and to
// the payer.
func TestMosaicsRefunded(t *testing.T) {
	mosaics := func(n int) func(*env) {
		return func(e *env) {
			for range n {
				_, err := e.svc.MakeMosaic(e.t.Context(), stickerbot.User{ID: userID, TgID: userTg}, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UsePaid)
				require.NoError(e.t, err)
			}
		}
	}
	tests := []struct {
		name   string
		setup  func(*env) // after the free ones and the purchase
		admin  string
		notice string
		left   int // purchased mosaics the payer's account has then
	}{
		{
			name: "unused", setup: mosaics(0),
			admin:  "Вернул звёзды за 5\u00a0мозаик. Использовано из покупки: 0, снято: 5.",
			notice: "Звёзды за 5\u00a0мозаик вернулись. Неиспользованные больше недоступны: 5.",
		},
		{
			name: "partly used", setup: mosaics(2),
			admin:  "Вернул звёзды за 5\u00a0мозаик. Использовано из покупки: 2, снято: 3. Готовые мозаики остаются у плательщика.",
			notice: "Звёзды за 5\u00a0мозаик вернулись. Готовые мозаики остаются у тебя. Неиспользованные больше недоступны: 3.",
		},
		{
			name: "fully used", setup: mosaics(5),
			admin:  "Вернул звёзды за 5\u00a0мозаик. Использовано из покупки: 5, снято: 0. Готовые мозаики остаются у плательщика.",
			notice: "Звёзды за 5\u00a0мозаик вернулись. Готовые мозаики остаются у тебя.",
		},
		{
			name: "one unsettled, none made", setup: (*env).unsettledPaid,
			admin:  "Вернул звёзды за 5\u00a0мозаик. Использовано из покупки: 0, снято: 4. Ещё проверяю, создались ли мозаики: 1.",
			notice: "Звёзды за 5\u00a0мозаик вернулись. Ещё проверяю, создались ли мозаики: 1. Неиспользованные больше недоступны: 4.",
		},
		{
			name: "one unsettled, the rest made", setup: func(e *env) { mosaics(4)(e); e.unsettledPaid() },
			admin:  "Вернул звёзды за 5\u00a0мозаик. Использовано из покупки: 4, снято: 0. Ещё проверяю, создались ли мозаики: 1. Готовые мозаики остаются у плательщика.",
			notice: "Звёзды за 5\u00a0мозаик вернулись. Готовые мозаики остаются у тебя. Ещё проверяю, создались ли мозаики: 1.",
		},
		{
			name: "another purchase stays",
			setup: func(e *env) {
				mosaics(1)(e)
				e.send(paymentFor("ch2", stickerbot.MosaicProduct, stickerbot.MosaicPrice))
			},
			admin:  "Вернул звёзды за 5\u00a0мозаик. Использовано из покупки: 1, снято: 4. Готовые мозаики остаются у плательщика.",
			notice: "Звёзды за 5\u00a0мозаик вернулись. Готовые мозаики остаются у тебя. Неиспользованные больше недоступны: 4. Из других покупок осталось: 1.",
			left:   1,
		},
		{
			name: "the account is deleted and made again",
			setup: func(e *env) {
				require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID))
				e.repo.TgUsers[userID] = userTg
				e.send(paymentFor("ch2", stickerbot.MosaicProduct, stickerbot.MosaicPrice))
			},
			admin:  "Вернул звёзды. Платёж не привязан к аккаунту, так что больше ничего не поменялось.",
			notice: "Звёзды за 5\u00a0мозаик вернулись.",
			left:   1,
		},
		{
			name: "the account is deleted", setup: func(e *env) { require.NoError(e.t, e.repo.DeleteUserData(e.t.Context(), userID)) },
			admin:  "Вернул звёзды. Платёж не привязан к аккаунту, так что больше ничего не поменялось.",
			notice: "Звёзды за 5\u00a0мозаик вернулись.",
		},
	}
	for _, tt := range tests {
		for _, byAdmin := range []bool{true, false} { // or anywhere else, and Telegram only reports it
			t.Run(fmt.Sprintf("%s, by the admin: %t", tt.name, byAdmin), func(t *testing.T) {
				e := defaultEnv(t)
				mosaics(stickerbot.FreeMosaics)(e)
				e.paidFive("ch1")
				tt.setup(e)
				live := len(e.repo.Live(userID))

				if byAdmin {
					e.textFrom(adminTg, "/refund ch1")
					require.Equal(t, tt.admin, e.api.lastText(t).form["text"])
				}
				e.send(refunded("ch1"))

				require.Equal(t, tt.notice, e.api.lastText(t).form["text"])
				require.Len(t, e.repo.Live(userID), live, "what is made stays")
				plan, err := e.svc.Status(t.Context(), stickerbot.User{ID: userID, TgID: userTg})
				require.NoError(t, err)
				require.Equal(t, tt.left, plan.PaidLeft)
			})
		}
	}
}

// A mosaic unsettled at the refund is finished after it, and the same refund
// reported again says what is known by then.
func TestMosaicsRefunded_unsettled(t *testing.T) {
	e := defaultEnv(t)
	e.useUpFree()
	e.paidFive("ch1")
	e.repo.Fail("CreatePack", errors.New("db down"))
	e.press(e.mosaicOf("ph1").named(t, makePaid))
	e.repo.Fail("CreatePack", nil)
	require.Contains(t, e.api.lastText(t).form["text"], "Не получил ясного ответа")

	e.textFrom(adminTg, "/refund ch1")
	require.Contains(t, e.api.lastText(t).form["text"], "Использовано из покупки: 0, снято: 4. Ещё проверяю, создались ли мозаики: 1.")

	e.now = e.now.Add(time.Hour)
	e.recoverMosaics()
	uses := e.repo.Uses(userID)
	require.Equal(t, stickerbottest.UseCommitted, uses[len(uses)-1].Status, "the mosaic is finished")
	require.Len(t, e.repo.Live(userID), stickerbot.FreeMosaics+1)
	e.send(refunded("ch1"))
	require.Equal(t, "Звёзды за 5\u00a0мозаик вернулись. Готовые мозаики остаются у тебя. Неиспользованные больше недоступны: 4.",
		e.api.lastText(t).form["text"])
}

// Telegram may report the refund of a charge before the charge itself: it gives
// nothing then, however it arrives.
func TestMosaicsRefunded_beforeTheCharge(t *testing.T) {
	e := defaultEnv(t)

	e.send(refunded("ch1"))
	require.Equal(t, "Звёзды вернулись.", e.api.lastText(t).form["text"])
	e.paidFive("ch1")

	require.Equal(t, "Этот платёж уже возвращён.", e.api.lastText(t).form["text"])
	plan, err := e.svc.Status(t.Context(), stickerbot.User{ID: userID, TgID: userTg})
	require.NoError(t, err)
	require.Zero(t, plan.PaidLeft)
}
