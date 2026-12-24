package convert

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
	xdraw "golang.org/x/image/draw"
)

const (
	stickerSide  = 512
	stickerLimit = 512 * 1024
)

var plainSticker = StickerSpec{Side: stickerSide, MaxBytes: stickerLimit}

func encodeTest(t *testing.T, img image.Image, asJPEG bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if asJPEG {
		require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}))
	} else {
		require.NoError(t, png.Encode(&buf, img))
	}
	return buf.Bytes()
}

// noise is the worst case for PNG compression.
func noise(w, h int, alpha bool) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.IntN(256))
		if !alpha && i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	return img
}

func TestStickerPNGSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		img          image.Image
		jpeg         bool
		outline      int
		text         string
		wantW, wantH int
	}{
		{"landscape noise", noise(1600, 900, false), true, 0, "", 512, 288},
		{"portrait transparent noise", noise(300, 1000, true), false, 0, "", 153, 512},
		{"small square is scaled up", noise(64, 64, false), false, 0, "", 512, 512},
		{"thin line", noise(2000, 3, false), false, 0, "", 512, 1},
		{"noise with an outline and a text", noise(512, 512, true), false, 16, "Щука", 512, 512},
		{"landscape with an outline", clearSides(1600, 900), false, 16, "", 512, 302},
		{"portrait with an outline", clearSides(300, 1000), false, 64, "", 243, 512},
		{"thin line with an outline", clearSides(2000, 3), false, 16, "", 512, 33},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spec := StickerSpec{Side: stickerSide, MaxBytes: stickerLimit, Outline: tt.outline, Text: tt.text}
			out, err := StickerPNG(context.Background(), encodeTest(t, tt.img, tt.jpeg), spec)
			require.NoError(t, err)
			require.LessOrEqual(t, len(out), stickerLimit)
			cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
			require.NoError(t, err)
			require.Equal(t, "png", format)
			require.Equal(t, tt.wantW, cfg.Width)
			require.Equal(t, tt.wantH, cfg.Height)
		})
	}
}

// The preview and the added sticker are two renders of one picture.
func TestStickerPNGRepeats(t *testing.T) {
	t.Parallel()
	data := encodeTest(t, clearSides(300, 200), false)
	for _, l := range []Lettering{LetteringContour, LetteringPlate} {
		spec := StickerSpec{Side: stickerSide, MaxBytes: stickerLimit, Outline: 16, Text: "Ну всё, я пошёл", Lettering: l}
		first, err := StickerPNG(t.Context(), data, spec)
		require.NoError(t, err)
		second, err := StickerPNG(t.Context(), data, spec)
		require.NoError(t, err)
		require.True(t, bytes.Equal(first, second), "lettering %d", l)
	}
}

// Nothing to draw, or no edge to outline: the sticker is the scaled picture.
func TestStickerPNGPlain(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		img     image.Image
		outline int
		text    string
	}{
		{"zero style, opaque", noise(700, 300, false), 0, ""},
		{"zero style, transparent", slope(300, 700, true), 0, ""},
		{"blank text", clearSides(300, 700), 0, " \n\t "},
		{"outline of an opaque picture", slope(700, 300, false), 16, ""},
		{"outline of glass", filled(300, 200, color.NRGBA{R: 255, A: 200}), 16, ""},
		{"outline of a faint glow", filled(300, 200, color.NRGBA{R: 255, A: 100}), 16, ""},
		{"outline of nothing", filled(300, 200, empty), 16, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w, h := fitSide(tt.img.Bounds(), stickerSide)
			want, err := fitPNG(t.Context(), resize(tt.img, tt.img.Bounds(), w, h), stickerLimit)
			require.NoError(t, err)
			spec := StickerSpec{Side: stickerSide, MaxBytes: stickerLimit, Outline: tt.outline, Text: tt.text}
			got, err := StickerPNG(t.Context(), encodeTest(t, tt.img, false), spec)
			require.NoError(t, err)
			require.True(t, bytes.Equal(want, got))
		})
	}
}

func TestStickerPNGKeepsTransparency(t *testing.T) {
	t.Parallel()
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	img.Set(50, 50, color.NRGBA{R: 255, A: 255})
	out, err := StickerPNG(context.Background(), encodeTest(t, img, false), plainSticker)
	require.NoError(t, err)
	dec, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	_, _, _, a := dec.At(0, 0).RGBA()
	require.Zero(t, a)
}

