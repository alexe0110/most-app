package stickerbot_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

func TestPacksCurrentAndDelete(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	first, err := e.svc.AddSticker(ctx, alice, pic("a"), smile)
	require.NoError(t, err)
	_, err = e.svc.StartNewPack(ctx, alice, "Второй")
	require.NoError(t, err)
	second, err := e.svc.AddSticker(ctx, alice, pic("b"), smile)
	require.NoError(t, err)
	m, err := e.svc.MakeMosaic(ctx, alice, "c", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
	require.NoError(t, err)

	page, err := e.svc.PackPage(ctx, alice, stickerbot.KindStickers, 1)
	require.NoError(t, err)
	require.Equal(t, second.Pack.ID, page.Current.ID)
	require.Equal(t, []stickerbot.PackID{first.Pack.ID}, ids(page.Packs))

	_, err = e.svc.MakeCurrent(ctx, alice, m.Pack.ID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound, "a mosaic can't take stickers")

	// Picking a pack cancels a pending /newpack.
	_, err = e.svc.StartNewPack(ctx, alice, "Третий")
	require.NoError(t, err)
	cur, err := e.svc.MakeCurrent(ctx, alice, first.Pack.ID)
	require.NoError(t, err)
	require.True(t, cur.Current)
	got, err := e.svc.AddSticker(ctx, alice, pic("d"), smile)
	require.NoError(t, err)
	require.Equal(t, first.Pack.ID, got.Pack.ID)

	stranger := stickerbot.User{ID: "user-2", TgID: 202}
	_, err = e.svc.DeletePack(ctx, stranger, first.Pack.ID)
	require.ErrorIs(t, err, stickerbot.ErrNotFound)

	_, err = e.svc.DeletePack(ctx, alice, first.Pack.ID)
	require.NoError(t, err)
	require.Nil(t, e.sets.Set(first.Pack.Name))
	// With the current pack gone, the next sticker starts a new one.
	got, err = e.svc.AddSticker(ctx, alice, pic("e"), smile)
	require.NoError(t, err)
	require.True(t, got.NewPack)
}

// seedPacks stores n packs of alice's, each created step after the last one.
func seedPacks(t *testing.T, e *env, kind stickerbot.Kind, n int, step time.Duration) []stickerbot.PackID {
	t.Helper()
	out := make([]stickerbot.PackID, n)
	for i := range out {
		p, err := e.repo.CreatePack(t.Context(), stickerbot.NewPack{
			User: alice.ID, Kind: kind, Name: fmt.Sprintf("%s-%d", kind, i), Title: "Пак", Count: 1,
		})
		require.NoError(t, err)
		out[i] = p.ID
		e.advance(step)
	}
	return out
}

// Every pack but the current one is on exactly one page, newest first, both
// ways; the current sticker pack comes apart on each page.
func TestPackPageWalk(t *testing.T) {
	tests := []struct {
		name              string
		stickers, mosaics int
		step              time.Duration // between creations; 0: equal times
		kind              stickerbot.Kind
		wantPages         int
	}{
		{"older current among 25", 25, 0, time.Minute, stickerbot.KindStickers, 3},
		{"equal times", 25, 0, 0, stickerbot.KindStickers, 3},
		{"many newer mosaics", 25, 40, time.Minute, stickerbot.KindStickers, 3},
		{"mosaics", 25, 40, time.Minute, stickerbot.KindMosaic, 5},
		{"mosaics with equal times", 1, 17, 0, stickerbot.KindMosaic, 3},
		{"only the current pack", 1, 0, 0, stickerbot.KindStickers, 1},
		{"one full page", 1 + stickerbot.PacksPerPage, 0, 0, stickerbot.KindStickers, 1},
		{"one over a full page", 2 + stickerbot.PacksPerPage, 0, 0, stickerbot.KindStickers, 2},
		{"two full pages", 1 + 2*stickerbot.PacksPerPage, 0, 0, stickerbot.KindStickers, 2},
		{"two full pages of mosaics", 1, 2 * stickerbot.PacksPerPage, 0, stickerbot.KindMosaic, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			current := seedPacks(t, e, stickerbot.KindStickers, tt.stickers, tt.step)[0]
			seedPacks(t, e, stickerbot.KindMosaic, tt.mosaics, tt.step)
			require.NoError(t, e.repo.SetCurrentPack(t.Context(), alice.ID, current))
			var want []stickerbot.Pack
			for _, p := range e.repo.Live(alice.ID) {
				if p.Kind == tt.kind && !p.Current {
					want = append(want, p)
				}
			}
			slices.SortFunc(want, func(a, b stickerbot.Pack) int {
				return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
			})

			read := func(number int) stickerbot.PackPage {
				page, err := e.svc.PackPage(t.Context(), alice, tt.kind, number)
				require.NoError(t, err)
				require.Equal(t, number, page.Number)
				require.Equal(t, tt.mosaics > 0, page.OtherKind)
				if tt.kind == stickerbot.KindMosaic {
					require.Nil(t, page.Current)
				} else {
					require.Equal(t, current, page.Current.ID)
				}
				return page
			}
			page := read(1)
			require.False(t, page.Prev)
			forward := page.Packs
			for page.Next {
				page = read(page.Number + 1)
				forward = append(forward, page.Packs...)
			}
			require.Equal(t, tt.wantPages, page.Number)
			require.Equal(t, ids(want), ids(forward))
			back := page.Packs
			for page.Prev {
				page = read(page.Number - 1)
				back = append(slices.Clone(page.Packs), back...)
			}
			require.Equal(t, 1, page.Number)
			require.Equal(t, ids(want), ids(back))
		})
	}
}

