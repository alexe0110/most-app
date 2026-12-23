package stickerbot_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestPreviewMosaic(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	sized := stickerbottest.FakeConverter{W: 800, H: 600}
	landscape := stickerbot.MosaicPreview{
		Grids: stickerbot.Grids(800, 600), Width: 800, Height: 600, Takes: stickerbot.UseFree, FreeLeft: stickerbot.FreeMosaics,
	}
	with := func(p stickerbot.MosaicPreview, change func(*stickerbot.MosaicPreview)) stickerbot.MosaicPreview {
		change(&p)
		return p
	}
	tests := []struct {
		name  string
		conv  stickerbottest.FakeConverter
		setup func(t *testing.T, e *env)
		in    stickerbot.MosaicChoice
		want  stickerbot.MosaicPreview
		err   error
	}{
		{
			name: "the first: about 18 tiles", conv: sized,
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid, p.CropLoss = []byte("mosaic:5x4:photo"), stickerbot.Grid{Cols: 5, Rows: 4}, 6
			}),
		},
		{
			name: "with transparent places", conv: stickerbottest.FakeConverter{W: 800, H: 600, Transparent: true},
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid, p.CropLoss = []byte("mosaic:5x4:photo"), stickerbot.Grid{Cols: 5, Rows: 4}, 6
				p.Transparent = true
			}),
		},
		{
			name: "another grid", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 8, Rows: 6}},
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid = []byte("mosaic:8x6:photo"), stickerbot.Grid{Cols: 8, Rows: 6}
			}),
		},
		{
			name: "a known size is not read again", conv: stickerbottest.FakeConverter{},
			in: stickerbot.MosaicChoice{Width: 3000, Height: 100},
			want: stickerbot.MosaicPreview{
				PNG: []byte("mosaic:10x1:photo"), Grid: stickerbot.Grid{Cols: 10, Rows: 1}, Grids: []stickerbot.Grid{{Cols: 10, Rows: 1}},
				Width: 3000, Height: 100, CropLoss: 67, Takes: stickerbot.UseFree, FreeLeft: stickerbot.FreeMosaics,
			},
		},
		{
			name: "no free mosaics left", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 3, Rows: 2}},
			setup: func(t *testing.T, e *env) { e.makeMosaics(t, stickerbot.FreeMosaics) },
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid, p.CropLoss = []byte("mosaic:3x2:photo"), stickerbot.Grid{Cols: 3, Rows: 2}, 11
				p.Takes, p.FreeLeft = "", 0
			}),
		},
		{
			name: "a purchased one", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 8, Rows: 6}},
			setup: steps(mosaics(stickerbot.FreeMosaics), paidFive("ch")),
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid = []byte("mosaic:8x6:photo"), stickerbot.Grid{Cols: 8, Rows: 6}
				p.Takes, p.FreeLeft, p.PaidLeft = stickerbot.UsePaid, 0, 5
			}),
		},
		{
			name: "pro", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 8, Rows: 6}},
			setup: steps(paidBy(alice, "ch"), paidFive("five")),
			want: with(landscape, func(p *stickerbot.MosaicPreview) {
				p.PNG, p.Grid = []byte("mosaic:8x6:photo"), stickerbot.Grid{Cols: 8, Rows: 6}
				p.Takes, p.FreeLeft, p.PaidLeft = stickerbot.UsePro, -1, 5
			}),
		},
		{name: "a grid out of bounds", conv: sized, in: stickerbot.MosaicChoice{Grid: stickerbot.Grid{Cols: 11, Rows: 1}}, err: stickerbot.ErrBadGrid},
		{name: "no grid for the picture", err: stickerbot.ErrBadGrid},
		{name: "unreadable", conv: stickerbottest.FakeConverter{Err: boom}, err: boom},
		{name: "not downloaded", conv: sized, setup: func(_ *testing.T, e *env) { e.files.Fail("Download", boom) }, err: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(tt.conv)
			if tt.setup != nil {
				tt.setup(t, e)
			}
			downloads, calls := e.files.Count("Download"), e.sets.Calls()
			tt.in.FileID = "photo"
			for i := range 2 { // the slot is given back
				got, err := e.svc.PreviewMosaic(t.Context(), alice, tt.in)

				require.ErrorIs(t, err, tt.err)
				require.Equal(t, tt.want, got)
				require.Equal(t, downloads+i+1, e.files.Count("Download"), "one download a preview")
			}
			require.Equal(t, calls, e.sets.Calls(), "nothing is published")
		})
	}
}

