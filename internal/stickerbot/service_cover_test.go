package stickerbot_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// coverEnv has a sticker pack and a 3×2 mosaic of alice's.
func coverEnv(t *testing.T) (*env, stickerbot.Pack, stickerbot.Pack) {
	t.Helper()
	e := defaultEnv()
	p := e.namedPack(t, "Коты")
	m, err := e.svc.MakeMosaic(t.Context(), alice, "m", stickerbot.Grid{Cols: 3, Rows: 2}, stickerbot.UseFree)
	require.NoError(t, err)
	return e, p, m.Pack
}

// firstSticker is the unique id of the set's first sticker, "" if the set is gone.
func (e *env) firstSticker(p stickerbot.Pack) string {
	if set := e.sets.Set(p.Name); set != nil {
		return set.Stickers[0].UniqueID
	}
	return ""
}

func TestCoverByKind(t *testing.T) {
	t.Parallel()
	e, p, m := coverEnv(t)
	ctx := t.Context()

	got, err := e.svc.SetStickerCover(ctx, alice, p.Name, e.firstSticker(p))
	require.NoError(t, err)
	require.Equal(t, p.ID, got.ID)
	_, err = e.svc.ResetCover(ctx, alice, p.ID)
	require.NoError(t, err)
	require.Len(t, e.sets.StickerCovers, 2)
	require.Equal(t, alice.TgID, e.sets.StickerCovers[0].User)
	require.NotEmpty(t, e.sets.StickerCovers[0].PNG)
	require.Equal(t, stickerbottest.StickerCover{User: alice.TgID, Name: p.Name}, e.sets.StickerCovers[1], "a reset has no file")
	require.Empty(t, e.sets.EmojiCovers)

	_, err = e.svc.SetMosaicCover(ctx, alice, m.ID, 5)
	require.NoError(t, err)
	_, err = e.svc.ResetCover(ctx, alice, m.ID)
	require.NoError(t, err)
	require.Equal(t, []stickerbottest.EmojiCover{
		{Name: m.Name, EmojiID: e.sets.Set(m.Name).Stickers[4].CustomEmojiID}, {Name: m.Name},
	}, e.sets.EmojiCovers)
	require.Len(t, e.sets.StickerCovers, 2)
}

func TestCoverRefusedBeforeTelegram(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	sticker := func(u stickerbot.User) func(*env, stickerbot.Pack, stickerbot.Pack) error {
		return func(e *env, p, _ stickerbot.Pack) error {
			_, err := e.svc.SetStickerCover(context.Background(), u, p.Name, e.firstSticker(p))
			return err
		}
	}
	mosaic := func(u stickerbot.User, tile int) func(*env, stickerbot.Pack, stickerbot.Pack) error {
		return func(e *env, _, m stickerbot.Pack) error {
			_, err := e.svc.SetMosaicCover(context.Background(), u, m.ID, tile)
			return err
		}
	}
	tests := []struct {
		name  string
		setup func(e *env, p, m stickerbot.Pack)
		run   func(e *env, p, m stickerbot.Pack) error
		want  error
		live  int // packs left
	}{
		{name: "another user's sticker pack", run: sticker(stranger), want: stickerbot.ErrNotFound, live: 2},
		{name: "another user's mosaic", run: mosaic(stranger, 1), want: stickerbot.ErrNotFound, live: 2},
		{
			name: "another user's reset",
			run: func(e *env, p, _ stickerbot.Pack) error {
				_, err := e.svc.ResetCover(context.Background(), stranger, p.ID)
				return err
			},
			want: stickerbot.ErrNotFound, live: 2,
		},
		{
			name: "a sticker for a mosaic",
			run: func(e *env, _, m stickerbot.Pack) error {
				_, err := e.svc.SetStickerCover(context.Background(), alice, m.Name, e.firstSticker(m))
				return err
			},
			want: stickerbot.ErrCoverKind, live: 2,
		},
		{
			name: "an emoji for a sticker pack",
			run: func(e *env, p, _ stickerbot.Pack) error {
				_, err := e.svc.SetMosaicCover(context.Background(), alice, p.ID, 1)
				return err
			},
			want: stickerbot.ErrCoverKind, live: 2,
		},
		{name: "no such tile", run: mosaic(alice, 7), want: stickerbot.ErrSetChanged, live: 2},
		{name: "tile zero", run: mosaic(alice, 0), want: stickerbot.ErrSetChanged, live: 2},
		{
			name:  "emoji added to the mosaic",
			setup: func(e *env, _, m stickerbot.Pack) { e.sets.Fill(m.Name, 1) },
			run:   mosaic(alice, 1), want: stickerbot.ErrSetChanged, live: 2,
		},
		{
			name: "emoji removed from the mosaic",
			setup: func(e *env, _, m stickerbot.Pack) {
				set := e.sets.Sets[m.Name]
				set.Stickers = set.Stickers[1:]
			},
			run: mosaic(alice, 1), want: stickerbot.ErrSetChanged, live: 2,
		},
		{
			name:  "tile without a custom emoji id",
			setup: func(e *env, _, m stickerbot.Pack) { e.sets.Sets[m.Name].Stickers[2].CustomEmojiID = "" },
			run:   mosaic(alice, 3), want: stickerbot.ErrSetChanged, live: 2,
		},
		{
			name:  "mosaic deleted in @Stickers",
			setup: func(e *env, _, m stickerbot.Pack) { delete(e.sets.Sets, m.Name) },
			run:   mosaic(alice, 1), want: stickerbot.ErrSetGone, live: 1,
		},
		{
			name:  "mosaic cannot be read",
			setup: func(e *env, _, _ stickerbot.Pack) { e.sets.Fail("Get", boom) },
			run:   mosaic(alice, 1), want: boom, live: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, p, m := coverEnv(t)
			if tt.setup != nil {
				tt.setup(e, p, m)
			}
			require.ErrorIs(t, tt.run(e, p, m), tt.want)
			require.Zero(t, e.sets.Count("SetStickerCover")+e.sets.Count("SetEmojiCover"))
			require.Len(t, e.repo.Live(alice.ID), tt.live)
		})
	}
}

