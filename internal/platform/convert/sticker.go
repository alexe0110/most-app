package convert

import (
	"context"
	"image"
	"image/color"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

// StickerSpec is how StickerPNG finishes a picture. Its lengths are in pixels of
// the finished sticker.
type StickerSpec struct {
	Side      int // of the longer side, exactly
	MaxBytes  int
	Outline   int       // width of the white outline, 0 for none
	Text      string    // drawn at the bottom, empty for none
	Lettering Lettering // of the text
}

// maxOutlineShare is the widest outline taken, as a share of the side. A wider
// one takes too much of the picture's place, and its cost grows with the width.
const maxOutlineShare = 8

func (s StickerSpec) valid() bool {
	return s.Side > 0 && s.Side <= MaxPixels/s.Side && s.MaxBytes > 0 &&
		s.Outline >= 0 && s.Outline <= s.Side/maxOutlineShare && s.Lettering <= LetteringPlate
}

// StickerPNG scales a JPEG, PNG or WEBP image so its longer side is exactly
// spec.Side pixels (Telegram's rule for static stickers), keeps transparency,
// draws the outline and the text of spec and encodes a PNG of at most
// spec.MaxBytes. A full-color PNG that is too big is reduced to 256 colors with
// dithering, which always fits a side of 512 in 512 KB, since one byte per
// pixel is 256 KB before compression.
//
// A picture without a cut-out edge gets no outline. A text that cannot be drawn
// whole is ErrMissingGlyphs or ErrTextDoesNotFit.
func StickerPNG(ctx context.Context, img []byte, spec StickerSpec) ([]byte, error) {
	if !spec.valid() {
		return nil, ErrInvalidTarget
	}
	return runBytes(ctx, func(ctx context.Context) ([]byte, error) {
		src, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pic, err := stickerPicture(ctx, src, spec)
		if err != nil {
			return nil, err
		}
		if err := drawText(pic, spec.Text, spec.Lettering); err != nil {
			return nil, err
		}
		return fitPNG(ctx, pic, spec.MaxBytes)
	})
}

// stickerPicture is src at the sticker's size, with its outline if it has an
// edge for one.
func stickerPicture(ctx context.Context, src image.Image, spec StickerSpec) (*image.NRGBA, error) {
	b := src.Bounds()
	if spec.Outline > 0 && !isOpaque(src) {
		w, h := fitSide(b, spec.Side-2*spec.Outline)
		pic := resize(src, b, w, h)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if out, ok := outlined(pic, spec.Outline); ok {
			return out, ctx.Err()
		}
	}
	w, h := fitSide(b, spec.Side)
	return resize(src, b, w, h), ctx.Err()
}

// Flattened is a picture put on a background and what of it was see-through
// before.
type Flattened struct {
	PNG         []byte
	Transparent bool // it had pixels that are not opaque
	CutOut      bool // it had both solid and clear pixels, an edge for an outline
}

// FlattenPNG puts a PNG on a background of an opaque color, for a place that shows
// no transparency.
func FlattenPNG(ctx context.Context, img []byte, back color.Color) (Flattened, error) {
	var seen Flattened // of the render's goroutine until it returned nil
	out, err := runBytes(ctx, func(context.Context) ([]byte, error) {
		src, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		flat := flatten(src, back)
		seen.Transparent = flat != src
		seen.CutOut = seen.Transparent && hasCutOut(alphaOf(src))
		return encodePNG(flat)
	})
	if err != nil {
		return Flattened{}, err
	}
	seen.PNG = out
	return seen, nil
}

// ThumbnailPNG fits the whole JPEG, PNG or WEBP image into a transparent
// square of side pixels, in the middle and with its proportions kept, and
// encodes a PNG of at most maxBytes.
func ThumbnailPNG(ctx context.Context, img []byte, side, maxBytes int) ([]byte, error) {
	if side <= 0 || side > MaxPixels/side || maxBytes <= 0 {
		return nil, ErrInvalidTarget
	}
	return runBytes(ctx, func(ctx context.Context) ([]byte, error) {
		src, err := decodeUpright(img)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		w, h := fitSide(src.Bounds(), side)
		canvas := image.NewNRGBA(image.Rect(0, 0, side, side))
		at := image.Pt((side-w)/2, (side-h)/2)
		draw.Draw(canvas, image.Rect(0, 0, w, h).Add(at), resize(src, src.Bounds(), w, h), image.Point{}, draw.Src)
		return fitPNG(ctx, canvas, maxBytes)
	})
}

// fitSide is the size of b scaled so its longer side is exactly side.
func fitSide(b image.Rectangle, side int) (w, h int) {
	if b.Dx() > b.Dy() {
		return side, max(1, b.Dy()*side/b.Dx())
	}
	return max(1, b.Dx()*side/b.Dy()), side
}

// TilesPNG crops the image's center to the proportions of a cols×rows grid,
// scales it to tiles of size×size and returns them as PNGs, row by row.
func TilesPNG(ctx context.Context, img []byte, cols, rows, size, maxBytes int) ([][]byte, error) {
	if !validTiles(cols, rows, size, maxBytes) {
		return nil, ErrInvalidTarget
	}
	var tiles [][]byte
	err := run(ctx, func(ctx context.Context) error {
		full, err := tiledImage(ctx, img, cols, rows, size)
		if err != nil {
			return err
		}
		for r := range rows {
			for c := range cols {
				if err := ctx.Err(); err != nil {
					return err
				}
				tile := full.SubImage(image.Rect(c*size, r*size, (c+1)*size, (r+1)*size))
				out, err := fitPNG(ctx, tile, maxBytes)
				if err != nil {
					return err
				}
				tiles = append(tiles, out)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tiles, nil
}

// TilesPreviewPNG draws the tiles that TilesPNG would cut, put back together on
// white (a photo shows no transparency) with lines where they meet, as a PNG of
// cols*size×rows*size pixels and at most maxBytes. It reports whether the tiles
// have transparent pixels, like FlattenPNG.
func TilesPreviewPNG(ctx context.Context, img []byte, cols, rows, size, maxBytes int) ([]byte, bool, error) {
	if !validTiles(cols, rows, size, maxBytes) {
		return nil, false, ErrInvalidTarget
	}
	var transparent bool // of the render's goroutine until it returned nil
	out, err := runBytes(ctx, func(ctx context.Context) ([]byte, error) {
		full, err := tiledImage(ctx, img, cols, rows, size)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b := full.Bounds()
		sheet := image.NewRGBA(b)
		flat := flatten(full, color.White)
		transparent = flat != image.Image(full)
		draw.Draw(sheet, b, flat, b.Min, draw.Src)
		drawGrid(sheet, size)
		return fitPNG(ctx, sheet, maxBytes)
	})
	if err != nil {
		return nil, false, err
	}
	return out, transparent, nil
}

func validTiles(cols, rows, size, maxBytes int) bool {
	return cols > 0 && rows > 0 && size > 0 && maxBytes > 0 &&
		cols <= MaxPixels/size && rows <= MaxPixels/size && cols*size <= MaxPixels/(rows*size)
}

// tiledImage is the picture as a mosaic of cols×rows tiles shows it, in one
// piece. The tiles and their preview both come from here, so the preview cannot
// show another crop.
func tiledImage(ctx context.Context, img []byte, cols, rows, size int) (*image.NRGBA, error) {
	src, err := decodeUpright(img)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return resize(src, centerCrop(src.Bounds(), cols, rows), cols*size, rows*size), nil
}

// drawGrid draws a line between the tiles of size×size: a dark pixel on one
// side and a light one on the other, to be seen on any picture.
func drawGrid(dst draw.Image, size int) {
	b := dst.Bounds()
	dark, light := image.NewUniform(color.Black), image.NewUniform(color.White)
	for x := b.Min.X + size; x < b.Max.X; x += size {
		draw.Draw(dst, image.Rect(x-1, b.Min.Y, x, b.Max.Y), dark, image.Point{}, draw.Src)
		draw.Draw(dst, image.Rect(x, b.Min.Y, x+1, b.Max.Y), light, image.Point{}, draw.Src)
	}
	for y := b.Min.Y + size; y < b.Max.Y; y += size {
		draw.Draw(dst, image.Rect(b.Min.X, y-1, b.Max.X, y), dark, image.Point{}, draw.Src)
		draw.Draw(dst, image.Rect(b.Min.X, y, b.Max.X, y+1), light, image.Point{}, draw.Src)
	}
}

// centerCrop is the largest rectangle in the middle of b with proportions cols:rows.
func centerCrop(b image.Rectangle, cols, rows int) image.Rectangle {
	w, h := b.Dx(), b.Dy()
	if w*rows > h*cols { // wider than the grid: cut the sides
		cw := max(1, h*cols/rows)
		x := b.Min.X + (w-cw)/2
		return image.Rect(x, b.Min.Y, x+cw, b.Max.Y)
	}
	ch := max(1, w*rows/cols)
	y := b.Min.Y + (h-ch)/2
	return image.Rect(b.Min.X, y, b.Max.X, y+ch)
}

// resize uses the high-quality kernel when its scratch memory is bounded.
func resize(src image.Image, r image.Rectangle, w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	stickerScaler(r.Dx(), r.Dy(), w, h).Scale(dst, dst.Bounds(), src, r, xdraw.Src, nil)
	return dst
}

const maxStickerKernelScratch = 128 << 20

func stickerScaler(sw, sh, dw, dh int) xdraw.Scaler {
	// CatmullRom uses a [4]float64 intermediate pixel for every source row
	// and destination column. Its support of 2 needs at most 4*max(src,dst)+
	// 2*dst contributions per axis (16 bytes each) and a 24-byte source
	// entry per destination coordinate on 64-bit platforms. Even with a
	// bounded pixel count, long narrow images can exhaust these buffers.
	// The supported dimensions make these uint64 products overflow-safe.
	tmp := 32 * uint64(dw) * uint64(sh)
	dstAxes := uint64(dw) + uint64(dh)
	contributions := 4*(uint64(max(sw, dw))+uint64(max(sh, dh))) + 2*dstAxes
	if tmp+16*contributions+24*dstAxes > maxStickerKernelScratch {
		return xdraw.ApproxBiLinear
	}
	return xdraw.CatmullRom
}

// fitPNG encodes img as PNG within maxBytes: full color if it fits, else 256
// colors with Floyd–Steinberg dithering; ErrImageTooLarge if even that does
// not fit.
func fitPNG(ctx context.Context, img image.Image, maxBytes int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := encodePNG(img)
	if err != nil || len(out) <= maxBytes {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := img.Bounds()
	pal := image.NewPaletted(b, medianCut(img, 256))
	draw.FloydSteinberg.Draw(pal, b, img, b.Min)
	out, err = encodePNG(pal)
	if err != nil {
		return nil, err
	}
	if len(out) > maxBytes {
		return nil, ErrImageTooLarge
	}
	return out, nil
}

// medianCut builds a palette of at most n colors for img by splitting the box
// of its colors along the widest channel, alpha included, until there are n
// boxes. It samples about 256 pixels per side, so the cost does not grow with
// the image.
func medianCut(img image.Image, n int) color.Palette {
	pixels := samplePixels(img)
	boxes := [][]color.NRGBA{pixels}
	for len(boxes) < n {
		i, ch := widestBox(boxes)
		if i < 0 {
			break
		}
		box := boxes[i]
		sortByChannel(box, ch)
		mid := len(box) / 2
		boxes[i] = box[:mid]
		boxes = append(boxes, box[mid:])
	}
	pal := make(color.Palette, 0, len(boxes))
	for _, box := range boxes {
		pal = append(pal, average(box))
	}
	return pal
}

func samplePixels(img image.Image) []color.NRGBA {
	b := img.Bounds()
	step := max(1, max(b.Dx(), b.Dy())/256)
	out := make([]color.NRGBA, 0, (b.Dx()/step+1)*(b.Dy()/step+1))
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			out = append(out, color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA))
		}
	}
	return out
}

// widestBox finds the box with the largest channel range that can be split,
// and that channel; -1 if none can.
func widestBox(boxes [][]color.NRGBA) (int, int) {
	best, bestCh, bestRange := -1, 0, 0
	for i, box := range boxes {
		if len(box) < 2 {
			continue
		}
		for ch := range 4 {
			lo, hi := 255, 0
			for _, c := range box {
				v := channel(c, ch)
				lo, hi = min(lo, v), max(hi, v)
			}
			if hi-lo > bestRange {
				best, bestCh, bestRange = i, ch, hi-lo
			}
		}
	}
	return best, bestCh
}

func channel(c color.NRGBA, ch int) int {
	switch ch {
	case 0:
		return int(c.R)
	case 1:
		return int(c.G)
	case 2:
		return int(c.B)
	default:
		return int(c.A)
	}
}

// sortByChannel orders the box by one channel with a counting sort.
func sortByChannel(box []color.NRGBA, ch int) {
	var buckets [256][]color.NRGBA
	for _, c := range box {
		v := channel(c, ch)
		buckets[v] = append(buckets[v], c)
	}
	i := 0
	for _, bucket := range buckets {
		i += copy(box[i:], bucket)
	}
}

func average(box []color.NRGBA) color.NRGBA {
	var r, g, b, a int
	for _, c := range box {
		r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+int(c.A)
	}
	n := max(1, len(box))
	return color.NRGBA{R: uint8(r / n), G: uint8(g / n), B: uint8(b / n), A: uint8(a / n)}
}
