//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
)

// race runs the calls at once and returns their errors in order.
func race(t *testing.T, calls ...func() error) []error {
	t.Helper()
	start := make(chan struct{})
	done := make([]chan error, len(calls))
	for i, call := range calls {
		done[i] = make(chan error, 1)
		go func() {
			<-start
			done[i] <- call()
		}()
	}
	close(start)
	errs := make([]error, len(calls))
	for i := range done {
		errs[i] = <-done[i]
	}
	return errs
}

// Two processes reserve the last unit at once: one gets it.
func TestConcurrentReserveOfTheLastUnit(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tests := []struct {
		name string
		left func(t *testing.T, u stickerbot.UserID) // leaves one unit
	}{
		{"free", func(t *testing.T, u stickerbot.UserID) {
			for range stickerbot.FreeMosaics - 1 {
				f.reserve(t, u, time.Now())
			}
		}},
		{"paid", func(t *testing.T, u stickerbot.UserID) {
			for range stickerbot.FreeMosaics {
				f.reserve(t, u, time.Now())
			}
			f.buy(t, u, 1)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 10 {
				u := f.user(t)
				tt.left(t, u)
				reserve := func() error { return f.repo.ReserveUse(ctx, newUse(u, stickerbot.UsePaid, time.Now())) }

				errs := race(t, reserve, reserve)

				if errs[0] != nil {
					errs[0], errs[1] = errs[1], errs[0]
				}
				require.NoError(t, errs[0])
				require.ErrorIs(t, errs[1], stickerbot.ErrMosaicLimit)
			}
		})
	}
}

// A refund and a mosaic of the same purchase race: whichever is first, neither
// waits forever and nothing of a refunded purchase can be spent after it. A
// mosaic reserved before the refund is finished.
func TestConcurrentRefundAndReserve(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for range 10 {
		u := f.user(t)
		for range stickerbot.FreeMosaics {
			f.reserve(t, u, time.Now())
		}
		charge := f.buy(t, u, 2)
		use := newUse(u, stickerbot.UsePaid, time.Now())

		errs := race(t,
			func() error { return f.repo.ReserveUse(ctx, use) },
			func() error { _, err := f.repo.RefundPayment(ctx, charge, 7, time.Now()); return err },
			// A purchase of Pro meanwhile takes the settings row the refund takes.
			func() error {
				_, err := f.repo.AddPayment(ctx, stickerbot.Payment{User: u, TgUserID: 7, ChargeID: uuid.NewString()},
					time.Millisecond, time.Now().Add(-time.Hour))
				return err
			},
		)

		require.NoError(t, errs[1])
		require.NoError(t, errs[2])
		if errs[0] == nil {
			_, err := f.repo.CreatePack(ctx, packOf(use))
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, errs[0], stickerbot.ErrMosaicLimit)
		}
		a, err := f.repo.Allowance(ctx, u, time.Now())
		require.NoError(t, err)
		require.Empty(t, a.Lots)
		require.ErrorIs(t, f.repo.ReserveUse(ctx, newUse(u, stickerbot.UsePaid, time.Now())), stickerbot.ErrMosaicLimit)
	}
}

// The user's row is the first lock of whatever takes something from the user:
// while one holds it, the others wait. What only adds goes through.
func TestUserLock(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	u := f.user(t)
	charge := f.buy(t, u, 1)
	stored, released := f.reserve(t, u, time.Now()), f.reserve(t, u, time.Now())
	tests := []struct {
		name  string
		call  func(ctx context.Context) error
		waits bool
	}{
		{"reserve", func(ctx context.Context) error {
			return f.repo.ReserveUse(ctx, newUse(u, stickerbot.UsePaid, time.Now()))
		}, true},
		{"refund", func(ctx context.Context) error {
			_, err := f.repo.RefundPayment(ctx, charge, 7, time.Now())
			return err
		}, true},
		{"store a mosaic", func(ctx context.Context) error { _, err := f.repo.CreatePack(ctx, packOf(stored)); return err }, true},
		{"release", func(ctx context.Context) error { _, err := f.repo.ReleaseUse(ctx, released.ID); return err }, false},
		{"record a purchase", func(ctx context.Context) error {
			_, err := f.repo.AddPayment(ctx, stickerbot.Payment{User: u, TgUserID: 7, ChargeID: uuid.NewString(), Units: 5}, 0, time.Now())
			return err
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx, err := pool.Begin(t.Context())
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback(context.Background())) }()
			_, err = tx.Exec(t.Context(), `select id from stickers.users where id = $1::uuid for no key update`, string(u))
			require.NoError(t, err)
			// Long enough for a call that does not wait, short for one that does.
			budget := 5 * time.Second
			if tt.waits {
				budget = 300 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			defer cancel()

			err = tt.call(ctx)

			if tt.waits {
				require.ErrorIs(t, err, context.DeadlineExceeded)
				return
			}
			require.NoError(t, err)
		})
	}
}

// Deleting a user takes their attempts and events along, whatever pays for the
// attempts, and never deadlocks with a mosaic being stored.
func TestDeleteUserData_uses(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	other := f.user(t)
	kept := f.reserve(t, other, time.Now())
	for range 10 {
		u := f.user(t)
		for range stickerbot.FreeMosaics {
			_, err := f.repo.CreatePack(ctx, packOf(f.reserve(t, u, time.Now())))
			require.NoError(t, err)
		}
		charge := f.buy(t, u, 5)
		use, dropped := f.reserve(t, u, time.Now()), f.reserve(t, u, time.Now())
		_, err := pool.Exec(ctx, `insert into stickers.events (user_id, name) values ($1::uuid, 'e'), ($2::uuid, 'e')`, string(u), string(other))
		require.NoError(t, err)

		errs := race(t,
			func() error { return f.repo.DeleteUserData(ctx, u) },
			func() error { _, err := f.repo.CreatePack(ctx, packOf(use)); return err },
			func() error { _, err := f.repo.ReleaseUse(ctx, dropped.ID); return err },
		)

		require.NoError(t, errs[0])
		require.True(t, errs[1] == nil || errors.Is(errs[1], stickerbot.ErrUseGone), "%v", errs[1])
		require.NoError(t, errs[2])
		var left int
		require.NoError(t, pool.QueryRow(ctx, `select (select count(*) from stickers.mosaic_uses where user_id = $1::uuid)
     + (select count(*) from stickers.packs where user_id = $1::uuid)
     + (select count(*) from stickers.events where user_id = $1::uuid)`, string(u)).Scan(&left))
		require.Zero(t, left)
		p, err := f.repo.Payment(ctx, charge)
		require.NoError(t, err)
		require.Empty(t, p.User, "unlinked")
		require.Equal(t, 5, p.Units, "the purchase stays for a refund")
	}
	from, _ := source(t, pool, kept.ID)
	require.Equal(t, stickerbot.UseFree, from, "another user keeps theirs")
}
