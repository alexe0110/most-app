//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/postgres"
)

// newUse is an attempt of u made at at, ready to reserve.
func newUse(u stickerbot.UserID, shown stickerbot.UseSource, at time.Time) stickerbot.NewUse {
	id := uuid.NewString()
	return stickerbot.NewUse{
		ID: stickerbot.UseID(id), User: u, Shown: shown, Set: "e" + id + "_by_bot", Title: "M",
		Grid: stickerbot.Grid{Cols: 3, Rows: 2}, At: at,
	}
}

// packOf is the pack a finished attempt stores.
func packOf(use stickerbot.NewUse) stickerbot.NewPack {
	return stickerbot.NewPack{
		User: use.User, Kind: stickerbot.KindMosaic, Name: use.Set, Title: use.Title, Count: 6, Grid: use.Grid, Use: use.ID,
	}
}

// reserve records an attempt that must succeed.
func (f fixture) reserve(t *testing.T, u stickerbot.UserID, at time.Time) stickerbot.NewUse {
	t.Helper()
	use := newUse(u, stickerbot.UsePaid, at)
	require.NoError(t, f.repo.ReserveUse(t.Context(), use))
	return use
}

// buy records a purchase of units mosaics and returns its charge id.
func (f fixture) buy(t *testing.T, u stickerbot.UserID, units int) string {
	t.Helper()
	charge := "ch" + uuid.NewString()
	st, err := f.repo.AddPayment(t.Context(), stickerbot.Payment{
		User: u, TgUserID: 7, ChargeID: charge, Payload: "p", Amount: 49, Units: units,
	}, 0, time.Now())
	require.NoError(t, err)
	require.True(t, st.Added)
	return charge
}

// source reads what an attempt takes and from which purchase.
func source(t *testing.T, pool *pgxpool.Pool, id stickerbot.UseID) (from stickerbot.UseSource, charge string) {
	t.Helper()
	require.NoError(t, pool.QueryRow(t.Context(), `select m.source, coalesce(p.charge_id, '')
from stickers.mosaic_uses m left join stickers.payments p on p.id = m.payment_id where m.id = $1`, string(id)).Scan(&from, &charge))
	return from, charge
}

