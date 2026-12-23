package stickerbot_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// recoveryAge is past the age at which an attempt is taken for abandoned.
const recoveryAge = 15*time.Minute + 1

// abandoned leaves alice an attempt with a set in Telegram and no pack, as a
// process that died between the two does, and returns it as the recovery lists
// it.
func (e *env) abandoned(t *testing.T) stickerbot.StaleUse {
	t.Helper()
	e.repo.Fail("CreatePack", errors.New("the process died"))
	_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 3, Rows: 2}, stickerbot.UseFree)
	require.ErrorIs(t, err, stickerbot.ErrMosaicPending)
	e.repo.Fail("CreatePack", nil)
	e.advance(recoveryAge)
	uses, err := e.svc.StaleMosaics(t.Context(), stickerbot.StaleUse{})
	require.NoError(t, err)
	require.Len(t, uses, 1)
	require.Equal(t, alice, uses[0].User)
	return uses[0]
}

func TestRecoverMosaic(t *testing.T) {
	t.Parallel()
	limited := &stickerbot.RateLimitedError{RetryAfter: time.Minute}
	boom := errors.New("boom")
	const reserved, committed, released = stickerbottest.UseReserved, stickerbottest.UseCommitted, stickerbottest.UseReleased
	tests := []struct {
		name    string
		setup   func(t *testing.T, e *env, use stickerbot.StaleUse) // after the attempt was listed
		settled bool
		title   string // of the recovered pack
		count   int
		err     error
		status  stickerbottest.UseStatus // "" if the attempt is gone
	}{
		{name: "the set is there", settled: true, title: "Мозаика @" + bot, count: 6, status: committed},
		{
			name: "the user renamed the set and removed a tile",
			setup: func(t *testing.T, e *env, use stickerbot.StaleUse) {
				require.NoError(t, e.sets.SetTitle(t.Context(), use.Set, "Кот"))
				require.NoError(t, e.sets.DeleteSticker(t.Context(), e.sets.Set(use.Set).Stickers[0].FileID))
			},
			settled: true, title: "Кот", count: 5, status: committed,
		},
		{
			name: "the user added stickers to the set",
			setup: func(_ *testing.T, e *env, use stickerbot.StaleUse) {
				e.sets.Fill(use.Set, 4)
			},
			settled: true, title: "Мозаика @" + bot, count: 10, status: committed,
		},
		{
			name: "the user emptied the set, so Telegram dropped it",
			setup: func(t *testing.T, e *env, use stickerbot.StaleUse) {
				for _, st := range e.sets.Set(use.Set).Stickers {
					require.NoError(t, e.sets.DeleteSticker(t.Context(), st.FileID))
				}
			},
			settled: true, status: released,
		},
		{
			name: "no set: nothing is spent",
			setup: func(t *testing.T, e *env, use stickerbot.StaleUse) {
				require.NoError(t, e.sets.DeleteSet(t.Context(), use.Set))
			},
			settled: true, status: released,
		},
		{
			name:  "the set cannot be read",
			setup: func(_ *testing.T, e *env, _ stickerbot.StaleUse) { e.sets.Fail("Get", boom) },
			err:   boom, status: reserved,
		},
		{
			name:  "rate limited",
			setup: func(_ *testing.T, e *env, _ stickerbot.StaleUse) { e.sets.Fail("Get", limited) },
			err:   limited, status: reserved,
		},
		{
			name:  "the pack cannot be stored",
			setup: func(_ *testing.T, e *env, _ stickerbot.StaleUse) { e.repo.Fail("CreatePack", boom) },
			err:   boom, status: reserved,
		},
		{
			name: "the release fails",
			setup: func(t *testing.T, e *env, use stickerbot.StaleUse) {
				require.NoError(t, e.sets.DeleteSet(t.Context(), use.Set))
				e.repo.Fail("ReleaseUse", boom)
			},
			err: boom, status: reserved,
		},
		{
			name: "another process recovered it",
			setup: func(t *testing.T, e *env, use stickerbot.StaleUse) {
				res, err := e.svc.RecoverMosaic(t.Context(), use)
				require.NoError(t, err)
				require.True(t, res.Settled)
			},
			title: "Мозаика @" + bot, count: 6, status: committed,
		},
		{
			name: "another process released it",
			setup: func(t *testing.T, e *env, use stickerbot.StaleUse) {
				require.NoError(t, e.sets.DeleteSet(t.Context(), use.Set))
				changed, err := e.repo.ReleaseUse(t.Context(), use.ID)
				require.NoError(t, err)
				require.True(t, changed)
			},
			status: released,
		},
		{
			name:  "the user deleted their data",
			setup: func(t *testing.T, e *env, _ stickerbot.StaleUse) { deletedData(t, e) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			use := e.abandoned(t)
			if tt.setup != nil {
				tt.setup(t, e, use)
			}

			got, err := e.svc.RecoverMosaic(t.Context(), use)

			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.settled, got.Settled)
			live := e.repo.Live(alice.ID)
			if tt.count == 0 {
				require.Nil(t, got.Pack)
				require.Empty(t, live)
			} else {
				require.Len(t, live, 1)
				require.Equal(t, use.Set, live[0].Name)
				require.Equal(t, stickerbot.KindMosaic, live[0].Kind)
				require.Equal(t, tt.title, live[0].Title)
				require.Equal(t, tt.count, live[0].Count)
				require.Equal(t, use.Grid, live[0].Grid)
			}
			if tt.count > 0 && tt.settled {
				require.Equal(t, live[0], *got.Pack)
			}
			if tt.status == "" {
				require.Empty(t, e.repo.Uses(alice.ID))
				return
			}
			require.Equal(t, []stickerbottest.UseStatus{tt.status}, e.useStatuses())
			st, err := e.svc.Status(t.Context(), alice)
			require.NoError(t, err)
			spent := 1
			if tt.status == released {
				spent = 0
			}
			require.Equal(t, stickerbot.FreeMosaics-spent, st.FreeLeft)
		})
	}
}