func TestStickerPNGRejects(t *testing.T) {
	t.Parallel()
	valid := encodeTest(t, noise(30, 20, true), false)
	tests := []struct {
		name string
		data []byte
		spec StickerSpec
		want error
	}{
		{"not an image", []byte("not an image"), plainSticker, ErrUnsupportedFormat},
		{"no side", valid, StickerSpec{MaxBytes: stickerLimit}, ErrInvalidTarget},
		{"no bytes", valid, StickerSpec{Side: stickerSide}, ErrInvalidTarget},
		{"negative outline", valid, StickerSpec{Side: stickerSide, MaxBytes: stickerLimit, Outline: -1}, ErrInvalidTarget},
		{"outline too wide", valid, StickerSpec{Side: stickerSide, MaxBytes: stickerLimit, Outline: 65}, ErrInvalidTarget},
		{"unknown lettering", valid, StickerSpec{Side: stickerSide, MaxBytes: stickerLimit, Lettering: 2}, ErrInvalidTarget},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := StickerPNG(t.Context(), tt.data, tt.spec)
			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestFlattenPNG(t *testing.T) {
	t.Parallel()
	glass := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	draw.Draw(glass, image.Rect(0, 0, 20, 20), image.NewUniform(color.NRGBA{R: 255, A: 128}), image.Point{}, draw.Src)
	tests := []struct {
		name        string
		img         image.Image
		jpeg        bool
		transparent bool
		cutOut      bool
	}{
		{"opaque", noise(300, 200, false), false, false, false},
		{"jpeg", noise(300, 200, false), true, false, false},
		{"see-through and empty", glass, false, true, true},
		{"see-through all over", filled(40, 20, color.NRGBA{R: 255, A: 200}), false, true, false},
		{"faint all over", filled(40, 20, color.NRGBA{R: 255, A: 100}), false, true, false},
		{"nothing but transparency", filled(40, 20, empty), false, true, false},
		{"reduced to a palette", noise(512, 512, true), false, true, true},
		{"thin line", noise(2000, 3, false), false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sticker, err := StickerPNG(t.Context(), encodeTest(t, tt.img, tt.jpeg), plainSticker)
			require.NoError(t, err)

			src, err := png.Decode(bytes.NewReader(sticker))
			require.NoError(t, err)
			for _, back := range []color.NRGBA{white, {R: 10, G: 120, B: 230, A: 255}} {
				out, err := FlattenPNG(t.Context(), sticker, back)

				require.NoError(t, err)
				require.Equal(t, tt.transparent, out.Transparent)
				require.Equal(t, tt.cutOut, out.CutOut)
				got, err := png.Decode(bytes.NewReader(out.PNG))
				require.NoError(t, err)
				requireOn(t, src, back, got)
			}
		})
	}
	_, err := FlattenPNG(t.Context(), []byte("not an image"), white)
	require.ErrorIs(t, err, ErrUnsupportedFormat)
}

// requireOn checks that got is src on a background, to one of 256 levels.
func requireOn(t *testing.T, src image.Image, back color.NRGBA, got image.Image) {
	t.Helper()
	require.Equal(t, src.Bounds(), got.Bounds())
	for y := range src.Bounds().Dy() {
		for x := range src.Bounds().Dx() {
			r, g, b, a := src.At(x, y).RGBA()
			gr, gg, gb, ga := got.At(x, y).RGBA()
			off := uint32(0)
			for _, ch := range [][3]uint32{{r, uint32(back.R), gr}, {g, uint32(back.G), gg}, {b, uint32(back.B), gb}} {
				want := ch[0] + (0xffff-a)*ch[1]/0xff // what shows through a premultiplied color
				off = max(off, max(want, ch[2])-min(want, ch[2]))
			}
			if ga != 0xffff || off > 0x101 {
				t.Fatalf("%d,%d: %v on %v is not %v", x, y, src.At(x, y), back, got.At(x, y))
			}
		}
	}
}

func TestThumbnailPNG(t *testing.T) {
	t.Parallel()
	const side, limit = 100, 128 * 1024
	opaque := func(w, h int) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{R: 255, A: 255}), image.Point{}, draw.Src)
		return img
	}
	tests := []struct {
		name  string
		img   image.Image
		jpeg  bool
		limit int
		want  image.Rectangle // where the picture is; transparent around it
	}{
		{"sticker", opaque(512, 512), false, limit, image.Rect(0, 0, 100, 100)},
		{"wide", opaque(512, 256), false, limit, image.Rect(0, 25, 100, 75)},
		{"wide jpeg", opaque(512, 256), true, limit, image.Rect(0, 25, 100, 75)},
		{"tall", opaque(128, 512), false, limit, image.Rect(37, 0, 62, 100)},
		{"tiny is scaled up", opaque(2, 1), false, limit, image.Rect(0, 25, 100, 75)},
		{"one pixel", opaque(1, 1), false, limit, image.Rect(0, 0, 100, 100)},
		{"thin line", opaque(2000, 3), false, limit, image.Rect(0, 49, 100, 50)},
		{"noise", noise(512, 512, false), false, limit, image.Rect(0, 0, 100, 100)},
		{"noise over the limit in full color", noise(512, 512, false), false, 20 * 1024, image.Rect(0, 0, 100, 100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := ThumbnailPNG(t.Context(), encodeTest(t, tt.img, tt.jpeg), side, tt.limit)
			require.NoError(t, err)
			require.LessOrEqual(t, len(out), tt.limit)
			dec, err := png.Decode(bytes.NewReader(out))
			require.NoError(t, err)
			require.Equal(t, image.Rect(0, 0, side, side), dec.Bounds())
			for y := range side {
				for x := range side {
					_, _, _, a := dec.At(x, y).RGBA()
					require.Equal(t, image.Pt(x, y).In(tt.want), a == 0xffff, "%d,%d", x, y)
					require.True(t, a == 0 || a == 0xffff, "%d,%d", x, y)
				}
			}
		})
	}
	_, err := ThumbnailPNG(t.Context(), encodeTest(t, noise(512, 512, true), false), side, 1024)
	require.ErrorIs(t, err, ErrImageTooLarge)
	_, err = ThumbnailPNG(t.Context(), []byte("not an image"), side, limit)
	require.ErrorIs(t, err, ErrUnsupportedFormat)
	_, err = ThumbnailPNG(t.Context(), []byte("x"), 0, limit)
	require.ErrorIs(t, err, ErrInvalidTarget)
}

