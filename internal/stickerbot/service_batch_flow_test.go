package stickerbot_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// packAdds are the packs of a result as "title: added", new and deleted ones marked.
func packAdds(r stickerbot.BatchResult) map[string]int {
	out := map[string]int{}
	for _, p := range r.Packs {
		title := p.Pack.Title
		if p.New {
			title += " (new)"
		}
		if p.Gone {
			title += " (gone)"
		}
		out[title] += p.Added
	}
	return out
}

func TestAddBatchFollowsTheCurrentPack(t *testing.T) {
	const suffix = " @" + bot
	replaced := map[string]int{"Мои стикеры" + suffix + " (new) (gone)": 2, "Мои стикеры" + suffix + " (new)": 2}
	tests := []struct {
		name  string
		setup func(t *testing.T, e batchEnv)
		want  map[string]int
	}{
		{"the first pack is new", nil, map[string]int{"Мои стикеры" + suffix + " (new)": 4}},
		{"a full pack goes on in the next one", func(t *testing.T, e batchEnv) {
			added, err := e.svc.AddSticker(t.Context(), alice, pic("old"), smile)
			require.NoError(t, err)
			e.sets.Fill(added.Pack.Name, stickerbot.MaxPackStickers-3)
		}, map[string]int{"Мои стикеры" + suffix: 2, "Мои стикеры 2" + suffix + " (new)": 2}},
		{"/newpack during the batch", func(t *testing.T, e batchEnv) {
			e.before("f4", func() { require.NoError(t, e.repo.SetNextTitle(t.Context(), alice.ID, "Коты")) })
		}, map[string]int{"Мои стикеры" + suffix + " (new)": 3, "Коты" + suffix + " (new)": 1}},
		{"another pack chosen during the batch", func(t *testing.T, e batchEnv) {
			first, err := e.svc.AddSticker(t.Context(), alice, pic("old"), smile)
			require.NoError(t, err)
			require.NoError(t, e.repo.SetNextTitle(t.Context(), alice.ID, "Коты"))
			_, err = e.svc.AddSticker(t.Context(), alice, pic("cat"), smile)
			require.NoError(t, err)
			e.before("f3", func() { require.NoError(t, e.repo.SetCurrentPack(t.Context(), alice.ID, first.Pack.ID)) })
		}, map[string]int{"Коты" + suffix: 2, "Мои стикеры" + suffix: 2}},
		{"the set deleted in Telegram", func(t *testing.T, e batchEnv) {
			e.before("f3", func() { require.NoError(t, e.sets.DeleteSet(t.Context(), e.current(t).Name)) })
		}, replaced},
		{"the pack deleted through the bot", func(t *testing.T, e batchEnv) {
			e.between(3, func() {
				_, err := e.svc.DeletePack(t.Context(), alice, e.current(t).ID)
				require.NoError(t, err)
			})
		}, replaced},
		{"a rename finds the set deleted", func(t *testing.T, e batchEnv) {
			e.between(3, func() {
				p := e.current(t)
				require.NoError(t, e.sets.DeleteSet(t.Context(), p.Name))
				_, err := e.svc.StartRename(t.Context(), alice, p.ID)
				require.ErrorIs(t, err, stickerbot.ErrSetGone)
			})
		}, replaced},
		{"renamed, then another pack started", func(t *testing.T, e batchEnv) {
			e.between(3, func() {
				renameCurrent("Псы")(t, e.env)
				require.NoError(t, e.repo.SetNextTitle(t.Context(), alice.ID, "Коты"))
			})
		}, map[string]int{"Псы" + suffix + " (new)": 2, "Коты" + suffix + " (new)": 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newBatchEnv()
			if tt.setup != nil {
				tt.setup(t, e)
			}
			res := e.add(t.Context(), 4)
			require.NoError(t, res.Halt)
			require.Equal(t, "AAAA", outcomes(res))
			require.Equal(t, tt.want, packAdds(res))
		})
	}
}