// Two passes over one attempt, as in two processes: one settles it, and only
// that one tells the user.
func TestRecoverMosaicOnce(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	use := e.abandoned(t)
	results := make([]stickerbot.Recovery, 8)
	parallel(len(results), func(i int) {
		var err error
		results[i], err = e.svc.RecoverMosaic(t.Context(), use)
		require.NoError(t, err)
	})
	settled := 0
	for _, r := range results {
		if r.Settled {
			settled++
		}
	}
	require.Equal(t, 1, settled)
	require.Len(t, e.repo.Live(alice.ID), 1)
}

// unanswered makes attempts of alice's that Telegram never answered, gap apart.
func (e *env) unanswered(t *testing.T, n int, gap time.Duration) []stickerbot.UseID {
	t.Helper()
	bought("many", n+1)(t, e)
	e.sets.Fail("Create", errors.New("no answer"))
	var ids []stickerbot.UseID
	for i := range n {
		if i > 0 {
			e.advance(gap)
		}
		_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UsePaid)
		require.ErrorIs(t, err, stickerbot.ErrMosaicPending)
	}
	for _, u := range e.repo.Uses(alice.ID) {
		if u.Status == stickerbottest.UseReserved {
			ids = append(ids, u.ID)
		}
	}
	require.Len(t, ids, n)
	return ids
}

// stale lists the attempts a pass would take now.
func (e *env) stale(t *testing.T) []stickerbot.UseID {
	t.Helper()
	uses, err := e.svc.StaleMosaics(t.Context(), stickerbot.StaleUse{})
	require.NoError(t, err)
	var ids []stickerbot.UseID
	for _, u := range uses {
		ids = append(ids, u.ID)
	}
	return ids
}

// The pass leaves alone settled attempts and those a request may still be
// working on.
func TestStaleMosaics_age(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	mosaics(1)(t, e)
	ids := e.unanswered(t, 2, time.Second)

	e.advance(15*time.Minute - time.Second)
	require.Empty(t, e.stale(t), "the first is exactly 15 minutes old")
	e.advance(1)
	require.Equal(t, ids[:1], e.stale(t))
	e.advance(time.Second)
	require.Equal(t, ids, e.stale(t))
}

func TestStaleMosaics_oldestFirstByBatches(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ids := e.unanswered(t, 52, time.Minute) // a minute apart to stay within the media limits
	e.advance(time.Hour)
	require.Equal(t, ids[:50], e.stale(t))
	first, err := e.svc.StaleMosaics(t.Context(), stickerbot.StaleUse{})
	require.NoError(t, err)
	rest, err := e.svc.StaleMosaics(t.Context(), first[len(first)-1])
	require.NoError(t, err)
	require.Len(t, rest, 2)
	require.Equal(t, ids[50:], []stickerbot.UseID{rest[0].ID, rest[1].ID})
}