func TestPackPageClampsNumber(t *testing.T) {
	tests := []struct {
		name          string
		packs, number int
		want          int
	}{
		{"zero", 25, 0, 1},
		{"negative", 25, math.MinInt, 1},
		{"last", 25, 3, 3},
		{"past the last", 25, 4, 3},
		{"huge", 25, math.MaxInt, 3},
		{"no packs", 0, 7, 1},
		{"only the current pack", 1, 7, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			seedPacks(t, e, stickerbot.KindStickers, tt.packs, 0)
			page, err := e.svc.PackPage(t.Context(), alice, stickerbot.KindStickers, tt.number)
			require.NoError(t, err)
			require.Equal(t, tt.want, page.Number)
			require.Equal(t, tt.packs == 0, page.Empty())
		})
	}
}

func TestPackPageKindsPresent(t *testing.T) {
	tests := []struct {
		name              string
		stickers, mosaics int
		kind              stickerbot.Kind
		empty, other      bool
	}{
		{"nothing", 0, 0, stickerbot.KindStickers, true, false},
		{"stickers seen with mosaics only", 0, 1, stickerbot.KindStickers, true, true},
		{"mosaics seen with mosaics only", 0, 1, stickerbot.KindMosaic, false, false},
		{"mosaics seen with a current pack only", 1, 0, stickerbot.KindMosaic, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			seedPacks(t, e, stickerbot.KindStickers, tt.stickers, 0)
			seedPacks(t, e, stickerbot.KindMosaic, tt.mosaics, 0)
			page, err := e.svc.PackPage(t.Context(), alice, tt.kind, 1)
			require.NoError(t, err)
			require.Equal(t, tt.empty, page.Empty())
			require.Equal(t, tt.other, page.OtherKind)
		})
	}
}

// The count, the rows and the current pack are separate reads: a change between
// them leaves neither an empty page nor a pack listed twice.
func TestPackPageChangedBetweenReads(t *testing.T) {
	tests := []struct {
		name   string
		before string // the read the change comes before
		change func(ctx context.Context, r *stickerbottest.FakeRepo, packs []stickerbot.PackID) error
		number int
		// indexes in the order of creation; the last pack is current at first
		wantCurrent, wantNewest, wantRows int
	}{
		{"the last page is emptied", "Packs", func(ctx context.Context, r *stickerbottest.FakeRepo, packs []stickerbot.PackID) error {
			return r.DeletePack(ctx, alice.ID, packs[0])
		}, 2, 9, 8, 8},
		{"a listed pack becomes current", "CurrentPack", func(ctx context.Context, r *stickerbottest.FakeRepo, packs []stickerbot.PackID) error {
			return r.SetCurrentPack(ctx, alice.ID, packs[8])
		}, 1, 8, 7, 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			packs := seedPacks(t, e, stickerbot.KindStickers, 2+stickerbot.PacksPerPage, time.Minute)
			gate := e.repo.Block(tt.before)
			defer gate.Release()
			var page stickerbot.PackPage
			returned := make(chan error, 1)
			go func() {
				var err error
				page, err = e.svc.PackPage(t.Context(), alice, stickerbot.KindStickers, tt.number)
				returned <- err
			}()
			gate.RequireEntered(t)
			require.NoError(t, tt.change(t.Context(), e.repo, packs))
			gate.Release()
			require.NoError(t, stickerbottest.RequireReturn(t, returned))
			require.Equal(t, 1, page.Number)
			require.Equal(t, packs[tt.wantCurrent], page.Current.ID)
			require.Len(t, page.Packs, tt.wantRows)
			require.Equal(t, packs[tt.wantNewest], page.Packs[0].ID)
		})
	}
}