// What happened to a pack after its last sticker is in the result too.
func TestAddBatchReadsItsPacksInTheEnd(t *testing.T) {
	const title = "Мои стикеры @" + bot
	tests := []struct {
		name string
		act  func(e batchEnv, p stickerbot.Pack) error // after the last image
		want map[string]int
	}{
		{"deleted", func(e batchEnv, p stickerbot.Pack) error {
			return e.repo.DeletePack(context.Background(), alice.ID, p.ID)
		}, map[string]int{title + " (new) (gone)": 2}},
		{"renamed", func(e batchEnv, p stickerbot.Pack) error {
			return e.repo.SetPackTitle(context.Background(), alice.ID, p.ID, "Псы")
		}, map[string]int{"Псы (new)": 2}},
		{"cannot be read", func(e batchEnv, _ stickerbot.Pack) error {
			e.repo.Fail("Pack", errors.New("boom"))
			return nil
		}, map[string]int{title + " (new)": 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newBatchEnv()
			gate := e.repo.Block("Pack")
			done := make(chan stickerbot.BatchResult, 1)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() { done <- e.add(ctx, 2) }()
			gate.RequireEntered(t)
			cancel() // the packs are read even if the batch's time is up
			require.NoError(t, tt.act(e, e.current(t)))
			gate.Release()

			res := <-done
			require.Equal(t, "AA", outcomes(res))
			require.Equal(t, tt.want, packAdds(res))
		})
	}
}

// Every way a batch may be told to end while an image is being added: that image
// is finished, unless its own context is gone.
func TestAddBatchEndsInTheMiddle(t *testing.T) {
	type run struct {
		batchEnv
		stop, cancel context.CancelFunc
	}
	long := &stickerbot.RateLimitedError{RetryAfter: 75 * time.Second}
	tests := []struct {
		name string
		act  func(r run) // while the second of four images is being rendered
		want string
		halt error
	}{
		{"stopped by the user", func(r run) { r.stop() }, "AA--", stickerbot.ErrBatchStopped},
		{"shut down", func(r run) { r.cancel() }, "AF--", context.Canceled},
		{"enough time left", func(run) { time.Sleep(74 * time.Second) }, "AAAA", nil},
		{"too little time left", func(run) { time.Sleep(75*time.Second + time.Millisecond) }, "AA--", stickerbot.ErrBatchTime},
		{"a pause that does not fit", func(r run) { r.fails("f3", long) }, "AA--", long},
		{"stopped while waiting out a pause", func(r run) {
			r.fails("f3", &stickerbot.RateLimitedError{RetryAfter: 30 * time.Second})
			time.AfterFunc(10*time.Second, r.stop)
		}, "AA--", stickerbot.ErrBatchStopped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newBatchEnv()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				next, stop := context.WithCancel(ctx)
				defer stop()
				e.conv.On("f2", func() error {
					tt.act(run{e, stop, cancel})
					return ctx.Err()
				})

				res := e.svc.AddBatch(ctx, next, alice, batchOf(4), func(int) {})

				require.Equal(t, tt.want, outcomes(res))
				if tt.halt == nil {
					require.NoError(t, res.Halt)
				} else {
					require.ErrorIs(t, res.Halt, tt.halt)
				}
			})
		})
	}
}

func TestAddBatchesOfOneUserTakeTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBatchEnv()
		gate := make(chan struct{})
		e.before("f1", func() { <-gate })
		done := make(chan stickerbot.BatchResult, 2)
		for range 2 {
			go func() { done <- e.add(t.Context(), 2) }()
			synctest.Wait()
		}

		third := e.add(t.Context(), 2)
		require.ErrorIs(t, third.Halt, stickerbot.ErrBatchQueue)
		require.Equal(t, "--", outcomes(third), "all of it may be tried again")

		require.Equal(t, []string{"f1"}, e.conv.Rendered(), "one batch at a time")
		close(gate)
		for range 2 {
			require.Equal(t, "AA", outcomes(<-done))
		}
		require.Equal(t, []string{"f1", "f2", "f1", "f2"}, e.conv.Rendered())
		require.Equal(t, "AA", outcomes(e.add(t.Context(), 2)), "the line is free again")
	})
}

