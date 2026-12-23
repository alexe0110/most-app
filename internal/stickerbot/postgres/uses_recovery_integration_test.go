//go:build integration

package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// A process died after Telegram made the set. Two others recover it from the
// database at once: the pack is stored once and one of them tells the user.
func TestRecoverMosaicInTwoProcesses(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	sets := stickerbottest.NewFakeSets()
	process := func() *stickerbot.Service {
		return stickerbot.NewService(stickerbot.Ports{
			Repo: f.repo, Files: stickerbottest.FakeFiles{Script: &stickerbottest.Script{}},
			Converter: stickerbottest.FakeConverter{}, Sets: sets,
		}, "@bot", stickerbot.Titles{Mosaic: "M"})
	}
	first, second := process(), process()
	for range 10 {
		u := f.user(t)
		use := f.reserve(t, u, time.Now().Add(-time.Hour))
		require.NoError(t, sets.Create(ctx, stickerbot.NewSet{
			User: 7, Name: use.Set, Kind: stickerbot.KindMosaic, Title: use.Title,
			Stickers: make([]stickerbot.InputSticker, 6),
		}))
		stale, err := first.StaleMosaics(ctx, stickerbot.StaleUse{})
		require.NoError(t, err)
		require.Len(t, stale, 1)
		var results [2]stickerbot.Recovery

		errs := race(t,
			func() (err error) { results[0], err = first.RecoverMosaic(ctx, stale[0]); return err },
			func() (err error) { results[1], err = second.RecoverMosaic(ctx, stale[0]); return err },
		)

		require.Equal(t, []error{nil, nil}, errs)
		require.NotEqual(t, results[0].Settled, results[1].Settled, "one tells the user")
		p, err := f.repo.PackByName(ctx, u, use.Set)
		require.NoError(t, err)
		require.Equal(t, 6, p.Count)
		a, err := f.repo.Allowance(ctx, u, time.Now())
		require.NoError(t, err)
		require.Equal(t, 1, a.FreeUsed)
		require.Zero(t, a.Pending)
	}
}