// A failure of any read is the page's failure, not an empty or partial page.
// Each case starts to fail at the read it is held at, or from the start.
func TestPackPageReadFails(t *testing.T) {
	tests := []struct {
		name   string
		at     string // the read the failure starts before
		fail   string // the method that fails
		delete bool   // the last page is emptied, so the count is read again
	}{
		{name: "count", fail: "CountPacks"},
		{name: "rows", fail: "Packs"},
		{name: "current pack", fail: "CurrentPack"},
		{name: "count of the other kind", at: "CurrentPack", fail: "CountPacks"},
		{name: "second count", at: "Packs", fail: "CountPacks", delete: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := defaultEnv()
			packs := seedPacks(t, e, stickerbot.KindStickers, 2+stickerbot.PacksPerPage, time.Minute)
			boom := errors.New("db down")
			var gate *stickerbottest.Gate
			if tt.at == "" {
				e.repo.Fail(tt.fail, boom)
			} else {
				gate = e.repo.Block(tt.at)
				defer gate.Release()
			}
			returned := make(chan error, 1)
			go func() {
				page, err := e.svc.PackPage(t.Context(), alice, stickerbot.KindStickers, 2)
				if err != nil && !page.Empty() {
					err = errors.New("a failed read returned packs")
				}
				returned <- err
			}()
			if gate != nil {
				gate.RequireEntered(t)
				if tt.delete {
					require.NoError(t, e.repo.DeletePack(t.Context(), alice.ID, packs[0]))
				}
				e.repo.Fail(tt.fail, boom)
				gate.Release()
			}
			require.ErrorIs(t, stickerbottest.RequireReturn(t, returned), boom)
		})
	}
}

func TestDeletePackAlreadyGoneInTelegram(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	a, err := e.svc.AddSticker(ctx, alice, pic("a"), smile)
	require.NoError(t, err)
	require.NoError(t, e.sets.DeleteSet(ctx, a.Pack.Name))
	_, err = e.svc.DeletePack(ctx, alice, a.Pack.ID)
	require.NoError(t, err)
	require.Empty(t, e.repo.Live(alice.ID))
}

