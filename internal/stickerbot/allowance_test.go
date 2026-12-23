package stickerbot_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// steps runs its parts in order.
func steps(parts ...func(*testing.T, *env)) func(*testing.T, *env) {
	return func(t *testing.T, e *env) {
		for _, part := range parts {
			part(t, e)
		}
	}
}

// mosaics makes n of alice's mosaics, whatever pays for them.
func mosaics(n int) func(*testing.T, *env) {
	return func(t *testing.T, e *env) {
		for range n {
			_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UsePaid)
			require.NoError(t, err)
		}
	}
}

// bought records alice's purchase of n mosaics.
func bought(charge string, n int) func(*testing.T, *env) {
	return func(t *testing.T, e *env) {
		_, err := e.repo.AddPayment(t.Context(), stickerbot.Payment{
			User: alice.ID, TgUserID: alice.TgID, ChargeID: charge, Units: n,
		}, 0, e.clock())
		require.NoError(t, err)
	}
}

func refunded(charge string) func(*testing.T, *env) {
	return func(t *testing.T, e *env) {
		_, err := e.svc.RecordRefund(t.Context(), charge, alice.TgID)
		require.NoError(t, err)
	}
}

// later moves the clock.
func later(d time.Duration) func(*testing.T, *env) {
	return func(_ *testing.T, e *env) { e.advance(d) }
}

// legacyMosaics stores n mosaics from before attempts were recorded.
func legacyMosaics(n int) func(*testing.T, *env) {
	return func(_ *testing.T, e *env) {
		for range n {
			e.repo.SeedMosaic(alice.ID, e.clock())
		}
	}
}

func deletedMosaics(t *testing.T, e *env) {
	for _, p := range e.repo.Live(alice.ID) {
		_, err := e.svc.DeletePack(t.Context(), alice, p.ID)
		require.NoError(t, err)
	}
}

// failed tries to make a mosaic while creating its set fails with err.
func failed(err error) func(*testing.T, *env) {
	return func(t *testing.T, e *env) {
		e.sets.Fail("Create", err)
		_, got := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UsePaid)
		require.ErrorIs(t, got, err)
		e.sets.Fail("Create", nil)
	}
}

