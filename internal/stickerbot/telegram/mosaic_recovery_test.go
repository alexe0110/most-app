package telegram_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
	"github.com/alexe0110/most-app/internal/stickerbot/telegram"
)

func (e *env) recovery() telegram.MosaicRecovery {
	return telegram.NewMosaicRecovery(e.b, e.svc, slog.New(slog.DiscardHandler))
}

// recoverMosaics makes one recovery pass.
func (e *env) recoverMosaics() {
	e.t.Helper()
	require.NoError(e.t, e.recovery().Pass(e.t.Context()))
}

// notices lists what the recovery told the users, oldest first.
func (e *env) notices() []call {
	return slices.DeleteFunc(e.api.all("sendMessage"), func(c call) bool {
		return !strings.Contains(c.form["text"], "Проверил")
	})
}

const (
	noticeMade = "✅ Проверил: мозаика 2×1 создалась. Открой пак и добавь его себе."
	noticeNone = "Проверил одну попытку сделать мозаику 2×1: пака от неё в Telegram нет, и за неё ничего не списано. " +
		"Если мозаика ещё нужна, пришли картинку ещё раз."
)

// abandon leaves the user an attempt whose set is in Telegram and whose pack is
// not stored, and returns the set's name.
func (e *env) abandon(id stickerbot.UserID, tgID int64) string {
	e.t.Helper()
	e.repo.TgUsers[id] = tgID
	e.repo.Fail("CreatePack", errors.New("db down"))
	defer e.repo.Fail("CreatePack", nil)
	u := stickerbot.User{ID: id, TgID: tgID}
	_, err := e.svc.MakeMosaic(e.t.Context(), u, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
	require.ErrorIs(e.t, err, stickerbot.ErrMosaicPending)
	return e.repo.Uses(id)[0].Set
}

func TestMosaicRecovery_pass(t *testing.T) {
	const first, second = int64(201), int64(202)
	down := errors.New("telegram is down")
	tests := []struct {
		name  string
		setup func(e *env, sets []string) // of the first and the second user
		want  map[string]string           // notices by chat
		reads int                         // sets asked about
		left  int                         // attempts for the next pass
	}{
		{name: "both are made", want: map[string]string{"201": noticeMade, "202": noticeMade}, reads: 2},
		{
			name: "one has no set",
			setup: func(e *env, sets []string) {
				require.NoError(e.t, e.sets.DeleteSet(e.t.Context(), sets[0]))
			},
			want: map[string]string{"201": noticeNone, "202": noticeMade}, reads: 2,
		},
		{
			name:  "the packs are stored, the answers lost",
			setup: func(e *env, _ []string) { e.repo.Lose("CreatePack", context.DeadlineExceeded) },
			want:  map[string]string{"201": noticeMade, "202": noticeMade}, reads: 2,
		},
		{
			name: "one has no set and is released, the answer lost",
			setup: func(e *env, sets []string) {
				require.NoError(e.t, e.sets.DeleteSet(e.t.Context(), sets[0]))
				e.repo.Lose("ReleaseUse", context.DeadlineExceeded)
			},
			want: map[string]string{"201": noticeNone, "202": noticeMade}, reads: 2,
		},
		{
			name:  "telegram is down: nobody is told anything",
			setup: func(e *env, _ []string) { e.sets.Fail("Get", down) },
			want:  map[string]string{}, reads: 2, left: 2,
		},
		{
			name: "a rate limit ends the pass",
			setup: func(e *env, _ []string) {
				e.sets.Fail("Get", &stickerbot.RateLimitedError{RetryAfter: time.Minute})
			},
			want: map[string]string{}, reads: 1, left: 2,
		},
		{
			name: "one who blocked the bot: settled all the same",
			setup: func(e *env, _ []string) {
				e.api.script("sendMessage", answer{code: http.StatusForbidden, desc: "Forbidden: bot was blocked by the user"})
			},
			want: map[string]string{"202": noticeMade}, reads: 2,
		},
		{
			name: "one deleted their data",
			setup: func(e *env, _ []string) {
				require.NoError(e.t, e.svc.DeleteData(e.t.Context(), stickerbot.User{ID: "first", TgID: first}, stickerbot.Losses{Pending: 1}))
			},
			want: map[string]string{"202": noticeMade}, reads: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv(t)
			sets := []string{e.abandon("first", first)}
			e.now = e.now.Add(time.Second)
			sets = append(sets, e.abandon("second", second))
			e.now = e.now.Add(20 * time.Minute)
			if tt.setup != nil {
				tt.setup(e, sets)
			}
			reads := e.sets.Count("Get")

			e.recoverMosaics()

			got := map[string]string{}
			for _, c := range e.notices() {
				if c.failed {
					continue
				}
				got[c.form["chat_id"]] = c.form["text"]
				if c.form["text"] == noticeMade {
					set := sets[0]
					if c.form["chat_id"] == "202" {
						set = sets[1]
					}
					require.Contains(t, c.form["reply_markup"], "https://t.me/addemoji/"+set)
				}
			}
			require.Equal(t, tt.want, got)
			left, err := e.svc.StaleMosaics(t.Context(), stickerbot.StaleUse{})
			require.NoError(t, err)
			require.Len(t, left, tt.left)
			require.Equal(t, reads+tt.reads, e.sets.Count("Get"))
			require.Equal(t, 1, e.repo.Count("DeleteEventsBefore"), "events are purged whatever Telegram says")
			told := len(e.notices())
			if tt.left == 0 {
				e.recoverMosaics()
				require.Len(t, e.notices(), told, "each user hears once")
			}
		})
	}
}