// The preview names what is left once the picture is drawn: the user may have paid
// or got their Stars back meanwhile.
func TestPreviewMosaicTermsAreTheLatest(t *testing.T) {
	t.Parallel()
	usedUp := legacyMosaics(stickerbot.FreeMosaics)
	tests := []struct {
		name   string
		setup  func(*testing.T, *env)
		during func(*testing.T, *env) // while the picture is downloaded
		takes  stickerbot.UseSource
		paid   int
	}{
		{name: "mosaics bought", setup: usedUp, during: paidFive("a"), takes: stickerbot.UsePaid, paid: 5},
		{name: "Pro bought", setup: usedUp, during: paidBy(alice, "pro"), takes: stickerbot.UsePro},
		{name: "a purchase refunded", setup: steps(usedUp, paidFive("a")), during: refundedA},
		{
			name:  "Pro over",
			setup: steps(paidBy(alice, "pro"), later(stickerbot.ProPeriod-time.Second)), during: later(time.Second), takes: stickerbot.UseFree,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			tt.setup(t, e)
			gate := e.files.Block("Download")
			t.Cleanup(gate.Release)
			var got stickerbot.MosaicPreview
			done := make(chan error, 1)
			go func() {
				var err error
				got, err = e.svc.PreviewMosaic(t.Context(), alice, stickerbot.MosaicChoice{FileID: "p"})
				done <- err
			}()
			gate.RequireEntered(t)
			tt.during(t, e)
			gate.Release()

			require.NoError(t, stickerbottest.RequireReturn(t, done))
			require.Equal(t, tt.takes, got.Takes)
			require.Equal(t, tt.paid, got.PaidLeft)
		})
	}
}

// makeMosaics uses up n of alice's mosaics.
func (e *env) makeMosaics(t *testing.T, n int) {
	t.Helper()
	for range n {
		_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
		require.NoError(t, err)
	}
}

// Looking at previews does not use up the free mosaics.
func TestPreviewMosaicIsFree(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	for _, g := range stickerbot.Grids(800, 600) {
		_, err := e.svc.PreviewMosaic(t.Context(), alice, stickerbot.MosaicChoice{FileID: "p", Grid: g})
		require.NoError(t, err)
	}
	e.makeMosaics(t, stickerbot.FreeMosaics)
}

func TestMakeMosaic(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()

	g := stickerbot.Grid{Cols: 5, Rows: 4}
	m, err := e.svc.MakeMosaic(ctx, alice, "photo", g, stickerbot.UseFree)
	require.NoError(t, err)
	require.Equal(t, stickerbot.KindMosaic, m.Pack.Kind)
	require.Equal(t, g, m.Pack.Grid)
	require.Equal(t, 1, e.files.Count("Download"))
	require.Equal(t, g.Tiles(), m.Pack.Count)
	require.Len(t, m.EmojiIDs, g.Tiles())
	require.Equal(t, "Мозаика @"+bot, m.Pack.Title)
	require.Contains(t, m.Pack.Link(), "https://t.me/addemoji/")
	set := e.sets.Set(m.Pack.Name)
	require.Equal(t, stickerbot.KindMosaic, set.Kind)
	require.Equal(t, []string{stickerbot.MosaicEmoji}, set.Emoji[0])

	// A mosaic never becomes the current sticker pack.
	_, err = e.repo.CurrentPack(ctx, alice.ID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)
}

func TestMosaicPro(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	_, err := e.svc.CompletePayment(ctx, proPayment(alice, "ch"))
	require.NoError(t, err)
	g := stickerbot.Grid{Cols: 2, Rows: 2}
	for range stickerbot.FreeMosaics + 2 {
		m, err := e.svc.MakeMosaic(ctx, alice, "p", g, stickerbot.UseFree)
		require.NoError(t, err)
		require.Equal(t, "Мозаика", m.Pack.Title)
	}
}