func TestPurgeEvents(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	fresh := stickerbottest.EventEntry{User: alice.ID, Name: "kept", At: e.clock().Add(-stickerbot.EventRetention)}
	e.repo.Events = []stickerbottest.EventEntry{
		{User: alice.ID, Name: "expired", At: fresh.At.Add(-1)}, fresh,
	}
	require.NoError(t, e.svc.PurgeEvents(t.Context()))
	require.Equal(t, []stickerbottest.EventEntry{fresh}, e.repo.Events)

	e.repo.Fail("DeleteEventsBefore", errors.New("db down"))
	require.Error(t, e.svc.PurgeEvents(t.Context()))
}

// pass recovers what is stale now and counts the attempts whose users would be
// told how they ended.
func (e *env) pass(t *testing.T, svc *stickerbot.Service) (told int) {
	t.Helper()
	var last stickerbot.StaleUse
	for {
		uses, err := svc.StaleMosaics(t.Context(), last)
		require.NoError(t, err)
		for _, use := range uses {
			res, err := svc.RecoverMosaic(t.Context(), use)
			if err == nil && res.Settled {
				told++
			}
		}
		if len(uses) < stickerbot.RecoveryBatch {
			return told
		}
		last = uses[len(uses)-1]
	}
}

// The recovery's own write may commit and lose its answer. The user still has to
// hear how their mosaic ended: they were promised a message.
func TestRecoverMosaicLostAnswer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		noSet  bool
		method string
	}{
		{name: "the pack is stored", method: "CreatePack"},
		{name: "the attempt is released", noSet: true, method: "ReleaseUse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			use := e.abandoned(t)
			if tt.noSet {
				require.NoError(t, e.sets.DeleteSet(t.Context(), use.Set))
			}
			e.repo.Lose(tt.method, context.DeadlineExceeded)
			told := e.pass(t, e.svc)
			e.repo.Lose(tt.method, nil)
			told += e.pass(t, e.svc)

			require.NotContains(t, e.useStatuses(), stickerbottest.UseReserved)
			require.Equal(t, 1, told)
		})
	}
}

// onlyReadable fails to read every set but one.
type onlyReadable struct {
	*stickerbottest.FakeSets
	name string
}

func (s onlyReadable) Get(ctx context.Context, name string) (stickerbot.Set, error) {
	if name != s.name {
		return stickerbot.Set{}, errors.New("unreadable for good")
	}
	return s.FakeSets.Get(ctx, name)
}

// A full batch of attempts that never become readable must not keep the newer
// ones from being settled.
func TestRecoveryIsNotStarvedByUnreadableSets(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ids := e.unanswered(t, 51, time.Minute)
	uses := e.repo.Uses(alice.ID)
	newest := uses[len(uses)-1]
	require.Equal(t, ids[50], newest.ID)
	svc := e.process(onlyReadable{e.sets, newest.Set})
	e.advance(time.Hour)

	for range 3 {
		e.pass(t, svc)
		e.advance(5 * time.Minute)
	}

	got := e.repo.Uses(alice.ID)
	require.Equal(t, stickerbottest.UseReleased, got[len(got)-1].Status, "it has no set and reads fine")
}

// An attempt old enough to look abandoned may still have its request running:
// the recovery waits for it and then finds nothing to do.
func TestRecoverMosaicWaitsForTheRequest(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	gate := e.sets.Block("Create")
	t.Cleanup(gate.Release)
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
		done <- err
	}()
	gate.RequireEntered(t)
	e.advance(recoveryAge)
	uses, err := e.svc.StaleMosaics(t.Context(), stickerbot.StaleUse{})
	require.NoError(t, err)
	require.Len(t, uses, 1)
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	_, err = e.svc.RecoverMosaic(short, uses[0])

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Zero(t, e.sets.Count("Get"), "the set is not looked at under the request's feet")
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, done))
	res, err := e.svc.RecoverMosaic(t.Context(), uses[0])
	require.NoError(t, err)
	require.False(t, res.Settled)
	require.Equal(t, []stickerbottest.UseStatus{stickerbottest.UseCommitted}, e.useStatuses())
	require.Len(t, e.repo.Live(alice.ID), 1)
}
