package stickerbot_test

import (
	"context"
	"slices"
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

// refundedA returns the Stars of alice's charge "a".
func refundedA(t *testing.T, e *env) {
	_, err := e.svc.RecordRefund(t.Context(), "a", alice.TgID)
	require.NoError(t, err)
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

// What the next mosaic takes: Pro, then a free one, then the oldest purchase, and
// never something dearer than the user was told.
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
			setup: steps(mosaics(all), bought("a", 5), bought("b", 2), mosaics(1), refundedA), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 2}, want: stickerbot.UsePaid, charge: "b",
		},
		{
			name:  "a charge delivered twice is one purchase",
			setup: steps(mosaics(all), paidFive("a"), paidFive("a"), mosaics(4)), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 1}, want: stickerbot.UsePaid, charge: "a",
		},
		{
			name:  "a purchase refunded unused is over",
			setup: steps(mosaics(all), paidFive("a"), refundedA), shown: stickerbot.UsePaid, err: stickerbot.ErrMosaicLimit,
		},
		{
			name:  "a purchase waits out Pro",
			setup: steps(mosaics(all), paidFive("a"), paidBy(alice, "pro"), mosaics(2), later(stickerbot.ProPeriod)), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 5}, want: stickerbot.UsePaid, charge: "a",
		},
		{
			name:  "a purchase does not run out with time",
			setup: steps(paidFive("a"), later(100*stickerbot.FreeWindow), mosaics(all)), shown: stickerbot.UsePaid,
			plan: stickerbot.ProStatus{PaidLeft: 5}, want: stickerbot.UsePaid, charge: "a",
		},
		{
			name:  "deleted ones do not give a purchase back",
			setup: steps(mosaics(all), paidFive("a"), mosaics(5), deletedMosaics, later(day)), shown: stickerbot.UsePaid, err: stickerbot.ErrMosaicLimit,
		},
		{
			name:  "purchases used up",
			setup: steps(mosaics(all), bought("a", 1), mosaics(1)), shown: stickerbot.UsePaid, err: stickerbot.ErrMosaicLimit,
		},
		{
			name:  "a purchase not shown is not spent",
			setup: steps(mosaics(all), bought("a", 5)),
			plan:  stickerbot.ProStatus{PaidLeft: 5}, err: stickerbot.ErrTermsChanged,
		},
		{
			name: "a free one is not taken if Pro was shown", shown: stickerbot.UsePro,
			plan: stickerbot.ProStatus{FreeLeft: all}, err: stickerbot.ErrTermsChanged,
		},
		{
			name:  "nor is a purchase",
			setup: steps(mosaics(all), bought("a", 5)), shown: stickerbot.UsePro,
			plan: stickerbot.ProStatus{PaidLeft: 5}, err: stickerbot.ErrTermsChanged,
		},
		{
			name: "Pro shown, nothing left", setup: mosaics(all), shown: stickerbot.UsePro, err: stickerbot.ErrMosaicLimit,
		},
		{
			name: "Pro shown and still on", setup: paidBy(alice, "pro"), shown: stickerbot.UsePro,
			plan: stickerbot.ProStatus{FreeLeft: -1}, want: stickerbot.UsePro,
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
			setup: steps(mosaics(1), bought("a", 5), deletedData, registered),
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

// The rule in full: what is left against what was shown.
func TestChoose(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	const none, pro, free, paid = stickerbot.UseSource(""), stickerbot.UsePro, stickerbot.UseFree, stickerbot.UsePaid
	usedUp := stickerbot.Allowance{FreeUsed: stickerbot.FreeMosaics}
	withLot := usedUp
	withLot.Lots = []stickerbot.Lot{{ChargeID: "a", Left: 1}}
	tests := []struct {
		name    string
		left    stickerbot.Allowance
		takes   stickerbot.UseSource
		allowed []stickerbot.UseSource // what must have been shown for it
		err     error                  // otherwise
	}{
		{"Pro", stickerbot.Allowance{ProUntil: now.Add(time.Second)}, pro, []stickerbot.UseSource{pro, free, paid}, stickerbot.ErrTermsChanged},
		{"a free one", stickerbot.Allowance{ProUntil: now}, free, []stickerbot.UseSource{free, paid}, stickerbot.ErrTermsChanged},
		{"a purchase", withLot, paid, []stickerbot.UseSource{paid}, stickerbot.ErrTermsChanged},
		{"nothing", usedUp, none, nil, stickerbot.ErrMosaicLimit},
	}
	for _, tt := range tests {
		for _, shown := range []stickerbot.UseSource{none, pro, free, paid} {
			t.Run(tt.name+" left, shown: "+string(shown), func(t *testing.T) {
				t.Parallel()

				source, charge, err := tt.left.Choose(now, shown)

				if !slices.Contains(tt.allowed, shown) {
					require.ErrorIs(t, err, tt.err)
					require.Empty(t, source)
					return
				}
				require.NoError(t, err)
				require.Equal(t, tt.takes, source)
				require.Equal(t, tt.takes == paid, charge == "a")
			})
		}
	}
}

// What pays is decided when the mosaic is reserved: the plan may have changed in
// another process while the picture was cut.
func TestMosaicTakesTheLatest(t *testing.T) {
	t.Parallel()
	usedUp := legacyMosaics(stickerbot.FreeMosaics)
	// Pro that ends a second after the request begins.
	endingPro := steps(paidBy(alice, "pro"), later(stickerbot.ProPeriod-time.Second))
	tests := []struct {
		name   string
		setup  func(*testing.T, *env) // before the request
		during func(*testing.T, *env) // while the picture is downloaded
		shown  stickerbot.UseSource   // free if empty
		want   stickerbot.UseSource   // if it is made
		err    error
	}{
		{name: "no free ones left by then", during: usedUp, err: stickerbot.ErrMosaicLimit},
		{
			name: "only a purchase left by then", setup: bought("a", 1), during: usedUp,
			err: stickerbot.ErrTermsChanged,
		},
		{
			name: "the purchase shown is refunded by then", setup: steps(usedUp, bought("a", 1)),
			during: refundedA, shown: stickerbot.UsePaid, err: stickerbot.ErrMosaicLimit,
		},
		{name: "Pro bought by then", during: paidBy(alice, "pro"), want: stickerbot.UsePro},
		{
			name: "Pro shown is over by then", setup: endingPro, during: later(2 * time.Second),
			shown: stickerbot.UsePro, err: stickerbot.ErrTermsChanged,
		},
		{
			name: "Pro over by then, a free one shown", setup: endingPro, during: later(2 * time.Second),
			shown: stickerbot.UseFree, want: stickerbot.UseFree,
		},
		{
			name: "Pro shown is over by then and no free one", setup: steps(endingPro, usedUp), during: later(2 * time.Second),
			shown: stickerbot.UsePro, err: stickerbot.ErrMosaicLimit,
		},
		{
			name: "Pro shown is over by then and only a purchase left", setup: steps(endingPro, usedUp, bought("a", 1)),
			during: later(2 * time.Second), shown: stickerbot.UsePro, err: stickerbot.ErrTermsChanged,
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
			gate := e.files.Block("Download")
			t.Cleanup(gate.Release)
			done := make(chan error, 1)
			go func() {
				_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, tt.shown)
				done <- err
			}()
			gate.RequireEntered(t)
			tt.during(t, e)
			gate.Release()

			require.ErrorIs(t, stickerbottest.RequireReturn(t, done), tt.err)
			if tt.err != nil {
				require.Empty(t, e.repo.Uses(alice.ID))
				require.Zero(t, e.sets.Count("Create"))
				return
			}
			uses := e.repo.Uses(alice.ID)
			require.Len(t, uses, 1)
			require.Equal(t, tt.want, uses[0].Source)
		})
	}
}