func TestMosaicBadInput(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	_, err := e.svc.MakeMosaic(context.Background(), alice, "p", stickerbot.Grid{Cols: 11, Rows: 1}, stickerbot.UseFree)
	require.ErrorIs(t, err, stickerbot.ErrBadGrid)
}

func TestMosaicWithoutEmojiIDs(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	e.sets.Fail("Get", context.DeadlineExceeded)
	m, err := e.svc.MakeMosaic(context.Background(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
	require.NoError(t, err, "the set exists; only the message can't be assembled")
	require.Nil(t, m.EmojiIDs)
}

// Whatever Telegram and the database answer, a set is left without a pack only
// while the attempt that made it is recorded, and a mosaic not made costs nothing.
func TestMakeMosaicSettlesTheSet(t *testing.T) {
	t.Parallel()
	g := stickerbot.Grid{Cols: 2, Rows: 1}
	boom := errors.New("boom")
	const reserved, committed, released = stickerbottest.UseReserved, stickerbottest.UseCommitted, stickerbottest.UseReleased
	tests := []struct {
		name    string
		setup   func(e *env)
		want    error
		creates int
		sets    []int                      // tiles in each set in Telegram
		uses    []stickerbottest.UseStatus // of the attempts, oldest first
		left    int                        // free mosaics
	}{
		{
			name:    "telegram created but the answer was lost",
			setup:   func(e *env) { e.sets.Lose("Create", context.DeadlineExceeded) },
			creates: 1, sets: []int{2}, uses: []stickerbottest.UseStatus{committed}, left: 2,
		},
		{
			name:    "mosaic stored but the answer was lost",
			setup:   func(e *env) { e.repo.Lose("CreatePack", context.DeadlineExceeded) },
			creates: 1, sets: []int{2}, uses: []stickerbottest.UseStatus{committed}, left: 2,
		},
		{
			name:  "mosaic not stored after telegram created",
			setup: func(e *env) { e.repo.Fail("CreatePack", context.DeadlineExceeded) },
			want:  stickerbot.ErrMosaicPending, creates: 1,
			sets: []int{2}, uses: []stickerbottest.UseStatus{reserved}, left: 2,
		},
		{
			name: "the database is down after telegram created",
			setup: func(e *env) {
				e.repo.Fail("CreatePack", boom)
				e.repo.Fail("PackByName", boom)
			},
			want: stickerbot.ErrMosaicPending, creates: 1,
			sets: []int{2}, uses: []stickerbottest.UseStatus{reserved}, left: 2,
		},
		{
			name: "telegram created, the answer was lost and the set cannot be read",
			setup: func(e *env) {
				e.sets.Lose("Create", context.DeadlineExceeded)
				e.sets.Fail("Get", errors.New("telegram is down"))
			},
			want: stickerbot.ErrMosaicPending, creates: 1,
			sets: []int{2}, uses: []stickerbottest.UseStatus{reserved}, left: 2,
		},
		{
			name:  "no answer and no set yet: the request may still land",
			setup: func(e *env) { e.sets.Fail("Create", context.DeadlineExceeded) },
			want:  stickerbot.ErrMosaicPending, creates: 1, uses: []stickerbottest.UseStatus{reserved}, left: 2,
		},
		{
			name:  "telegram refused",
			setup: func(e *env) { e.sets.Fail("Create", stickerbot.ErrRejected) },
			want:  stickerbot.ErrRejected, creates: 1, uses: []stickerbottest.UseStatus{released}, left: 3,
		},
		{
			name: "telegram refused and the release failed: left to the recovery",
			setup: func(e *env) {
				e.sets.Fail("Create", stickerbot.ErrRejected)
				e.repo.Fail("ReleaseUse", boom)
			},
			want: stickerbot.ErrRejected, creates: 1, uses: []stickerbottest.UseStatus{reserved}, left: 2,
		},
		{
			name:    "a taken name costs nothing",
			setup:   func(e *env) { e.sets.TakeNext = 1 },
			creates: 2, sets: []int{2}, uses: []stickerbottest.UseStatus{released, committed}, left: 2,
		},
		{
			name:  "every name taken",
			setup: func(e *env) { e.sets.TakeNext = 3 },
			want:  stickerbot.ErrNameTaken, creates: 3,
			uses: []stickerbottest.UseStatus{released, released, released}, left: 3,
		},
		{
			name:  "reserved but the answer was lost: telegram is not asked",
			setup: func(e *env) { e.repo.Lose("ReserveUse", context.DeadlineExceeded) },
			want:  context.DeadlineExceeded, uses: []stickerbottest.UseStatus{released}, left: 3,
		},
		{
			name:  "rate limited: nothing was made",
			setup: func(e *env) { e.sets.Fail("Create", &stickerbot.RateLimitedError{}) },
			want:  &stickerbot.RateLimitedError{}, creates: 1, uses: []stickerbottest.UseStatus{released}, left: 3,
		},
		{
			name: "reserved, the answer and the release both lost their way: left to the recovery",
			setup: func(e *env) {
				e.repo.Lose("ReserveUse", context.DeadlineExceeded)
				e.repo.Fail("ReleaseUse", boom)
			},
			want: context.DeadlineExceeded, uses: []stickerbottest.UseStatus{reserved}, left: 2,
		},
		{
			name:  "not reserved",
			setup: func(e *env) { e.repo.Fail("ReserveUse", boom) },
			want:  boom, left: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			tt.setup(e)

			m, err := e.svc.MakeMosaic(t.Context(), alice, "p", g, stickerbot.UseFree)

			var limited *stickerbot.RateLimitedError
			if errors.As(tt.want, &limited) {
				require.ErrorAs(t, err, &limited)
			} else {
				require.ErrorIs(t, err, tt.want)
			}
			require.Equal(t, tt.creates, e.sets.Count("Create"))
			require.Equal(t, tt.sets, e.sets.Sizes())
			require.Zero(t, e.sets.Count("DeleteSet"))
			require.Equal(t, tt.uses, e.useStatuses())
			st, statusErr := e.svc.Status(t.Context(), alice)
			require.NoError(t, statusErr)
			require.Equal(t, tt.left, st.FreeLeft)
			require.Equal(t, slices.Contains(tt.uses, reserved), st.Pending == 1)
			e.requireRecovered(t)
			if tt.want != nil && !slices.Contains(tt.uses, reserved) {
				require.Empty(t, e.repo.Live(alice.ID))
				return
			}
			if tt.want != nil {
				return
			}
			require.Len(t, m.EmojiIDs, g.Tiles())
			require.Equal(t, []stickerbot.Pack{m.Pack}, e.repo.Live(alice.ID))
			uses := e.repo.Uses(alice.ID)
			require.Equal(t, m.Pack.ID, uses[len(uses)-1].Pack)
		})
	}
}

// requireRecovered lets the backends answer again and makes a recovery pass:
// after it nothing is pending, every set has its pack and only those are spent.
func (e *env) requireRecovered(t *testing.T) {
	t.Helper()
	for _, method := range []string{"Create", "Get"} {
		e.sets.Fail(method, nil)
		e.sets.Lose(method, nil)
	}
	for _, method := range []string{"ReserveUse", "ReleaseUse", "CreatePack", "PackByName"} {
		e.repo.Fail(method, nil)
		e.repo.Lose(method, nil)
	}
	e.advance(recoveryAge)
	uses, err := e.svc.StaleMosaics(t.Context(), stickerbot.StaleUse{})
	require.NoError(t, err)
	for _, use := range uses {
		_, err := e.svc.RecoverMosaic(t.Context(), use)
		require.NoError(t, err)
	}
	st, err := e.svc.Status(t.Context(), alice)
	require.NoError(t, err)
	made := len(e.sets.Sizes())
	require.Zero(t, st.Pending)
	require.Len(t, e.repo.Live(alice.ID), made)
	require.Equal(t, stickerbot.FreeMosaics-made, st.FreeLeft)
}

// The pack and the attempt were committed, the answer was lost and the lookup
// that follows failed too, as in one database outage. Nothing is left to recover,
// so no message will follow: the mosaic is among the user's packs, made and paid
// for once.
func TestPendingMosaicIsStoredAlready(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	e.repo.Lose("CreatePack", context.DeadlineExceeded)
	e.repo.Fail("PackByName", errors.New("db down"))

	_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)

	require.ErrorIs(t, err, stickerbot.ErrMosaicPending)
	requireMade := func() {
		t.Helper()
		page, err := e.svc.PackPage(t.Context(), alice, stickerbot.KindMosaic, 1)
		require.NoError(t, err)
		require.Len(t, page.Packs, 1)
		require.Equal(t, []string{page.Packs[0].Name}, e.sets.Names())
		require.Equal(t, []stickerbottest.UseStatus{stickerbottest.UseCommitted}, e.useStatuses())
		st, err := e.svc.Status(t.Context(), alice)
		require.NoError(t, err)
		require.Equal(t, stickerbot.ProStatus{FreeLeft: stickerbot.FreeMosaics - 1}, st)
	}
	requireMade()
	e.repo.Lose("CreatePack", nil)
	e.repo.Fail("PackByName", nil)
	e.advance(recoveryAge)
	require.Zero(t, e.pass(t, e.svc), "nobody is told anything")
	requireMade()
}