// The title told right after /newpack is the one the pack gets.
func TestStartNewPack(t *testing.T) {
	t.Parallel()
	boom := errors.New("db down")
	chars := stickerbot.MaxTitleLen - len(attribution)
	free, pro := stickerbot.TitleRoom{Chars: chars, Attributed: true}, stickerbot.TitleRoom{Chars: stickerbot.MaxTitleLen}
	long := func(n int) string { return strings.Repeat("😀", n) } // two UTF-16 units each: Telegram counts them as one
	tests := []struct {
		name  string
		pro   bool
		fail  string // the method of the database that fails
		typed string
		want  stickerbot.NewTitle
		err   error
	}{
		{name: "free ends with the bot's name", typed: "Коты", want: stickerbot.NewTitle{Title: "Коты" + attribution, Room: free}},
		{name: "pro does not", pro: true, typed: "Коты", want: stickerbot.NewTitle{Title: "Коты", Room: pro}},
		{name: "the longest free title", typed: long(chars), want: stickerbot.NewTitle{Title: long(chars) + attribution, Room: free}},
		{name: "a longer one is cut", typed: long(chars + 1), want: stickerbot.NewTitle{Title: long(chars) + attribution, Room: free}},
		{name: "the longest pro title", pro: true, typed: long(stickerbot.MaxTitleLen), want: stickerbot.NewTitle{Title: long(stickerbot.MaxTitleLen), Room: pro}},
		{name: "the typed bot name is not doubled", typed: "Коты @" + bot, want: stickerbot.NewTitle{Title: "Коты" + attribution, Room: free}},
		{name: "pro drops the typed bot name", pro: true, typed: "Коты @" + bot, want: stickerbot.NewTitle{Title: "Коты", Room: pro}},
		{name: "the typed bot name in capitals", typed: "Коты @" + strings.ToUpper(bot), want: stickerbot.NewTitle{Title: "Коты" + attribution, Room: free}},
		{name: "the bot name does not count against the limit", pro: true, typed: long(stickerbot.MaxTitleLen) + " @" + bot, want: stickerbot.NewTitle{Title: long(stickerbot.MaxTitleLen), Room: pro}},
		{name: "the longest of any plan is cut on the free one", typed: long(stickerbot.MaxTitleLen), want: stickerbot.NewTitle{Title: long(chars) + attribution, Room: free}},
		// A combining mark is a code point of its own, so a cut may leave its letter bare.
		{name: "combining marks count one each", typed: strings.Repeat("e\u0301", chars/2+1), want: stickerbot.NewTitle{Title: strings.Repeat("e\u0301", chars/2) + "e" + attribution, Room: free}},
		{name: "only the bot name", typed: "@" + bot, err: stickerbot.ErrBadTitle},
		{name: "empty", typed: "   ", err: stickerbot.ErrBadTitle},
		{name: "too long on any plan", pro: true, typed: long(stickerbot.MaxTitleLen + 1), err: stickerbot.ErrBadTitle},
		{name: "the plan is not read", fail: "Settings", typed: "Коты", err: boom},
		{name: "not stored", fail: "SetNextTitle", typed: "Коты", err: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			e.setPro(tt.pro)
			if tt.fail != "" {
				e.repo.Fail(tt.fail, boom)
			}

			got, err := e.svc.StartNewPack(t.Context(), alice, tt.typed)

			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.want, got)
			if tt.err != nil {
				require.Empty(t, e.repo.SettingsByUser[alice.ID].NextTitle)
				return
			}
			room, err := e.svc.TitleRoom(t.Context(), alice)
			require.NoError(t, err)
			require.Equal(t, tt.want.Room, room)
			added, err := e.svc.AddSticker(t.Context(), alice, pic("a"), smile)
			require.NoError(t, err)
			require.Equal(t, got.Title, added.Pack.Title)
			require.Equal(t, got.Title, e.sets.Set(added.Pack.Name).Title)
		})
	}
}

func TestPendingTitleWaitsForPackCreation(t *testing.T) {
	e := defaultEnv()
	ctx := t.Context()
	gate := e.repo.Block("CreatePack")
	defer gate.Release()
	returned := make(chan error, 1)
	go func() {
		_, err := e.svc.AddSticker(ctx, alice, pic("a"), smile)
		returned <- err
	}()
	gate.RequireEntered(t)
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	_, err := e.svc.StartNewPack(waitCtx, alice, "Коты")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Zero(t, e.repo.Count("SetNextTitle"))
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, returned))
	_, err = e.svc.StartNewPack(ctx, alice, "Коты")
	require.NoError(t, err)
	next, err := e.svc.AddSticker(ctx, alice, pic("b"), smile)
	require.NoError(t, err)
	require.Equal(t, "Коты @"+bot, next.Pack.Title)
}