// Two processes share the database but not the locks: both pass the early check,
// and the reservation gives the last mosaic to one.
func TestLastMosaicInTwoProcesses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(*testing.T, *env)
		shown stickerbot.UseSource
	}{
		{name: "the last free one", setup: mosaics(stickerbot.FreeMosaics - 1), shown: stickerbot.UseFree},
		{
			name: "the last paid one", setup: steps(legacyMosaics(stickerbot.FreeMosaics), bought("a", 1)),
			shown: stickerbot.UsePaid,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			tt.setup(t, e)
			made := len(e.repo.Live(alice.ID))
			gate := e.files.Block("Download")
			t.Cleanup(gate.Release)
			done := make(chan error, 2)
			for _, svc := range []*stickerbot.Service{e.svc, e.process(e.sets)} {
				go func() {
					_, err := svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, tt.shown)
					done <- err
				}()
				gate.RequireEntered(t)
			}
			gate.Release()

			first, second := stickerbottest.RequireReturn(t, done), stickerbottest.RequireReturn(t, done)
			if first != nil {
				first, second = second, first
			}
			require.NoError(t, first)
			require.ErrorIs(t, second, stickerbot.ErrMosaicLimit)
			require.Len(t, e.repo.Live(alice.ID), made+1)
			st, err := e.svc.Status(t.Context(), alice)
			require.NoError(t, err)
			require.Equal(t, stickerbot.ProStatus{}, st, "nothing left, nothing pending")
		})
	}
}

// process is another instance of the service over the same database: it shares
// none of the in-memory locks.
func (e *env) process(sets stickerbot.Sets) *stickerbot.Service {
	return stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{Script: e.files},
		Converter: stickerbottest.FakeConverter{W: 800, H: 600}, Sets: sets,
	}, bot, stickerbot.Titles{Mosaic: "Мозаика"}, stickerbot.WithClock(e.clock))
}