func TestAddBatchWaitingForItsTurn(t *testing.T) {
	tests := []struct {
		name  string
		after time.Duration // the user stops the second batch then; 0: never
		took  time.Duration
		halt  error
	}{
		{"stopped", time.Second, time.Second, stickerbot.ErrBatchStopped},
		{"out of time", 0, 75 * time.Second, stickerbot.ErrBatchTime},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newBatchEnv()
				gate := make(chan struct{})
				e.before("f1", func() { <-gate })
				first := make(chan stickerbot.BatchResult, 1)
				go func() { first <- e.add(t.Context(), 1) }()
				synctest.Wait()

				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				next, stop := context.WithCancel(ctx)
				defer stop()
				if tt.after > 0 {
					time.AfterFunc(tt.after, stop)
				}
				start := time.Now()
				res := e.svc.AddBatch(ctx, next, alice, batchOf(2), func(int) { t.Error("started") })
				require.ErrorIs(t, res.Halt, tt.halt)
				require.Equal(t, "--", outcomes(res))
				require.Equal(t, tt.took, time.Since(start))
				close(gate)
				require.Equal(t, "A", outcomes(<-first))
			})
		})
	}
}

// The media slot is free between two images, so a batch does not make others
// wait for all of it.
func TestAddBatchesOfTwoUsersAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBatchEnv()
		users := []stickerbot.User{alice, {ID: "user-2", TgID: 202}}
		batches := []stickerbot.Batch{batchOf(5), {Files: []string{"g1", "g2", "g3", "g4", "g5"}, Emoji: smile}}
		for _, b := range batches {
			for _, f := range b.Files {
				e.before(f, func() { time.Sleep(time.Second) }) // so that the other one is waiting by the end
			}
		}
		res := make([]stickerbot.BatchResult, 2)
		parallel(2, func(i int) {
			res[i] = e.svc.AddBatch(t.Context(), t.Context(), users[i], batches[i], func(int) {})
		})
		for i := range res {
			require.NoError(t, res[i].Halt)
			require.Equal(t, "AAAAA", outcomes(res[i]))
		}
		require.Equal(t, []int{5, 5}, e.sets.Sizes())
		rendered := e.conv.Rendered()
		for i := range rendered[1:] {
			require.NotEqual(t, rendered[i][0], rendered[i+1][0], "in turns: %v", rendered)
		}
	})
}

func TestDeleteDataWaitsForTheBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBatchEnv()
		gate := make(chan struct{})
		e.before("f2", func() { <-gate })
		next, stop := context.WithCancel(t.Context())
		batch := make(chan stickerbot.BatchResult, 1)
		go func() { batch <- e.svc.AddBatch(t.Context(), next, alice, batchOf(4), func(int) {}) }()
		synctest.Wait()
		stop()
		deleted := make(chan error, 1)
		go func() { deleted <- e.svc.DeleteData(t.Context(), alice, stickerbot.Losses{}) }()
		synctest.Wait()
		require.Empty(t, deleted, "an image is being added")

		close(gate)
		require.Equal(t, "AA--", outcomes(<-batch))
		require.NoError(t, <-deleted)
		require.Empty(t, e.repo.Live(alice.ID), "nothing is stored after the deletion")
	})
}

// The batch spends the user's media budget image by image: the third album of
// ten in a row runs out of it, and the rest is added once it refills.
func TestAddBatchAndTheMediaBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBatchEnv()
		e.svc = stickerbot.NewService(stickerbot.Ports{
			Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: e.conv, Sets: e.sets,
			Payments: e.pay, Feedback: e.repo, Media: admission.New(1, nil, time.Now),
		}, bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})

		for range 2 {
			require.Equal(t, "AAAAAAAAAA", outcomes(e.add(t.Context(), 10)))
		}
		res := e.add(t.Context(), 10)
		require.Equal(t, "AAAA------", outcomes(res))
		require.ErrorIs(t, res.Halt, admission.ErrRate)

		time.Sleep(time.Minute)
		require.Equal(t, "AAAAAA", outcomes(e.add(t.Context(), 6)))
		require.Equal(t, []int{30}, e.sets.Sizes())
	})
}

// Waiting for a busy slot takes nothing from the user's budget: after three
// refused tries it is as full as after one image.
func TestAddBatchWaitsForFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBatchEnv()
		e.svc = stickerbot.NewService(stickerbot.Ports{
			Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: e.conv, Sets: e.sets,
			Payments: e.pay, Feedback: e.repo, Media: admission.New(1, nil, time.Now),
		}, bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})
		e.fails("f1", admission.ErrBusy, admission.ErrBusy, admission.ErrBusy)
		require.Equal(t, "A", outcomes(e.add(t.Context(), 1)))

		const burst = 24
		res := e.add(t.Context(), burst)
		require.ErrorIs(t, res.Halt, admission.ErrRate)
		require.Equal(t, burst-1, res.Count(stickerbot.BatchAdded))
	})
}
