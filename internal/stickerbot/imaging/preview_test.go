package imaging_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/stickerbot"
	"github.com/alexe0110/most-app/internal/stickerbot/imaging"
	"github.com/alexe0110/most-app/internal/stickerbot/stickerbottest"
)

type oneFile []byte

func (f oneFile) Download(context.Context, string) ([]byte, error) { return f, nil }

// uploads keeps the pictures the pack was given.
type uploads struct {
	*stickerbottest.FakeSets
	png [][]byte
}

func (u *uploads) Upload(ctx context.Context, user int64, img []byte) (string, error) {
	u.png = append(u.png, img)
	return u.FakeSets.Upload(ctx, user, img)
}

// The preview shows, on white, the very picture that «Add» gives the pack.
func TestPreviewMatchesTheAddedSticker(t *testing.T) {
	halfClear := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	draw.Draw(halfClear, image.Rect(0, 0, 150, 200), image.NewUniform(color.NRGBA{R: 200, G: 40, A: 255}), image.Point{}, draw.Src)
	palette := image.NewPaletted(image.Rect(0, 0, 64, 64), color.Palette{color.Transparent, color.Black})
	palette.SetColorIndex(10, 10, 1)
	opaque := image.NewNRGBA(image.Rect(0, 0, 90, 120))
	draw.Draw(opaque, opaque.Bounds(), image.NewUniform(color.NRGBA{B: 255, A: 255}), image.Point{}, draw.Src)
	tests := []struct {
		name        string
		img         image.Image
		transparent bool
	}{
		{"opaque", opaque, false},
		{"partly clear", halfClear, true},
		{"palette with a clear color", palette, true},
		{"very wide", image.NewGray(image.Rect(0, 0, 4000, 3)), false},
		{"very tall", image.NewGray(image.Rect(0, 0, 1, 3000)), false},
		{"one pixel", image.NewGray(image.Rect(0, 0, 1, 1)), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var src bytes.Buffer
			require.NoError(t, png.Encode(&src, tt.img))
			sets := &uploads{FakeSets: stickerbottest.NewFakeSets()}
			svc := stickerbot.NewService(stickerbot.Ports{
				Repo: stickerbottest.NewFakeRepo(time.Now), Files: oneFile(src.Bytes()), Converter: imaging.Converter{},
				Sets: sets, Payments: &stickerbottest.FakePayments{},
			}, "most_stickers_bot", stickerbot.Titles{Stickers: "s", Mosaic: "m"})
			u := stickerbot.User{ID: "user-1", TgID: 1}

			preview, err := svc.PreviewSticker(t.Context(), u, "f")
			require.NoError(t, err)
			_, err = svc.AddSticker(t.Context(), u, "f", []string{"🔥"})
			require.NoError(t, err)

			require.Equal(t, tt.transparent, preview.Transparent)
			require.Len(t, sets.png, 1)
			want, transparent, err := imaging.Converter{}.OnWhite(t.Context(), sets.png[0])
			require.NoError(t, err)
			require.Equal(t, tt.transparent, transparent)
			require.Equal(t, want, preview.PNG)
		})
	}
}

// tiles keeps the pictures a new set was made of.
type tiles struct {
	*stickerbottest.FakeSets
	png [][]byte
}

func (s *tiles) Create(ctx context.Context, set stickerbot.NewSet) error {
	for _, st := range set.Stickers {
		s.png = append(s.png, st.PNG)
	}
	return s.FakeSets.Create(ctx, set)
}

// The mosaic is made of the tiles its preview showed, in the same places. The
// largest preview still fits a photo in full color.
func TestPreviewMatchesTheMosaic(t *testing.T) {
	noisy := image.NewNRGBA(image.Rect(0, 0, 900, 700))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range noisy.Pix {
		noisy.Pix[i] = uint8(r.IntN(256)) | 0x80 // any light color, more or less clear
	}
	panorama := image.NewNRGBA(image.Rect(0, 0, 3000, 100))
	draw.Draw(panorama, image.Rect(1000, 0, 1500, 100), image.NewUniform(color.NRGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	tests := []struct {
		name string
		img  image.Image
		grid stickerbot.Grid // zero: the one offered first
		loss int             // percent
	}{
		{"photo, the largest grid", noisy, stickerbot.Grid{Cols: 8, Rows: 6}, 4},
		{"panorama, only its middle", panorama, stickerbot.Grid{}, 67},
		{"square", image.NewGray(image.Rect(0, 0, 500, 500)), stickerbot.Grid{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var src bytes.Buffer
			require.NoError(t, png.Encode(&src, tt.img))
			sets := &tiles{FakeSets: stickerbottest.NewFakeSets()}
			svc := stickerbot.NewService(stickerbot.Ports{
				Repo: stickerbottest.NewFakeRepo(time.Now), Files: oneFile(src.Bytes()), Converter: imaging.Converter{},
				Sets: sets, Payments: &stickerbottest.FakePayments{},
			}, "most_stickers_bot", stickerbot.Titles{Stickers: "s", Mosaic: "m"})
			u := stickerbot.User{ID: "user-1", TgID: 1}

			p, err := svc.PreviewMosaic(t.Context(), u, stickerbot.MosaicChoice{FileID: "f", Grid: tt.grid})
			require.NoError(t, err)
			_, err = svc.MakeMosaic(t.Context(), u, "f", p.Grid, stickerbot.UseFree)
			require.NoError(t, err)

			require.Equal(t, tt.loss, p.CropLoss)
			shown, err := png.Decode(bytes.NewReader(p.PNG))
			require.NoError(t, err)
			require.NotEqual(t, "*image.Paletted", fmt.Sprintf("%T", shown))
			require.Len(t, sets.png, p.Grid.Tiles())
			middle := image.Pt(stickerbot.TileSize/2, stickerbot.TileSize/2)
			for i, tile := range sets.png {
				made, err := png.Decode(bytes.NewReader(tile))
				require.NoError(t, err)
				want := image.NewRGBA(image.Rect(0, 0, 1, 1))
				draw.Draw(want, want.Rect, image.White, image.Point{}, draw.Src)
				draw.Draw(want, want.Rect, made, middle, draw.Over)
				at := image.Pt(i%p.Grid.Cols, i/p.Grid.Cols).Mul(stickerbot.TileSize).Add(middle)
				require.Equal(t, want.At(0, 0), color.RGBAModel.Convert(shown.At(at.X, at.Y)), "tile %d", i)
			}
		})
	}
}