// The database picks what pays for a mosaic by the same rule as the fake the
// domain is tested with: Pro, free, the oldest purchase, never dearer than shown.
func TestReserveUse_source(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	now := time.Now().Truncate(time.Microsecond) // what Postgres keeps
	free := func(t *testing.T, u stickerbot.UserID, n int, at time.Time) {
		for range n {
			f.reserve(t, u, at)
		}
	}
	const all = stickerbot.FreeMosaics
	tests := []struct {
		name  string
		setup func(t *testing.T, u stickerbot.UserID) (charge string) // the purchase it must take from
		shown stickerbot.UseSource                                    // free if empty
		want  stickerbot.UseSource
		err   error
	}{
		{name: "a new user", want: stickerbot.UseFree},
		{
			name:  "free ones used up, settled or not",
			setup: func(t *testing.T, u stickerbot.UserID) string { free(t, u, all, now); return "" },
			err:   stickerbot.ErrMosaicLimit,
		},
		{
			name: "the first moment of the window still counts",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				free(t, u, all, now.Add(-stickerbot.FreeWindow))
				return ""
			},
			err: stickerbot.ErrMosaicLimit,
		},
		{
			name: "before the window",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				free(t, u, all, now.Add(-stickerbot.FreeWindow-time.Microsecond))
				return ""
			},
			want: stickerbot.UseFree,
		},
		{
			name: "released ones do not count",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				for range all {
					released, err := f.repo.ReleaseUse(ctx, f.reserve(t, u, now).ID)
					require.NoError(t, err)
					require.True(t, released)
				}
				return ""
			},
			want: stickerbot.UseFree,
		},
		{
			name: "a committed one counts once, deleted too; a pack without an attempt counts as free",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				for range all - 1 {
					p, err := f.repo.CreatePack(ctx, packOf(f.reserve(t, u, now)))
					require.NoError(t, err)
					require.NoError(t, f.repo.DeletePack(ctx, u, p.ID))
				}
				a, err := f.repo.Allowance(ctx, u, now)
				require.NoError(t, err)
				require.Equal(t, all-1, a.FreeUsed)
				legacy := packOf(newUse(u, "", now))
				legacy.Use = ""
				_, err = f.repo.CreatePack(ctx, legacy)
				require.NoError(t, err)
				return ""
			},
			err: stickerbot.ErrMosaicLimit,
		},
		{
			name: "Pro first; made with it, they do not count",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				f.buy(t, u, 5)
				_, err := f.repo.AddPayment(ctx, stickerbot.Payment{User: u, TgUserID: 7, ChargeID: uuid.NewString()}, time.Hour, now)
				require.NoError(t, err)
				free(t, u, all+1, now)
				a, err := f.repo.Allowance(ctx, u, now)
				require.NoError(t, err)
				require.Zero(t, a.FreeUsed)
				require.Equal(t, all+1, a.Pending)
				return ""
			},
			shown: stickerbot.UsePaid, want: stickerbot.UsePro,
		},
		{
			name:  "a free one before a purchase",
			setup: func(t *testing.T, u stickerbot.UserID) string { f.buy(t, u, 5); return "" },
			shown: stickerbot.UsePaid, want: stickerbot.UseFree,
		},
		{
			name: "a purchase not shown",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				free(t, u, all, now)
				f.buy(t, u, 5)
				return ""
			},
			err: stickerbot.ErrTermsChanged,
		},
		{name: "a free one, Pro shown", shown: stickerbot.UsePro, err: stickerbot.ErrTermsChanged},
		{
			name: "a purchase, Pro shown",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				free(t, u, all, now)
				f.buy(t, u, 5)
				return ""
			},
			shown: stickerbot.UsePro, err: stickerbot.ErrTermsChanged,
		},
		{
			name: "the oldest purchase with units left: one used up, one refunded, one of mosaics nobody took",
			setup: func(t *testing.T, u stickerbot.UserID) string {
				free(t, u, all, now)
				f.buy(t, u, 1)
				f.reserve(t, u, now)
				refunded := f.buy(t, u, 5)
				_, err := f.repo.RefundPayment(ctx, refunded, 7, now)
				require.NoError(t, err)
				want := f.buy(t, u, 2)
				f.buy(t, u, 9)
				a, err := f.repo.Allowance(ctx, u, now)
				require.NoError(t, err)
				require.Len(t, a.Lots, 2)
				require.Equal(t, stickerbot.Lot{ChargeID: want, Left: 2}, a.Lots[0])
				require.Equal(t, 9, a.Lots[1].Left)
				return want
			},
			shown: stickerbot.UsePaid, want: stickerbot.UsePaid,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, charge := f.user(t), ""
			if tt.setup != nil {
				charge = tt.setup(t, u)
			}
			if tt.shown == "" {
				tt.shown = stickerbot.UseFree
			}
			use := newUse(u, tt.shown, now)

			err := f.repo.ReserveUse(ctx, use)

			require.ErrorIs(t, err, tt.err)
			if tt.err != nil {
				var n int
				require.NoError(t, pool.QueryRow(ctx, `select count(*) from stickers.mosaic_uses where id = $1`, string(use.ID)).Scan(&n))
				require.Zero(t, n, "nothing is recorded")
				return
			}
			from, took := source(t, pool, use.ID)
			require.Equal(t, tt.want, from)
			require.Equal(t, charge, took)
		})
	}
}

func TestReserveUse_noUser(t *testing.T) {
	f := newFixture(t)
	err := f.repo.ReserveUse(t.Context(), newUse(stickerbot.UserID(uuid.NewString()), stickerbot.UseFree, time.Now()))
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

// A pack is stored only with its attempt committed, and only once.
func TestCreatePackCommitsTheUse(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	u, other := f.user(t), f.user(t)
	status := func(id stickerbot.UseID) (out string) {
		require.NoError(t, pool.QueryRow(ctx, `select status || case when settled_at is null then '' else ', settled' end
from stickers.mosaic_uses where id = $1`, string(id)).Scan(&out))
		return out
	}

	use := f.reserve(t, u, time.Now())
	require.Equal(t, "reserved", status(use.ID))
	p, err := f.repo.CreatePack(ctx, packOf(use))
	require.NoError(t, err)
	require.Equal(t, "committed, settled", status(use.ID))
	var pack string
	require.NoError(t, pool.QueryRow(ctx, `select pack_id::text from stickers.mosaic_uses where id = $1`, string(use.ID)).Scan(&pack))
	require.Equal(t, string(p.ID), pack)
	changed, err := f.repo.ReleaseUse(ctx, use.ID)
	require.NoError(t, err)
	require.False(t, changed, "a committed attempt stays so")

	_, err = f.repo.CreatePack(ctx, packOf(use))
	require.ErrorIs(t, err, stickerbot.ErrUseGone, "another pass settled it")

	taken := f.reserve(t, u, time.Now())
	pk := packOf(taken)
	pk.Name = p.Name
	_, err = f.repo.CreatePack(ctx, pk)
	require.Error(t, err)
	require.Equal(t, "reserved", status(taken.ID), "a failed store leaves the attempt to the recovery")

	foreign := packOf(taken)
	foreign.User = other
	_, err = f.repo.CreatePack(ctx, foreign)
	require.ErrorIs(t, err, stickerbot.ErrUseGone)

	changed, err = f.repo.ReleaseUse(ctx, taken.ID)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "released, settled", status(taken.ID))
	changed, err = f.repo.ReleaseUse(ctx, taken.ID)
	require.NoError(t, err)
	require.False(t, changed, "only the first release changes it")
	_, err = f.repo.CreatePack(ctx, packOf(taken))
	require.ErrorIs(t, err, stickerbot.ErrUseGone)
	_, err = f.repo.PackByName(ctx, u, taken.Set)
	require.ErrorIs(t, err, stickerbot.ErrNotFound, "nothing is stored without the attempt")
}

