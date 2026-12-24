package imaging_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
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

// The preview shows the very picture that «Add» gives the pack: on white or, if a
// white outline or plate would be lost there, on a tint.
func TestPreviewMatchesTheAddedSticker(t *testing.T) {
	halfClear := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	draw.Draw(halfClear, image.Rect(0, 0, 150, 200), image.NewUniform(color.NRGBA{R: 200, G: 40, A: 255}), image.Point{}, draw.Src)
	palette := image.NewPaletted(image.Rect(0, 0, 64, 64), color.Palette{color.Transparent, color.Black})
	palette.SetColorIndex(10, 10, 1)
	opaque := image.NewNRGBA(image.Rect(0, 0, 90, 120))
	draw.Draw(opaque, opaque.Bounds(), image.NewUniform(color.NRGBA{B: 255, A: 255}), image.Point{}, draw.Src)
	white, tint := color.RGBA{R: 255, G: 255, B: 255, A: 255}, color.RGBA{R: 0x7c, G: 0x90, B: 0xa8, A: 255}
	outline := func(o stickerbot.Outline) stickerbot.Style { return stickerbot.Style{Outline: o} }
	text := func(l stickerbot.Lettering) stickerbot.Style {
		return stickerbot.Style{Text: "Ну всё!", Lettering: l}
	}
	all := stickerbot.Style{Outline: stickerbot.OutlineThick, Text: "Ну всё!", Lettering: stickerbot.LetteringPlate}
	tests := []struct {
		name                string
		img                 image.Image
		style               stickerbot.Style
		transparent, cutOut bool
		corner              color.RGBA // at the bottom right, clear in halfClear; zero: not checked
		plate               bool       // it reaches into the clear half
	}{
		{name: "opaque", img: opaque, corner: color.RGBA{B: 255, A: 255}},
		{name: "partly clear", img: halfClear, transparent: true, cutOut: true, corner: white},
		{name: "palette with a clear color", img: palette, transparent: true, cutOut: true, corner: white},
		{name: "very wide", img: image.NewGray(image.Rect(0, 0, 4000, 3))},
		{name: "very tall", img: image.NewGray(image.Rect(0, 0, 1, 3000))},
		{name: "one pixel", img: image.NewGray(image.Rect(0, 0, 1, 1))},
		{name: "thin outline", img: halfClear, style: outline(stickerbot.OutlineThin), transparent: true, cutOut: true, corner: tint},
		{name: "thick outline", img: halfClear, style: outline(stickerbot.OutlineThick), transparent: true, cutOut: true, corner: tint},
		{name: "text with a contour", img: halfClear, style: text(stickerbot.LetteringContour), transparent: true, cutOut: true, corner: white},
		{name: "text on a plate", img: opaque, style: text(stickerbot.LetteringPlate), corner: color.RGBA{B: 255, A: 255}},
		{name: "plate on a partly clear picture", img: halfClear, style: text(stickerbot.LetteringPlate), transparent: true, cutOut: true, corner: tint, plate: true},
		{name: "outline and text", img: halfClear, style: all, transparent: true, cutOut: true, corner: tint, plate: true},
	}
	made := map[string]string{} // the look by the sticker: every one is another picture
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

			pic := stickerbot.Picture{FileID: "f", Style: tt.style}
			preview, err := svc.PreviewSticker(t.Context(), u, pic)
			require.NoError(t, err)
			_, err = svc.AddSticker(t.Context(), u, pic, []string{"🔥"})
			require.NoError(t, err)

			require.Equal(t, []bool{tt.transparent, tt.cutOut}, []bool{preview.Transparent, preview.CutOut})
			require.Len(t, sets.png, 1)
			require.Empty(t, made[string(sets.png[0])], "looks like another one")
			made[string(sets.png[0])] = tt.name
			want, err := imaging.Converter{}.Flatten(t.Context(), sets.png[0], tt.style)
			require.NoError(t, err)
			require.Equal(t, want, preview)
			shown, err := png.Decode(bytes.NewReader(preview.PNG))
			require.NoError(t, err)
			if tt.corner != (color.RGBA{}) {
				last := shown.Bounds().Max.Sub(image.Pt(1, 1))
				require.Equal(t, tt.corner, color.RGBAModel.Convert(shown.At(last.X, last.Y)))
			}
			if tt.plate {
				b := shown.Bounds()
				clearHalf := image.Rect(b.Dx()/2+20, 0, b.Dx(), b.Dy()) // past an outline of the solid one
				require.Greater(t, count(shown, clearHalf, white), 1000, "the plate stands out")
				require.Greater(t, count(shown, clearHalf, tint), 1000, "from the background")
			}
		})
	}
}

