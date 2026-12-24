package convert

import (
	"image"
	"image/draw"
	"math"
)

// solidAlpha is the least alpha of a solid pixel: the outline follows the solid
// ones, so a faint shadow or glow does not get an outline of its own.
const solidAlpha = 128

// outlined puts a white outline of width pixels behind pic, on a canvas larger
// by width on every side, so the outline is never cropped. ok is false for a
// picture without a cut-out edge: around an opaque photo it would be a frame.
func outlined(pic *image.NRGBA, width int) (canvas *image.NRGBA, ok bool) {
	if !hasCutOut(alphaOf(pic)) {
		return nil, false
	}
	b := pic.Bounds()
	canvas = image.NewNRGBA(image.Rect(0, 0, b.Dx()+2*width, b.Dy()+2*width))
	for y := range b.Dy() { // by rows of bytes: draw.Draw rounds the colors of faint pixels
		copy(canvas.Pix[canvas.PixOffset(width, width+y):], pic.Pix[y*pic.Stride:][:4*b.Dx()])
	}
	underlayWhite(canvas, dilate(alphaOf(canvas), width))
	return canvas, true
}

func alphaOf(img image.Image) *image.Alpha {
	b := img.Bounds()
	mask := image.NewAlpha(b)
	draw.Draw(mask, b, img, b.Min, draw.Src)
	return mask
}

// hasCutOut reports whether the mask has both solid and clear pixels, that is an
// edge for an outline to follow.
func hasCutOut(mask *image.Alpha) bool {
	var solid, faint bool
	for _, a := range mask.Pix {
		if a >= solidAlpha {
			solid = true
		} else {
			faint = true
		}
		if solid && faint {
			return true
		}
	}
	return false
}

// dilate is the area within r pixels of the solid pixels of mask, with a smooth
// edge. Distances are exact: for every pixel the nearest solid one is looked up
// in each of the 2r+1 rows it can be in, which costs the same for any picture.
func dilate(mask *image.Alpha, r int) *image.Alpha {
	w, h := mask.Rect.Dx(), mask.Rect.Dy()
	rows := rowDistances(mask, r+1)
	out := image.NewAlpha(mask.Rect)
	nearest := make([]int32, w)
	for y := range h {
		for x := range nearest {
			nearest[x] = math.MaxInt32
		}
		for other := max(0, y-r); other <= min(h-1, y+r); other++ {
			dy2 := int32((other - y) * (other - y))
			for x, dx2 := range rows[other*w : (other+1)*w] {
				nearest[x] = min(nearest[x], dx2+dy2)
			}
		}
		for x, d2 := range nearest {
			out.Pix[y*out.Stride+x] = coverage(d2, r)
		}
	}
	return out
}

// rowDistances is, for every pixel, the squared distance to the nearest solid
// pixel of its own row, at most far².
func rowDistances(mask *image.Alpha, far int) []int32 {
	w, h := mask.Rect.Dx(), mask.Rect.Dy()
	out := make([]int32, w*h)
	for y := range h {
		alpha, row := mask.Pix[y*mask.Stride:][:w], out[y*w:][:w]
		d := far
		for x := range row {
			d = min(d+1, far)
			if alpha[x] >= solidAlpha {
				d = 0
			}
			row[x] = int32(d)
		}
		d = far
		for x := w - 1; x >= 0; x-- {
			d = min(d+1, far, int(row[x]))
			row[x] = int32(d * d)
		}
	}
	return out
}

// coverage is 255 up to the distance r from a solid pixel and falls to 0 over
// the next pixel, which smooths the edge.
func coverage(d2 int32, r int) uint8 {
	far := int32(r + 1)
	switch {
	case d2 >= far*far:
		return 0
	case d2 <= int32(r*r):
		return 255
	default:
		return uint8(math.Round(255 * (float64(far) - math.Sqrt(float64(d2)))))
	}
}

// underlayWhite puts white of the given coverage behind pic. Pixels that are
// opaque or get no white stay as they are, to the bit.
func underlayWhite(pic *image.NRGBA, white *image.Alpha) {
	for i, cover := range white.Pix { // both start at 0,0 and have no gaps between rows
		px := pic.Pix[4*i:][:4]
		a, under := int(px[3]), int(cover)
		if a == 255 || under == 0 {
			continue
		}
		own, added := a*255, under*(255-a) // the shares of the two colors
		total := own + added
		for ch := range 3 {
			px[ch] = uint8((int(px[ch])*own + 255*added + total/2) / total)
		}
		px[3] = uint8((total + 127) / 255)
	}
}