// useStatuses lists how alice's attempts stand, oldest first; nil if none.
func (e *env) useStatuses() []stickerbottest.UseStatus {
	var out []stickerbottest.UseStatus
	for _, u := range e.repo.Uses(alice.ID) {
		out = append(out, u.Status)
	}
	return out
}

// expiringRepo expires the request once the mosaic is reserved.
type expiringRepo struct {
	*stickerbottest.FakeRepo
	expire context.CancelFunc
}

func (r expiringRepo) ReserveUse(ctx context.Context, u stickerbot.NewUse) error {
	defer r.expire()
	return r.FakeRepo.ReserveUse(ctx, u)
}

// A request that expires before Telegram is asked gives back what it reserved.
func TestMakeMosaicNotSent(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx, cancel := context.WithCancel(t.Context())
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: expiringRepo{e.repo, cancel}, Files: stickerbottest.FakeFiles{Script: e.files},
		Converter: stickerbottest.FakeConverter{W: 800, H: 600}, Sets: e.sets,
	}, bot, stickerbot.Titles{Mosaic: "Мозаика"}, stickerbot.WithClock(e.clock))

	_, err := svc.MakeMosaic(ctx, alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)

	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, e.sets.Count("Create"))
	require.Equal(t, []stickerbottest.UseStatus{stickerbottest.UseReleased}, e.useStatuses())
}