// count is how many pixels of img in r have the color c.
func count(img image.Image, r image.Rectangle, c color.RGBA) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if color.RGBAModel.Convert(img.At(x, y)) == c {
				n++
			}
		}
	}
	return n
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
		name        string
		img         image.Image
		grid        stickerbot.Grid // zero: the one offered first
		loss        int             // percent
		transparent bool
	}{
		{"photo, the largest grid", noisy, stickerbot.Grid{Cols: 8, Rows: 6}, 4, true},
		{"panorama, only its middle", panorama, stickerbot.Grid{}, 67, true},
		{"square", image.NewGray(image.Rect(0, 0, 500, 500)), stickerbot.Grid{}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var src bytes.Buffer
			require.NoError(t, png.Encode(&src, tt.img))
			sets := &tiles{FakeSets: stickerbottest.NewFakeSets()}
			u := stickerbot.User{ID: "user-1", TgID: 1}
			repo := stickerbottest.NewFakeRepo(time.Now)
			repo.TgUsers[u.ID] = u.TgID
			svc := stickerbot.NewService(stickerbot.Ports{
				Repo: repo, Files: oneFile(src.Bytes()), Converter: imaging.Converter{},
				Sets: sets, Payments: &stickerbottest.FakePayments{},
			}, "most_stickers_bot", stickerbot.Titles{Stickers: "s", Mosaic: "m"})

			p, err := svc.PreviewMosaic(t.Context(), u, stickerbot.MosaicChoice{FileID: "f", Grid: tt.grid})
			require.NoError(t, err)
			_, err = svc.MakeMosaic(t.Context(), u, "f", p.Grid, stickerbot.UseFree)
			require.NoError(t, err)

			require.Equal(t, tt.loss, p.CropLoss)
			require.Equal(t, tt.transparent, p.Transparent)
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

// sideways is a JPEG stored w×h that its EXIF turns by a quarter.
func sideways(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}))
	// A TIFF header and one IFD entry: Orientation (0x0112), a SHORT, 6.
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	body := append([]byte("Exif\x00\x00"), tiff...)
	app1 := append(binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(body)+2)), body...)
	raw := buf.Bytes()
	return append(append(append([]byte{}, raw[:2]...), app1...), raw[2:]...)
}

// The percent named under the preview is what the picture on it really lacks.
// Red grows from left to right and green from top to bottom, so the colors at
// the preview's edges tell how much of the picture is left.
func TestCropLossMatchesTheCrop(t *testing.T) {
	gradient := func(w, h int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(255 * x / max(1, w-1)), G: uint8(255 * y / max(1, h-1)), A: 255})
			}
		}
		return img
	}
	encode := func(img image.Image) []byte {
		var buf bytes.Buffer
		require.NoError(t, png.Encode(&buf, img))
		return buf.Bytes()
	}
	tests := []struct {
		name          string
		data          []byte
		width, height int // as shown
		turned        bool
	}{
		{"wide panorama", encode(gradient(3000, 100)), 3000, 100, false},
		{"tall panorama", encode(gradient(100, 3000)), 100, 3000, false},
		{"square", encode(gradient(600, 600)), 600, 600, false},
		{"turned by exif", sideways(t, gradient(900, 300)), 300, 900, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := stickerbot.NewService(stickerbot.Ports{
				Repo: stickerbottest.NewFakeRepo(time.Now), Files: oneFile(tt.data), Converter: imaging.Converter{},
				Sets: stickerbottest.NewFakeSets(), Payments: &stickerbottest.FakePayments{},
			}, "most_stickers_bot", stickerbot.Titles{Stickers: "s", Mosaic: "m"})
			for _, g := range stickerbot.Grids(tt.width, tt.height) {
				p, err := svc.PreviewMosaic(t.Context(), stickerbot.User{ID: "user-1", TgID: 1},
					stickerbot.MosaicChoice{FileID: "f", Grid: g})
				require.NoError(t, err)
				require.Equal(t, [2]int{tt.width, tt.height}, [2]int{p.Width, p.Height})

				shown, err := png.Decode(bytes.NewReader(p.PNG))
				require.NoError(t, err)
				at := func(x, y int) color.RGBA { return color.RGBAModel.Convert(shown.At(x, y)).(color.RGBA) }
				b := shown.Bounds()
				right, bottom := at(b.Max.X-1, 0), at(0, b.Max.Y-1)
				across, down := float64(right.R)-float64(at(0, 0).R), float64(bottom.G)-float64(at(0, 0).G)
				if tt.turned { // a quarter turn swaps the gradients and reverses one
					across = float64(at(0, 0).G) - float64(right.G)
					down = float64(bottom.R) - float64(at(0, 0).R)
				}
				kept := across / 255 * down / 255
				require.InDelta(t, p.CropLoss, 100*(1-kept), 2.5, "%s", g)
			}
		})
	}
}