func TestStaleUses(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	tgID := newTgID()
	id, err := f.users.Ensure(ctx, tgID, "")
	require.NoError(t, err)
	u := stickerbot.UserID(id)
	old := time.Now().Add(-time.Hour).Truncate(time.Microsecond)
	third := f.reserve(t, u, old.Add(time.Minute))
	first, second := f.reserve(t, u, old), f.reserve(t, u, old)
	if first.ID > second.ID {
		first, second = second, first
	}
	edge := f.reserve(t, f.user(t), old.Add(2*time.Minute))
	settled := f.reserve(t, f.user(t), old)
	_, err = f.repo.ReleaseUse(ctx, settled.ID)
	require.NoError(t, err)

	want := make([]stickerbot.StaleUse, 0, 3)
	for _, use := range []stickerbot.NewUse{first, second, third} {
		want = append(want, stickerbot.StaleUse{
			ID: use.ID, User: stickerbot.User{ID: u, TgID: tgID}, Set: use.Set, Grid: use.Grid, At: use.At,
		})
	}
	tests := []struct {
		name  string
		after stickerbot.StaleUse
		limit int
		want  []stickerbot.StaleUse
	}{
		{"from the start", stickerbot.StaleUse{}, 10, want},
		{"a full page", stickerbot.StaleUse{}, 1, want[:1]},
		{"the next page, made at the same time", want[0], 1, want[1:2]},
		{"the rest", want[1], 10, want[2:]},
		{"nothing after the last", want[2], 10, []stickerbot.StaleUse{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := f.repo.StaleUses(ctx, edge.At, tt.after, tt.limit)
			require.NoError(t, err)
			for i := range got {
				got[i].At = got[i].At.Local() // the same moment, whatever zone the driver gives
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDeleteEventsBefore(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	u := f.user(t)
	edge := time.Now().Add(-stickerbot.EventRetention).Truncate(time.Microsecond)
	for name, at := range map[string]time.Time{"expired": edge.Add(-time.Microsecond), "kept": edge} {
		_, err := pool.Exec(ctx, `insert into stickers.events (user_id, name, created_at) values ($1::uuid, $2, $3)`, string(u), name, at)
		require.NoError(t, err)
	}
	require.NoError(t, f.repo.DeleteEventsBefore(ctx, edge))
	var left []string
	require.NoError(t, pool.QueryRow(ctx, `select array_agg(name) from stickers.events`).Scan(&left))
	require.Equal(t, []string{"kept"}, left)
}

// An event keeps only the props that are set, and may have no user.
func TestRecordEvent(t *testing.T) {
	pool := newPool(t)
	f := fixture{repo: postgres.NewRepo(pool), users: postgres.NewUsers(pool)}
	ctx := t.Context()
	u := f.user(t)
	tests := []struct {
		name  string
		event stickerbot.Event
		props string
	}{
		{"no props", stickerbot.Event{User: u, Name: stickerbot.EventMosaicOffered}, `{}`},
		{"an invoice", stickerbot.Event{User: u, Name: stickerbot.EventInvoiceSent, Props: stickerbot.EventProps{
			Entry: stickerbot.EntryLimit, Product: stickerbot.MosaicPackProduct,
		}}, `{"entry": "limit", "product": "mosaic5"}`},
		{"nobody's", stickerbot.Event{Name: stickerbot.EventCheckoutRejected, Props: stickerbot.EventProps{
			Reason: stickerbot.RejectStaleOffer,
		}}, `{"reason": "stale_offer"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, f.repo.RecordEvent(ctx, tt.event))

			var user, props string
			var at time.Time
			require.NoError(t, pool.QueryRow(ctx, `select coalesce(user_id::text, ''), props::text, created_at from stickers.events where name = $1`,
				string(tt.event.Name)).Scan(&user, &props, &at))
			require.Equal(t, string(tt.event.User), user)
			require.JSONEq(t, tt.props, props)
			require.WithinDuration(t, time.Now(), at, time.Minute)
		})
	}
	require.Error(t, f.repo.RecordEvent(ctx, stickerbot.Event{User: stickerbot.UserID(uuid.NewString()), Name: "e"}), "no such user")
}