// Both cover methods of Telegram fail the same ways, scripted apart.
func TestCoverSettlesTelegram(t *testing.T) {
	t.Parallel()
	limited := &stickerbot.RateLimitedError{RetryAfter: 5}
	actions := []struct {
		name, method string
		run          func(e *env, p, m stickerbot.Pack) (stickerbot.Pack, error)
	}{
		{"sticker", "SetStickerCover", func(e *env, p, _ stickerbot.Pack) (stickerbot.Pack, error) {
			return e.svc.SetStickerCover(context.Background(), alice, p.Name, e.firstSticker(p))
		}},
		{"sticker reset", "SetStickerCover", func(e *env, p, _ stickerbot.Pack) (stickerbot.Pack, error) {
			return e.svc.ResetCover(context.Background(), alice, p.ID)
		}},
		{"emoji", "SetEmojiCover", func(e *env, _, m stickerbot.Pack) (stickerbot.Pack, error) {
			return e.svc.SetMosaicCover(context.Background(), alice, m.ID, 1)
		}},
		{"emoji reset", "SetEmojiCover", func(e *env, _, m stickerbot.Pack) (stickerbot.Pack, error) {
			return e.svc.ResetCover(context.Background(), alice, m.ID)
		}},
	}
	outcomes := []struct {
		name  string
		setup func(e *env, method string)
		want  error
	}{
		{"refused", func(e *env, m string) { e.sets.Fail(m, stickerbot.ErrRejected) }, stickerbot.ErrCoverRejected},
		{"refused as a bad image", func(e *env, m string) { e.sets.Fail(m, stickerbot.ErrUnsupportedImage) }, stickerbot.ErrCoverRejected},
		{"gone but it is there", func(e *env, m string) { e.sets.Fail(m, stickerbot.ErrSetGone) }, stickerbot.ErrCoverRejected},
		{"rate limited", func(e *env, m string) { e.sets.Fail(m, limited) }, limited},
		{"timed out", func(e *env, m string) { e.sets.Fail(m, context.DeadlineExceeded) }, stickerbot.ErrCoverUnconfirmed},
		{"answer lost", func(e *env, m string) { e.sets.Lose(m, errors.New("bad gateway")) }, stickerbot.ErrCoverUnconfirmed},
	}
	for _, a := range actions {
		for _, o := range outcomes {
			t.Run(a.name+"/"+o.name, func(t *testing.T) {
				t.Parallel()
				e, p, m := coverEnv(t)
				o.setup(e, a.method)

				_, err := a.run(e, p, m)

				require.ErrorIs(t, err, o.want)
				require.Equal(t, 1, e.sets.Count(a.method), "never repeated by itself")
				require.Len(t, e.repo.Live(alice.ID), 2)
				e.sets.Fail(a.method, nil)
				e.sets.Lose(a.method, nil)
				_, err = a.run(e, p, m)
				require.NoError(t, err, "repeating works")
			})
		}
		t.Run(a.name+"/set gone", func(t *testing.T) {
			t.Parallel()
			e, p, m := coverEnv(t)
			clear(e.sets.Sets)
			_, err := a.run(e, p, m)
			require.ErrorIs(t, err, stickerbot.ErrSetGone)
			require.Len(t, e.repo.Live(alice.ID), 1, "its pack is forgotten")
		})
	}
}