// Another process deleted the user's data while the mosaic was being made: nobody
// is left to recover a set for, so it is deleted.
func TestMakeMosaicOfDeletedUser(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		early bool // before Telegram is asked for the set
		setup func(e *env)
		want  error
		sets  []int
	}{
		{name: "Telegram is not asked for a set", early: true, want: stickerbot.ErrUseGone},
		{name: "the set is deleted", want: stickerbot.ErrUseGone},
		{
			name:  "the set cannot be deleted",
			setup: func(e *env) { e.sets.Fail("DeleteSet", errors.New("telegram is down")) },
			want:  stickerbot.ErrOrphanSet, sets: []int{2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			if tt.setup != nil {
				tt.setup(e)
			}
			gate := e.sets.Block("Create")
			if tt.early {
				gate = e.files.Block("Download")
			}
			t.Cleanup(gate.Release)
			done := make(chan error, 1)
			go func() {
				_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
				done <- err
			}()
			gate.RequireEntered(t)
			require.NoError(t, e.repo.DeleteUserData(t.Context(), alice.ID))
			gate.Release()

			require.ErrorIs(t, stickerbottest.RequireReturn(t, done), tt.want)
			require.Equal(t, tt.sets, e.sets.Sizes())
			require.Empty(t, e.repo.PackNames())
		})
	}
}
