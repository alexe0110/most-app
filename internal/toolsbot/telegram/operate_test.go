package telegram_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

// blocked starts an operation that waits in its download until it is canceled or
// let go.
func blocked(t *testing.T, e *env, label string) (letGo func()) {
	t.Helper()
	free := make(chan struct{})
	e.files.block = func(ctx context.Context) error {
		select {
		case <-free:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	tapped := e.press(e.live(), label)
	go e.send(tapped)
	synctest.Wait()
	return func() { close(free); synctest.Wait() }
}

func TestDuplicateTap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, photosOn()...)
		e.send(e.picture(1, 20, 40))
		tapped := e.press(e.live(), "PDF")
		letGo := blocked(t, e, "PDF")

		e.send(tapped)
		require.Equal(t, "Уже обрабатываю. Остановить — /cancel", e.toast())
		e.send(text("/help"))
		require.Contains(t, e.last().text, helpOn, "commands are answered meanwhile")

		letGo()
		require.Equal(t, []string{"done"}, e.outcomes())
		require.Len(t, e.files.all(), 1)
	})
}

// stuck is a converter that works until it is canceled.
type stuck struct{ toolsbot.Converter }

func (stuck) PhotosToPDF(ctx context.Context, _ [][]byte) (toolsbot.File, error) {
	<-ctx.Done()
	return toolsbot.File{}, ctx.Err()
}

func (stuck) PageCount(ctx context.Context, _ []byte) (int, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func (stuck) Inspect(ctx context.Context, _ []byte) (toolsbot.Found, error) {
	<-ctx.Done()
	return toolsbot.Found{}, ctx.Err()
}

// A photo sent during an operation starts a new draft, and one operation of a
// user does not wait for another.
func TestNewDraft_whileRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, photosOn()...)
		e.send(e.picture(1, 20, 40))
		letGo := blocked(t, e, "PDF")

		e.send(e.picture(2, 40, 20))
		menu := e.last()
		require.Equal(t, []string{"PDF", "Отмена"}, labels(menu))
		e.send(e.press(menu, "PDF"))
		require.Equal(t, "Уже обрабатываю. Остановить — /cancel", e.toast())

		letGo()
		require.Empty(t, e.result().buttons, "the draft of the result is gone")
		require.Equal(t, menu.id, e.live().id)
		e.tap("PDF")
		require.InDeltaSlice(t, []float64{2}, pageAspects(t, e.result().data), 0.01)
	})
}

func TestDraft_expires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, photosOn()...)
		e.send(e.picture(1, 20, 40))
		time.Sleep(15*time.Minute + time.Second)
		e.tap("PDF")
		require.Equal(t, "Этот файл я уже не помню. Пришли его ещё раз", e.toast())
		require.Empty(t, e.files.all())
	})
}

func TestDeadButton_operationsOn(t *testing.T) {
	for _, data := range []string{"st:p:1", "t:", "t:rotate:x", "t:c3:x"} {
		t.Run(data, func(t *testing.T) {
			e := newEnv(t, photosOn()...)
			u := pressed(models.ChatTypePrivate)
			u.CallbackQuery.Data = data
			e.send(u)
			require.Equal(t, []call{{"answerCallbackQuery", "", "Эта кнопка не работает. Список команд — в /help"}}, e.api.all())
		})
	}
}
