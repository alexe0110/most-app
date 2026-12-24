package stickerbot_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/admission"
	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

// gatedFiles holds every download until open is closed and records how many
// were in progress at once.
type gatedFiles struct {
	arrived chan struct{}
	open    chan struct{}

	mu     sync.Mutex
	inside int
	peak   int
}

func (f *gatedFiles) Download(ctx context.Context, fileID string) ([]byte, error) {
	f.mu.Lock()
	f.inside++
	f.peak = max(f.peak, f.inside)
	f.mu.Unlock()
	f.arrived <- struct{}{}
	select {
	case <-f.open:
	case <-ctx.Done():
	}
	f.mu.Lock()
	f.inside--
	f.mu.Unlock()
	return []byte(fileID), ctx.Err()
}

func TestImagesInMemoryAreBounded(t *testing.T) {
	t.Parallel()
	const users = stickerbot.MaxImageJobs * 3
	files := &gatedFiles{arrived: make(chan struct{}, users), open: make(chan struct{})}
	repo := stickerbottest.NewFakeRepo(time.Now)
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: repo, Files: files, Converter: stickerbottest.FakeConverter{W: 800, H: 600},
		Sets: stickerbottest.NewFakeSets(), Payments: &stickerbottest.FakePayments{},
	}, "@"+bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})

	errs := make(chan error, users)
	var wg sync.WaitGroup
	for i := range users {
		wg.Go(func() {
			u := stickerbot.User{ID: stickerbot.UserID("user-" + strconv.Itoa(i)), TgID: int64(1000 + i)}
			_, err := svc.AddSticker(t.Context(), u, pic("photo"), smile)
			errs <- err
		})
	}
	for range stickerbot.MaxImageJobs {
		<-files.arrived
	}
	select {
	case <-files.arrived:
		t.Error("a download started beyond the limit")
	case <-time.After(50 * time.Millisecond):
	}
	close(files.open)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, stickerbot.MaxImageJobs, files.peak)
}

// faultyImages is the Files and Converter ports at once: the first left
// downloads or conversions fail the way mode says, the rest work.
type faultyImages struct {
	mode string // "download", "convert" or "panic"
	left atomic.Int32
}

var errImage = errors.New("image")

func (f *faultyImages) fail() bool { return f.left.Add(-1) >= 0 }

func (f *faultyImages) Download(_ context.Context, fileID string) ([]byte, error) {
	if f.mode == "download" && f.fail() {
		return nil, errImage
	}
	return []byte(fileID), nil
}

func (f *faultyImages) Sticker(ctx context.Context, data []byte, style stickerbot.Style) ([]byte, error) {
	if f.mode != "download" && f.fail() {
		if f.mode == "panic" {
			panic("decoder bug")
		}
		return nil, errImage
	}
	return stickerbottest.FakeConverter{}.Sticker(ctx, data, style)
}

func (f *faultyImages) Flatten(ctx context.Context, sticker []byte, style stickerbot.Style) (stickerbot.Preview, error) {
	return stickerbottest.FakeConverter{}.Flatten(ctx, sticker, style)
}

func (f *faultyImages) MissingGlyphs(text string) ([]rune, error) {
	return stickerbottest.FakeConverter{}.MissingGlyphs(text)
}

func (f *faultyImages) Size(ctx context.Context, data []byte) (int, int, error) {
	return stickerbottest.FakeConverter{W: 800, H: 600}.Size(ctx, data)
}

func (f *faultyImages) Tiles(ctx context.Context, data []byte, g stickerbot.Grid) ([][]byte, error) {
	return stickerbottest.FakeConverter{}.Tiles(ctx, data, g)
}

func (f *faultyImages) TilesPreview(ctx context.Context, data []byte, g stickerbot.Grid) ([]byte, bool, error) {
	return stickerbottest.FakeConverter{}.TilesPreview(ctx, data, g)
}

func (f *faultyImages) Cover(ctx context.Context, data []byte) ([]byte, error) {
	return stickerbottest.FakeConverter{}.Cover(ctx, data)
}