// What the next mosaic takes: Pro, then a free one, then the oldest purchase,
// and the last only if the user was told so.
func TestMosaicTakes(t *testing.T) {
	t.Parallel()
	const all = stickerbot.FreeMosaics
	tests := []struct {
		name   string
		setup  func(*testing.T, *env)
		shown  stickerbot.UseSource // free if empty
		plan   stickerbot.ProStatus // before it, but Until
		want   stickerbot.UseSource
		charge string // of the purchase it takes from
		err    error
	}{
		{name: "a free one", plan: stickerbot.ProStatus{FreeLeft: all}, want: stickerbot.UseFree},
		{name: "none left", setup: mosaics(all), err: stickerbot.ErrMosaicLimit},
		{
			name:  "a month later, to the moment, they still count",
			setup: steps(mosaics(all), later(stickerbot.FreeWindow)), err: stickerbot.ErrMosaicLimit,
		},
		{
			name:  "past the month they are free again",
			setup: steps(mosaics(all), later(stickerbot.FreeWindow+1)),
			plan:  stickerbot.ProStatus{FreeLeft: all}, want: stickerbot.UseFree,
		},
		{
			name:  "the window slides one by one",
			setup: steps(mosaics(1), later(day), mosaics(all-1), later(stickerbot.FreeWindow)),
			plan:  stickerbot.ProStatus{FreeLeft: 1}, want: stickerbot.UseFree,
		},
		{name: "deleted ones count", setup: steps(mosaics(all), deletedMosaics), err: stickerbot.ErrMosaicLimit},
		{name: "legacy ones count as free", setup: legacyMosaics(all), err: stickerbot.ErrMosaicLimit},
		{
			name:  "legacy ones leave the window too",
			setup: steps(legacyMosaics(all), later(stickerbot.FreeWindow+1)),
			plan:  stickerbot.ProStatus{FreeLeft: all}, want: stickerbot.UseFree,
		},
		{
			name:  "legacy and recorded ones add up",
			setup: steps(legacyMosaics(1), mosaics(1)),
			plan:  stickerbot.ProStatus{FreeLeft: all - 2}, want: stickerbot.UseFree,
		},
		{
			name:  "Pro first",
			setup: steps(bought("a", 1), paidBy(alice, "pro")),
			plan:  stickerbot.ProStatus{FreeLeft: -1, PaidLeft: 1}, want: stickerbot.UsePro,
		},
		{
			name:  "Pro instead of the purchase shown",
			setup: steps(mosaics(all), bought("a", 1), paidBy(alice, "pro")), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{FreeLeft: -1, PaidLeft: 1}, want: stickerbot.UsePro,
		},
		{
			name:  "ones made with Pro leave the free ones alone",
			setup: steps(paidBy(alice, "pro"), mosaics(all+2), later(stickerbot.ProPeriod)),
			plan:  stickerbot.ProStatus{FreeLeft: all}, want: stickerbot.UseFree,
		},
		{
			name:  "a free one before a purchase, even the purchase shown",
			setup: bought("a", 5), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{FreeLeft: all, PaidLeft: 5}, want: stickerbot.UseFree,
		},
		{
			name:  "the oldest purchase",
			setup: steps(mosaics(all), bought("b", 5), bought("a", 1)), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 6}, want: stickerbot.UsePaid, charge: "b",
		},
		{
			name:  "the next one once it is used up",
			setup: steps(mosaics(all), bought("b", 2), bought("a", 1), mosaics(2)), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 1}, want: stickerbot.UsePaid, charge: "a",
		},
		{
			name:  "a refunded one is over, what it paid for is not taken from the next",
			setup: steps(mosaics(all), bought("a", 5), bought("b", 2), mosaics(1), refunded("a")), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 2}, want: stickerbot.UsePaid, charge: "b",
		},
		{
			name:  "purchases used up",
			setup: steps(mosaics(all), bought("a", 1), mosaics(1)), shown: stickerbot.UsePaid, err: stickerbot.ErrMosaicLimit,
		},
		{
			name:  "a purchase not shown is not spent",
			setup: steps(mosaics(all), bought("a", 5)),
			plan:  stickerbot.ProStatus{PaidLeft: 5}, err: stickerbot.ErrPaidNotShown,
		},
		{
			name:  "a refused one gives back what it took",
			setup: steps(mosaics(all), bought("a", 1), failed(stickerbot.ErrRejected)), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 1}, want: stickerbot.UsePaid, charge: "a",
		},
		{
			name:  "one with an unknown outcome holds it",
			setup: steps(mosaics(all), bought("a", 2), failed(context.DeadlineExceeded)), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 1, Pending: 1}, want: stickerbot.UsePaid, charge: "a",
		},
		{
			name:  "deleted data: a new user without the purchases",
			setup: steps(mosaics(1), bought("a", 5), deletedData),
			plan:  stickerbot.ProStatus{FreeLeft: all}, want: stickerbot.UseFree,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			if tt.setup != nil {
				tt.setup(t, e)
			}
			if tt.shown == "" {
				tt.shown = stickerbot.UseFree
			}
			plan, err := e.svc.Status(t.Context(), alice)
			require.NoError(t, err)
			require.Equal(t, tt.plan.FreeLeft == -1, !plan.Until.IsZero())
			plan.Until = time.Time{}
			require.Equal(t, tt.plan, plan)
			downloads, made := e.files.Count("Download"), len(e.repo.Uses(alice.ID))

			_, err = e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, tt.shown)

			require.ErrorIs(t, err, tt.err)
			uses := e.repo.Uses(alice.ID)
			if tt.err != nil {
				require.Len(t, uses, made, "nothing is reserved")
				require.Equal(t, downloads, e.files.Count("Download"), "refused before the download")
				return
			}
			require.Len(t, uses, made+1)
			require.Equal(t, tt.want, uses[made].Source)
			require.Equal(t, tt.charge, uses[made].ChargeID)
		})
	}
}

// What pays is decided when the mosaic is reserved: the plan may have changed in
// another process while the picture was cut.
func TestMosaicTakesTheLatest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(*testing.T, *env)
		err   error
	}{
		{name: "no free ones left by then", err: stickerbot.ErrMosaicLimit},
		{name: "only a purchase left by then", setup: bought("a", 1), err: stickerbot.ErrPaidNotShown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			if tt.setup != nil {
				tt.setup(t, e)
			}
			gate := e.files.Block("Download")
			t.Cleanup(gate.Release)
			done := make(chan error, 1)
			go func() {
				_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
				done <- err
			}()
			gate.RequireEntered(t)
			legacyMosaics(stickerbot.FreeMosaics)(t, e)
			gate.Release()

			require.ErrorIs(t, stickerbottest.RequireReturn(t, done), tt.err)
			require.Empty(t, e.repo.Uses(alice.ID))
			require.Zero(t, e.sets.Count("Create"))
		})
	}
}
