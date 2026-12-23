package telegram_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// The mosaic would take something else than its preview said: nothing is made or
// spent, and the preview comes back with the new terms.
func TestMosaicTermsChanged(t *testing.T) {
	const changed = "Мозаику я ещё не делал: с прошлого превью изменилось, что на неё уйдёт.\n\n"
	elsewhere := func(e *env) { // the free ones are used up by another process
		for range stickerbot.FreeMosaics {
			e.repo.SeedMosaic(userID, e.now)
		}
	}
	tests := []struct {
		name    string
		sales   bool
		before  func(*env)
		between func(*env)
		want    string // the preview shown again
		button  string
		event   bool // a purchase is offered now
	}{
		{
			name: "a purchased one now", before: func(e *env) { e.paidFive("ch1") }, between: elsewhere,
			want: "на эту уйдёт одна купленная. Купленных осталось: 5.", button: makePaid,
		},
		{name: "nothing left", between: elsewhere, want: "С Pro — без ограничений.", button: "⭐ Pro за 99 звёзд", event: true},
		{
			name: "nothing left, mosaics on sale", sales: true, between: elsewhere,
			want: "Можно купить ещё", button: "🧩 1 мозаика за 15 звёзд", event: true,
		},
		{
			name:   "the purchase was refunded",
			before: func(e *env) { e.useUpFree(); e.paidFive("ch1") }, between: func(e *env) { e.send(refunded("ch1")) },
			want: "Бесплатные мозаики закончились", button: "⭐ Pro за 99 звёзд", event: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := salesEnv(t, tt.sales)
			if tt.before != nil {
				tt.before(e)
			}
			first := e.mosaicOf("ph1")
			tt.between(e)
			made, spent := e.sets.Count("Create"), e.spent()
			e.repo.Events = nil
			var ask string
			for _, d := range first.data(t) {
				if strings.HasPrefix(d, "st:mm:") {
					ask = d
				}
			}

			e.press(ask)

			again := e.api.lastText(t)
			require.Equal(t, first.msg, again.msg, "in place")
			require.Equal(t, "mosaic:5x4:ph1", again.photo)
			require.True(t, strings.HasPrefix(again.form["text"], changed), again.form["text"])
			require.Contains(t, again.form["text"], tt.want)
			require.Contains(t, again.labels(t), tt.button)
			e.press(ask)
			require.Contains(t, e.lastToast(), "недоступно", "the button of the old terms")
			require.Equal(t, made, e.sets.Count("Create"))
			require.Equal(t, spent, e.spent())
			require.Equal(t, tt.event, len(e.events()) == 1, e.events())
			if tt.button == makePaid {
				e.press(again.named(t, makePaid))
				require.Equal(t, append(spent, stickerbot.UsePaid), e.spent())
			}
		})
	}
}

// A new picture came while the mosaic was being refused: its preview is not
// brought back over the new question.
func TestMosaicTermsChanged_newPicture(t *testing.T) {
	tests := []struct {
		name string
		paid bool
		want string
	}{
		{"nothing left", false, "Мозаику не сделал: бесплатные закончились, 3 за 30\u00a0дней. Как делать ещё — смотри в /pro."},
		{"only a purchase left", true, "Мозаику не сделал: бесплатные закончились, а купленную без твоего согласия не трачу. Пришли картинку ещё раз."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			if tt.paid {
				e.paidFive("ch1")
			}
			preview := e.mosaicOf("ph1")
			gate := e.files.Block("Download")
			defer gate.Release()
			returned := make(chan error, 1)
			go func() {
				e.press(preview.named(t, makeIt))
				returned <- nil
			}()
			gate.RequireEntered(t)
			e.photo("ph2", "")
			for range stickerbot.FreeMosaics {
				e.repo.SeedMosaic(userID, e.now)
			}
			gate.Release()
			require.NoError(t, awaitReturn(t, returned))

			answer := e.api.lastText(t)
			require.Equal(t, preview.msg, answer.msg)
			require.Equal(t, tt.want, answer.form["text"])
			require.Empty(t, answer.labels(t))
			require.Zero(t, e.sets.Count("Create"))
			require.Empty(t, e.spent())
		})
	}
}