func TestStickerScaler(t *testing.T) {
	for _, tt := range []struct {
		name           string
		sw, sh, dw, dh int
		want           xdraw.Scaler
	}{
		{"25 Mpx sticker", 5000, 5000, 512, 512, xdraw.CatmullRom},
		{"50 tiles", 5000, 2500, 1000, 500, xdraw.CatmullRom},
		{"wide", MaxPixels, 1, 512, 1, xdraw.ApproxBiLinear},
		{"tall", 1, MaxPixels, 1, 512, xdraw.ApproxBiLinear},
		{"large intermediate", 5, MaxPixels / 5, 1000, 500, xdraw.ApproxBiLinear},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.True(t, stickerScaler(tt.sw, tt.sh, tt.dw, tt.dh) == tt.want)
		})
	}
}

// longImage supplies extreme dimensions without allocating a huge frame.
type longImage struct{ bounds image.Rectangle }

func (i longImage) Bounds() image.Rectangle { return i.bounds }
func (i longImage) ColorModel() color.Model { return color.NRGBAModel }
func (i longImage) RGBA64At(x, y int) color.RGBA64 {
	return color.RGBA64Model.Convert(i.At(x, y)).(color.RGBA64)
}
func (i longImage) At(x, y int) color.Color {
	if max(x, y) < MaxPixels/2 {
		return color.NRGBA{R: 255, A: 128}
	}
	return color.NRGBA{}
}

func TestResizeExtremeAspectKeepsAlpha(t *testing.T) {
	for _, tt := range []struct {
		src, dst image.Rectangle
	}{
		{image.Rect(0, 0, MaxPixels, 1), image.Rect(0, 0, 512, 1)},
		{image.Rect(0, 0, 1, MaxPixels), image.Rect(0, 0, 1, 512)},
	} {
		img := resize(longImage{tt.src}, tt.src, tt.dst.Dx(), tt.dst.Dy())
		require.Equal(t, tt.dst, img.Bounds())
		require.Equal(t, color.NRGBA{R: 255, A: 128}, img.NRGBAAt(0, 0))
		require.Equal(t, color.NRGBA{}, img.NRGBAAt(tt.dst.Max.X-1, tt.dst.Max.Y-1))
	}
}