func TestImageSlotIsReturned(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"download", "convert", "panic"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			images := &faultyImages{mode: mode}
			images.left.Store(stickerbot.MaxImageJobs)
			svc := stickerbot.NewService(stickerbot.Ports{
				Repo: stickerbottest.NewFakeRepo(time.Now), Files: images, Converter: images,
				Sets: stickerbottest.NewFakeSets(), Payments: &stickerbottest.FakePayments{},
			}, "@"+bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})

			// The handler's recoverPanic stands in for the recover here.
			addSticker := func(ctx context.Context) (err error) {
				defer func() {
					if r := recover(); r != nil {
						err = errImage
					}
				}()
				_, err = svc.AddSticker(ctx, alice, pic("photo"), smile)
				return err
			}
			for range stickerbot.MaxImageJobs {
				require.ErrorIs(t, addSticker(t.Context()), errImage)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			require.NoError(t, addSticker(ctx), "every failed image gave its slot back")
		})
	}
}

func TestImageSlotWaitRespectsContext(t *testing.T) {
	t.Parallel()
	files := &gatedFiles{arrived: make(chan struct{}, stickerbot.MaxImageJobs), open: make(chan struct{})}
	svc := stickerbot.NewService(stickerbot.Ports{
		Repo: stickerbottest.NewFakeRepo(time.Now), Files: files, Converter: stickerbottest.FakeConverter{W: 800, H: 600},
		Sets: stickerbottest.NewFakeSets(), Payments: &stickerbottest.FakePayments{},
	}, "@"+bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})

	var wg sync.WaitGroup
	for i := range stickerbot.MaxImageJobs {
		wg.Go(func() {
			u := stickerbot.User{ID: stickerbot.UserID("user-" + strconv.Itoa(i)), TgID: int64(1000 + i)}
			_, _ = svc.AddSticker(t.Context(), u, pic("photo"), smile) // only holds a slot
		})
	}
	for range stickerbot.MaxImageJobs {
		<-files.arrived
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, err := svc.AddSticker(ctx, alice, pic("photo"), smile)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	close(files.open)
	wg.Wait()
}

func TestImageSlotCoversUploadAndReturnsAfterCheck(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		mosaic       bool
	}{
		{"sticker", "Upload", false},
		{"mosaic", "Create", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := admission.New(1, nil, nil)
			sets := stickerbottest.NewFakeSets()
			repo := stickerbottest.NewFakeRepo(time.Now)
			repo.TgUsers[alice.ID] = alice.TgID
			svc := stickerbot.NewService(stickerbot.Ports{
				Repo: repo, Files: stickerbottest.FakeFiles{},
				Converter: stickerbottest.FakeConverter{W: 800, H: 600}, Media: budget, Sets: sets,
			}, bot, stickerbot.Titles{Stickers: "Мои стикеры", Mosaic: "Мозаика"})
			require.NoError(t, svc.CheckImage(t.Context(), alice, "photo"))
			// The same user immediately picks an action, without another slot held.
			_, err := svc.PreviewMosaic(t.Context(), alice, stickerbot.MosaicChoice{FileID: "photo"})
			require.NoError(t, err)
			gate := sets.Block(tc.method)
			t.Cleanup(gate.Release)
			done := make(chan error, 1)
			go func() {
				if tc.mosaic {
					_, err := svc.MakeMosaic(t.Context(), alice, "photo", stickerbot.Grid{Cols: 2, Rows: 1}, stickerbot.UseFree)
					done <- err
				} else {
					_, err := svc.AddSticker(t.Context(), alice, pic("photo"), smile)
					done <- err
				}
			}()
			gate.RequireEntered(t)
			require.ErrorIs(t, svc.CheckImage(t.Context(), alice, "photo"), admission.ErrUserBusy)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			_, release, err := budget.Acquire(ctx, "another-user", admission.Single)
			if release != nil {
				release()
			}
			require.ErrorIs(t, err, context.DeadlineExceeded)
			gate.Release()
			require.NoError(t, stickerbottest.RequireReturn(t, done))
			require.NoError(t, svc.CheckImage(t.Context(), alice, "photo"))
		})
	}
}