// A cover is made from the user's file, so it takes the same media budget as a
// sticker.
func TestStickerCoverUsesTheMediaBudget(t *testing.T) {
	t.Parallel()
	e, p, _ := coverEnv(t)
	gate := e.sets.Block("Upload")
	defer gate.Release()
	added := make(chan error, 1)
	go func() {
		_, err := e.svc.AddSticker(context.Background(), alice, pic("a"), smile)
		added <- err
	}()
	gate.RequireEntered(t)

	_, err := e.svc.SetStickerCover(t.Context(), alice, p.Name, e.firstSticker(p))

	require.ErrorIs(t, err, admission.ErrUserBusy)
	gate.Release()
	require.NoError(t, stickerbottest.RequireReturn(t, added))
	_, err = e.svc.SetStickerCover(t.Context(), alice, p.Name, e.firstSticker(p))
	require.NoError(t, err)
}

// coverFiles records what is downloaded.
type coverFiles struct {
	stickerbottest.FakeFiles
	ids []string
}

func (f *coverFiles) Download(ctx context.Context, fileID string) ([]byte, error) {
	f.ids = append(f.ids, fileID)
	return f.FakeFiles.Download(ctx, fileID)
}

// The user sent the sticker earlier: it is looked for in the set as it is now,
// by the id that stays, and downloaded by the one Telegram gives now.
func TestStickerCoverReadsTheSet(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name  string
		setup func(e *env, set *stickerbottest.FakeSet)
		noID  bool // the offer has no unique id
		want  error
		files []string // downloads
	}{
		{name: "in the set", files: []string{"now"}, setup: func(_ *env, set *stickerbottest.FakeSet) { set.Stickers[0].FileID = "now" }},
		{
			name:  "removed",
			setup: func(_ *env, set *stickerbottest.FakeSet) { set.Stickers = set.Stickers[1:] },
			want:  stickerbot.ErrStickerGone,
		},
		{
			name: "another sticker has its file id",
			setup: func(_ *env, set *stickerbottest.FakeSet) {
				old := set.Stickers[0].FileID
				set.Stickers = set.Stickers[1:]
				set.Stickers[0].FileID = old
			},
			want: stickerbot.ErrStickerGone,
		},
		{
			name:  "no unique ids",
			setup: func(_ *env, set *stickerbottest.FakeSet) { set.Stickers[0].UniqueID = "" },
			noID:  true, want: stickerbot.ErrStickerGone,
		},
		{name: "unreadable", setup: func(e *env, _ *stickerbottest.FakeSet) { e.sets.Fail("Get", boom) }, want: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, p, _ := coverEnv(t)
			e.addStickers(t, 1)
			files := &coverFiles{}
			svc := stickerbot.NewService(stickerbot.Ports{
				Repo: e.repo, Files: files, Converter: stickerbottest.FakeConverter{}, Sets: e.sets, Payments: e.pay, Feedback: e.repo,
			}, bot, stickerbot.Titles{})
			id := e.firstSticker(p)
			tt.setup(e, e.sets.Sets[p.Name])
			if tt.noID {
				id = ""
			}
			uploads := e.sets.Count("Upload")

			_, err := svc.SetStickerCover(t.Context(), alice, p.Name, id)

			require.ErrorIs(t, err, tt.want)
			require.Equal(t, tt.files, files.ids)
			require.Equal(t, uploads, e.sets.Count("Upload"))
			require.Equal(t, len(tt.files), e.sets.Count("SetStickerCover"), "a refusal sends nothing")
			require.Len(t, e.repo.Live(alice.ID), 2)
		})
	}
}

// cancelingConverter ends the request while the cover is being made.
type cancelingConverter struct {
	stickerbottest.FakeConverter
	cancel context.CancelFunc
}

func (c cancelingConverter) Cover(ctx context.Context, data []byte) ([]byte, error) {
	c.cancel()
	return c.FakeConverter.Cover(ctx, data)
}

// Nothing was sent, so the outcome is not reported as unknown.
func TestStickerCoverCancelledBeforeTelegram(t *testing.T) {
	t.Parallel()
	e, p, _ := coverEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: e.repo, Files: stickerbottest.FakeFiles{}, Converter: cancelingConverter{cancel: cancel},
		Sets: e.sets, Payments: e.pay, Feedback: e.repo,
	}, bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})

	_, err := svc.SetStickerCover(ctx, alice, p.Name, e.firstSticker(p))

	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, stickerbot.ErrCoverUnconfirmed)
	require.Zero(t, e.sets.Count("SetStickerCover"))
}