func TestStickerRenderCanceled(t *testing.T) {
	data := encodeTest(t, image.NewRGBA(image.Rect(0, 0, 10, 10)), false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	spec := StickerSpec{Side: stickerSide, MaxBytes: stickerLimit, Outline: 16, Text: "Щука"}
	for _, s := range []StickerSpec{plainSticker, spec} {
		_, err := StickerPNG(ctx, data, s)
		require.ErrorIs(t, err, ErrTimeout)
	}
	_, err := TilesPNG(ctx, data, 2, 1, 100, stickerLimit)
	require.ErrorIs(t, err, ErrTimeout)
	_, _, err = TilesPreviewPNG(ctx, data, 2, 1, 100, stickerLimit)
	require.ErrorIs(t, err, ErrTimeout)
	_, err = ThumbnailPNG(ctx, data, 100, stickerLimit)
	require.ErrorIs(t, err, ErrTimeout)
}

func TestTilesPNG(t *testing.T) {
	t.Parallel()
	colors := []color.NRGBA{
		{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255},
		{R: 255, G: 255, A: 128}, {}, {R: 255, B: 255, A: 255},
	}
	// A 400x200 source has 50 pixels of excess width on either side.
	img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for i, c := range colors {
		x, y := 50+(i%3)*100, (i/3)*100
		draw.Draw(img, image.Rect(x, y, x+100, y+100), image.NewUniform(c), image.Point{}, draw.Src)
	}
	data := encodeTest(t, img, false)
	tiles, err := TilesPNG(t.Context(), data, 3, 2, 100, stickerLimit)
	require.NoError(t, err)
	require.Len(t, tiles, len(colors))
	for i, tile := range tiles {
		dec, err := png.Decode(bytes.NewReader(tile))
		require.NoError(t, err)
		require.Equal(t, image.Rect(0, 0, 100, 100), dec.Bounds())
		for _, p := range []image.Point{{X: 10, Y: 10}, {X: 50, Y: 50}, {X: 90, Y: 90}} {
			require.Equal(t, colors[i], color.NRGBAModel.Convert(dec.At(p.X, p.Y)), "tile %d, pixel %v", i, p)
		}
	}
}

func TestTilesPNGExifOrientation(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	colors := []color.RGBA{
		{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255},
		{R: 255, G: 255, A: 255}, {R: 255, B: 255, A: 255}, {G: 255, B: 255, A: 255},
	}
	for i, c := range colors {
		x, y := (i%3)*100, (i/3)*100
		draw.Draw(img, image.Rect(x, y, x+100, y+100), image.NewUniform(c), image.Point{}, draw.Src)
	}
	tiles, err := TilesPNG(t.Context(), jpegWithOrientation(t, img, 6), 2, 3, 100, stickerLimit)
	require.NoError(t, err)
	require.Len(t, tiles, 6)
	for i, source := range []int{3, 0, 4, 1, 5, 2} {
		dec, err := png.Decode(bytes.NewReader(tiles[i]))
		require.NoError(t, err)
		got := color.RGBAModel.Convert(dec.At(50, 50)).(color.RGBA)
		want := colors[source]
		require.InDelta(t, want.R, got.R, 4, "tile %d red", i)
		require.InDelta(t, want.G, got.G, 4, "tile %d green", i)
		require.InDelta(t, want.B, got.B, 4, "tile %d blue", i)
		require.Equal(t, want.A, got.A)
	}
}

// slope gives every place of the picture its own color, so a shifted, swapped or
// rescaled tile shows; its right half fades out if fade is set.
func slope(w, h int, fade bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{R: uint8(255 * x / w), G: uint8(255 * y / h), B: uint8(x), A: 255}
			if fade && x > w/2 {
				c.A = uint8(255 - 255*y/h)
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// Every tile is where the preview shows it: same crop, same order, on white,
// with a line on the edges the tiles share.
func TestTilesPreviewPNG(t *testing.T) {
	t.Parallel()
	const size, limit = 40, 2 << 20
	tests := []struct {
		name        string
		data        []byte
		cols, rows  int
		transparent bool
	}{
		{"exact fit", encodeTest(t, slope(300, 200, false), false), 3, 2, false},
		{"panorama, the sides are cut", encodeTest(t, slope(3000, 100, false), false), 10, 1, false},
		{"square, the sides are cut", encodeTest(t, slope(200, 200, false), false), 2, 4, false},
		{"square, the top and the bottom are cut", encodeTest(t, slope(200, 200, false), false), 4, 3, false},
		{"transparent", encodeTest(t, slope(320, 240, true), false), 4, 3, true},
		{"transparent only where it is cut off", encodeTest(t, clearSides(300, 100), false), 1, 1, false},
		{"nothing but transparency", encodeTest(t, image.NewNRGBA(image.Rect(0, 0, 90, 90)), false), 3, 3, true},
		{"turned by exif", jpegWithOrientation(t, slope(300, 200, false), 6), 2, 3, false},
		{"smaller than its tiles", encodeTest(t, slope(5, 3, false), false), 5, 3, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tiles, err := TilesPNG(t.Context(), tt.data, tt.cols, tt.rows, size, limit)
			require.NoError(t, err)

			out, transparent, err := TilesPreviewPNG(t.Context(), tt.data, tt.cols, tt.rows, size, limit)

			require.NoError(t, err)
			require.Equal(t, tt.transparent, transparent)
			require.LessOrEqual(t, len(out), limit)
			got, err := png.Decode(bytes.NewReader(out))
			require.NoError(t, err)
			require.Equal(t, image.Rect(0, 0, tt.cols*size, tt.rows*size), got.Bounds())
			for i, tile := range tiles {
				flat, err := FlattenPNG(t.Context(), tile, white)
				require.NoError(t, err)
				want, err := png.Decode(bytes.NewReader(flat.PNG))
				require.NoError(t, err)
				at := image.Pt(i%tt.cols*size, i/tt.cols*size)
				for y := 1; y < size-1; y++ {
					for x := 1; x < size-1; x++ {
						c, shown := color.RGBAModel.Convert(want.At(x, y)), color.RGBAModel.Convert(got.At(at.X+x, at.Y+y))
						if c != shown {
							t.Fatalf("tile %d at %d,%d: want %v, the preview has %v", i, x, y, c, shown)
						}
					}
				}
			}
			for x := size; x < tt.cols*size; x += size {
				require.Equal(t, []color.Gray{{0}, {255}}, grays(got, image.Pt(x-1, size/2), image.Pt(x, size/2)), "line at x %d", x)
			}
			for y := size; y < tt.rows*size; y += size {
				require.Equal(t, []color.Gray{{0}, {255}}, grays(got, image.Pt(size/2, y-1), image.Pt(size/2, y)), "line at y %d", y)
			}
		})
	}
}

// clearSides is opaque in its middle half and transparent on both sides of it.
func clearSides(w, h int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, image.Rect(w/4, 0, w-w/4, h), image.Black, image.Point{}, draw.Src)
	return img
}

func grays(img image.Image, points ...image.Point) []color.Gray {
	out := make([]color.Gray, len(points))
	for i, p := range points {
		out[i] = color.GrayModel.Convert(img.At(p.X, p.Y)).(color.Gray)
	}
	return out
}

func TestTilesPreviewPNG_rejects(t *testing.T) {
	t.Parallel()
	valid := encodeTest(t, noise(300, 200, false), false)
	tests := []struct {
		name                       string
		data                       []byte
		cols, rows, size, maxBytes int
		want                       error
	}{
		{"not an image", []byte("nope"), 2, 1, 100, stickerLimit, ErrUnsupportedFormat},
		{"no columns", valid, 0, 1, 100, stickerLimit, ErrInvalidTarget},
		{"too many pixels", valid, MaxPixels, 2, 1, stickerLimit, ErrInvalidTarget},
		{"cannot fit", valid, 3, 2, 100, 1024, ErrImageTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := TilesPreviewPNG(t.Context(), tt.data, tt.cols, tt.rows, tt.size, tt.maxBytes)
			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestCenterCrop(t *testing.T) {
	t.Parallel()
	tests := []struct {
		b          image.Rectangle
		cols, rows int
		want       image.Rectangle
	}{
		{image.Rect(0, 0, 900, 400), 2, 1, image.Rect(50, 0, 850, 400)},
		{image.Rect(0, 0, 400, 900), 1, 1, image.Rect(0, 250, 400, 650)},
		{image.Rect(0, 0, 300, 200), 3, 2, image.Rect(0, 0, 300, 200)},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, centerCrop(tt.b, tt.cols, tt.rows))
	}
}

func TestMedianCutPalette(t *testing.T) {
	t.Parallel()
	pal := medianCut(noise(200, 200, true), 256)
	require.Len(t, pal, 256)
	flat := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	require.Len(t, medianCut(flat, 256), 1, "one color needs one entry")
}