// More attempts than a batch, none of which can be read: the pass gets to the
// last of them all the same, and once they can be read, tells every user.
func TestMosaicRecovery_moreThanABatch(t *testing.T) {
	e := defaultEnv(t)
	const users = stickerbot.RecoveryBatch + 1
	for i := range users {
		e.abandon(stickerbot.UserID(fmt.Sprintf("user-%d", i)), int64(300+i))
		e.now = e.now.Add(time.Second)
	}
	e.now = e.now.Add(20 * time.Minute)
	reads := e.sets.Count("Get")

	e.sets.Fail("Get", errors.New("telegram is down"))
	e.recoverMosaics()
	require.Equal(t, reads+users, e.sets.Count("Get"), "each is asked about once a pass")
	require.Empty(t, e.notices())

	e.sets.Fail("Get", nil)
	e.recoverMosaics()
	e.recoverMosaics()
	require.Len(t, e.notices(), users)
}

// A 429 in the middle of a batch: those settled before it are told, the rest
// wait for the next pass and are told then, each once.
func TestMosaicRecovery_rateLimitMidway(t *testing.T) {
	e := defaultEnv(t)
	for i, id := range []stickerbot.UserID{"first", "second", "third"} {
		e.abandon(id, int64(201+i))
		e.now = e.now.Add(time.Second)
	}
	e.now = e.now.Add(20 * time.Minute)
	told := func() (chats []string) {
		for _, c := range e.notices() {
			chats = append(chats, c.form["chat_id"])
		}
		return chats
	}
	reads := e.sets.Count("Get")
	first := e.sets.Block("Get")
	recovery := e.recovery()
	done := make(chan error, 1)
	go func() { done <- recovery.Pass(t.Context()) }()
	first.RequireEntered(t)
	second := e.sets.Block("Get") // lets the first read through
	t.Cleanup(second.Release)
	second.RequireEntered(t)
	e.sets.Fail("Get", &stickerbot.RateLimitedError{RetryAfter: time.Minute})
	second.Release()

	require.NoError(t, stickerbottest.RequireReturn(t, done))
	require.Equal(t, []string{"201"}, told())
	require.Equal(t, reads+2, e.sets.Count("Get"), "the third is not asked about")

	e.sets.Fail("Get", nil)
	e.recoverMosaics()
	e.recoverMosaics()
	require.Equal(t, []string{"201", "202", "203"}, told())
}

// The first pass comes at once, the next ones on schedule; a database that is
// down is retried.
func TestMosaicRecovery_watch(t *testing.T) {
	e := defaultEnv(t)
	e.abandon("first", 201)
	e.now = e.now.Add(20 * time.Minute)
	e.repo.Fail("StaleUses", errors.New("db down"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan error, 1)
	go func() {
		e.recovery().Watch(ctx, telegram.Schedule{Every: time.Hour, RetryMin: time.Millisecond, RetryMax: time.Millisecond})
		stopped <- nil
	}()

	require.Eventually(t, func() bool { return e.repo.Count("StaleUses") >= 2 },
		stickerbottest.HangGuard, time.Millisecond, "a failed pass is retried")
	require.Zero(t, e.repo.Count("DeleteEventsBefore"))
	e.repo.Fail("StaleUses", nil)
	require.Eventually(t, func() bool { return e.repo.Count("DeleteEventsBefore") == 1 },
		stickerbottest.HangGuard, time.Millisecond, "a pass goes through")

	cancel()
	require.NoError(t, stickerbottest.RequireReturn(t, stopped))
	require.Len(t, e.notices(), 1)
}
