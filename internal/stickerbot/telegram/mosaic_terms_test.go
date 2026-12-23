package telegram_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
)

// usedElsewhere uses up the free mosaics in another process.
func usedElsewhere(e *env) {
	for range stickerbot.FreeMosaics {
		e.repo.SeedMosaic(userID, e.now)
	}
}

// The mosaic would take something dearer than its preview said: nothing is made or
// spent, and the preview comes back with the new terms.
func TestMosaicTermsChanged(t *testing.T) {
	const changed = "Мозаику я ещё не делал: с прошлого превью изменилось, что на неё уйдёт.\n\n"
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
			name: "a purchased one now", before: func(e *env) { e.paidFive("ch1") }, between: usedElsewhere,
			want: "на эту уйдёт одна купленная. Купленных осталось: 5.", button: makePaid,
		},
		{name: "nothing left", between: usedElsewhere, want: "С Pro — без ограничений.", button: "⭐ Pro за 99\u00a0звёзд", event: true},
		{
			name: "nothing left, mosaics on sale", sales: true, between: usedElsewhere,
			want: "Можно купить ещё", button: "🧩 1\u00a0мозаика за 15\u00a0звёзд", event: true,
		},
		{
			name:   "the purchase was refunded",
			before: func(e *env) { e.useUpFree(); e.paidFive("ch1") }, between: func(e *env) { e.send(refunded("ch1")) },
			want: "Бесплатные мозаики закончились", button: "⭐ Pro за 99\u00a0звёзд", event: true,
		},
		{
			name: "Pro was refunded, free ones remain", before: func(e *env) { e.paid("ch1") },
			between: func(e *env) { e.send(refunded("ch1")) }, want: "на эту уйдёт одна.", button: makeIt,
		},
		{
			name: "Pro ended, free ones remain",
			before: func(e *env) {
				e.repo.SettingsByUser[userID] = stickerbot.Settings{ProUntil: e.now.Add(time.Minute)}
			},
			between: func(e *env) { e.now = e.now.Add(2 * time.Minute) }, want: "на эту уйдёт одна.", button: makeIt,
		},
		{
			name: "Pro ended, only a purchased one remains",
			before: func(e *env) {
				e.useUpFree()
				e.paidFive("ch1")
				e.repo.SettingsByUser[userID] = stickerbot.Settings{ProUntil: e.now.Add(time.Minute)}
			},
			between: func(e *env) { e.now = e.now.Add(2 * time.Minute) },
			want:    "на эту уйдёт одна купленная. Купленных осталось: 5.", button: makePaid,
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
	const changed = "Мозаику не сделал: с прошлого превью изменилось, что на неё уйдёт. Пришли картинку ещё раз."
	tests := []struct {
		name    string
		before  func(*env)
		between func(*env)
		want    string
	}{
		{"nothing left", func(*env) {}, usedElsewhere, "Мозаику не сделал: бесплатные закончились, 3 за 30\u00a0дней. Как делать ещё — смотри в /pro."},
		{"a purchase instead of a free one", func(e *env) { e.paidFive("ch1") }, usedElsewhere, changed},
		{"a free one instead of Pro", func(e *env) { e.paid("ch1") }, func(e *env) { e.send(refunded("ch1")) }, changed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			tt.before(e)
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
			tt.between(e)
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