func ids(ps []stickerbot.Pack) []stickerbot.PackID {
	out := make([]stickerbot.PackID, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

// The deletion takes only what the user agreed to lose, as things stand once it is
// their turn.
func TestDeleteDataTakesOnlyWhatWasNamed(t *testing.T) {
	t.Parallel()
	pro := stickerbot.Losses{ProUntil: clockStart.Add(stickerbot.ProPeriod).Unix()}
	tests := []struct {
		name  string
		setup func(*testing.T, *env)
		told  stickerbot.Losses
		err   error
	}{
		{name: "nothing to name"},
		{name: "free ones made", setup: mosaics(stickerbot.FreeMosaics)},
		{name: "Pro named", setup: paidBy(alice, "a"), told: pro},
		{name: "Pro not named", setup: paidBy(alice, "a"), err: stickerbot.ErrLossesChanged},
		{name: "Pro longer than named", setup: steps(paidBy(alice, "a"), paidBy(alice, "b")), told: pro, err: stickerbot.ErrLossesChanged},
		{name: "Pro over by then", setup: steps(paidBy(alice, "a"), later(stickerbot.ProPeriod)), told: pro, err: stickerbot.ErrLossesChanged},
		{name: "mosaics named", setup: paidFive("a"), told: stickerbot.Losses{PaidLeft: 5}},
		{name: "mosaics not named", setup: paidFive("a"), err: stickerbot.ErrLossesChanged},
		{name: "more mosaics than named", setup: steps(paidFive("a"), paidFive("b")), told: stickerbot.Losses{PaidLeft: 5}, err: stickerbot.ErrLossesChanged},
		{name: "mosaics refunded by then", setup: steps(paidFive("a"), refundedA), told: stickerbot.Losses{PaidLeft: 5}, err: stickerbot.ErrLossesChanged},
		{name: "an unsettled one named", setup: failed(context.DeadlineExceeded), told: stickerbot.Losses{Pending: 1}},
		{name: "an unsettled one not named", setup: failed(context.DeadlineExceeded), err: stickerbot.ErrLossesChanged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := defaultEnv()
			if tt.setup != nil {
				tt.setup(t, e)
			}

			err := e.svc.DeleteData(t.Context(), alice, tt.told)

			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
				require.Zero(t, e.repo.Count("DeleteUserData"))
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, e.repo.Count("DeleteUserData"))
		})
	}
}

// A mosaic being made ends first; what the user agreed to is then compared with
// what it left.
func TestDeleteDataWaitsForTheMosaic(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	gate := e.sets.Block("Create")
	t.Cleanup(gate.Release)
	made, deleted := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := e.svc.MakeMosaic(t.Context(), alice, "p", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
		made <- err
	}()
	gate.RequireEntered(t)
	st, err := e.svc.Status(t.Context(), alice)
	require.NoError(t, err)
	require.Equal(t, stickerbot.Losses{Pending: 1}, st.Losses())
	go func() { deleted <- e.svc.DeleteData(t.Context(), alice, st.Losses()) }()
	gate.Release()

	require.NoError(t, stickerbottest.RequireReturn(t, made))
	require.ErrorIs(t, stickerbottest.RequireReturn(t, deleted), stickerbot.ErrLossesChanged)
	deletedData(t, e)
	require.Empty(t, e.repo.Live(alice.ID))
}

func TestDeleteData(t *testing.T) {
	t.Parallel()
	e := defaultEnv()
	ctx := context.Background()
	bob := stickerbot.User{ID: "user-2", TgID: 202}
	a, err := e.svc.AddSticker(ctx, alice, pic("a"), smile)
	require.NoError(t, err)
	_, err = e.svc.MakeMosaic(ctx, alice, "b", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
	require.NoError(t, err)
	_, err = e.svc.AddSticker(ctx, bob, pic("c"), smile)
	require.NoError(t, err)
	_, err = e.svc.CompletePayment(ctx, proPayment(alice, "ch1"))
	require.NoError(t, err)

	deletedData(t, e)

	page, err := e.svc.PackPage(ctx, alice, stickerbot.KindStickers, 1)
	require.NoError(t, err)
	require.True(t, page.Empty())
	require.False(t, page.OtherKind)
	st, err := e.svc.Status(ctx, alice)
	require.NoError(t, err)
	require.True(t, st.Until.IsZero(), "Pro is gone")
	require.NotNil(t, e.sets.Set(a.Pack.Name), "the pack stays in Telegram")
	require.Len(t, e.repo.Live(bob.ID), 1, "another user keeps theirs")

	// The payment stays for a refund, without the user: a refund then changes no one's Pro.
	_, err = e.svc.CompletePayment(ctx, proPayment(bob, "ch2"))
	require.NoError(t, err)
	_, err = e.svc.Refund(ctx, "ch1", 0)
	require.NoError(t, err)
	require.Equal(t, []string{"ch1"}, e.pay.Refunded)
	bobSt, err := e.svc.Status(ctx, bob)
	require.NoError(t, err)
	require.False(t, bobSt.Until.IsZero())

	// The bot works for the user again from scratch.
	got, err := e.svc.AddSticker(ctx, alice, pic("d"), smile)
	require.NoError(t, err)
	require.True(t, got.NewPack)
}
