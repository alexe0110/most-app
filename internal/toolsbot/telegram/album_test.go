package telegram_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/stretchr/testify/require"
)

// wait lets the timers of the next d run to the end.
func wait(d time.Duration) {
	time.Sleep(d) // on the fake clock of synctest
	synctest.Wait()
}

// longerThanAnAlbum is past the quiet time after a part.
const longerThanAnAlbum = 2 * time.Second

func TestAlbum_oneAnswer(t *testing.T) {
	photos := []func(*models.Message){photo, photo, photo}
	tests := []struct {
		name  string
		parts []func(*models.Message)
		want  string
	}{
		{"photos", photos, noFiles},
		{"ten photos, the largest album", slices.Repeat(photos[:1], 10), noFiles},
		{"files", []func(*models.Message){document, document}, noFiles},
		{"a photo among videos", []func(*models.Message){video, photo, video}, noFiles},
		{"videos only", []func(*models.Message){video, video}, otherMedia},
		{"a single part", photos[:1], noFiles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t)
				var parts sync.WaitGroup
				for _, fill := range tt.parts {
					parts.Go(func() { e.send(part("alb", fill)) }) // tg handles updates in parallel
				}
				parts.Wait()
				require.Empty(t, e.api.all(), "no answer while the album may be arriving")

				wait(longerThanAnAlbum)

				calls := e.api.all()
				require.Len(t, calls, 1)
				require.True(t, strings.HasPrefix(calls[0].text, tt.want), calls[0].text)

				e.send(part("alb", photo))
				wait(longerThanAnAlbum)
				require.Len(t, e.api.all(), 1, "a late part gets no second answer")
			})
		})
	}
}

func TestAlbum_eachIsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		other := part("alb", photo) // the same id in another chat is another album
		other.Message.Chat.ID++

		e.send(part("alb", photo))
		e.send(part("alb-2", photo))
		e.send(other)
		e.send(text("/help"))
		require.Len(t, e.api.all(), 1, "a command is answered at once")

		wait(longerThanAnAlbum)

		require.Len(t, e.api.all(), 4)
	})
}

// Parts that keep coming do not put the answer off for good.
func TestAlbum_endsWhileArriving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		for range 30 {
			e.send(part("alb", photo))
			wait(time.Second)
		}
		wait(longerThanAnAlbum)
		require.Len(t, e.api.all(), 1)
	})
}
