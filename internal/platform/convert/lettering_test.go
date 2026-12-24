package convert

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMissingGlyphs(t *testing.T) {
	t.Parallel()
	const russian = "абвгдеёжзийклмнопрстуфхцчшщъыьэюя"
	tests := []struct {
		name, text string
		want       []rune
	}{
		{"nothing", "", nil},
		{"blank", " \t\n\u00a0", nil},
		{"russian", russian + strings.ToUpper(russian), nil},
		{"latin, digits and signs", "The quick brown fox 0123456789 «»—–…№!?.,:;-()\"'", nil},
		{"kazakh", "Қазақ әні, ғұмыр", []rune("Ққәғұ")},
		{"kazakh letters", "ӘәҒғҚқҢңӨөҰұҮүҺһ", []rune("ӘәҒғҚқҢңӨөҰұҮүҺһ")},
		{"currencies", "100 ₽ или 500 ₸, ₽", []rune("₽₸")},
		{"emoji", "Ура 🔥🔥 ❤️", []rune("🔥❤\ufe0f")},
		{"no glyph of its own", "а\x00б\u200dв\ufffdг\xff", []rune("\x00\u200d\ufffd")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := MissingGlyphs(tt.text)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

// styled is a sticker with a text and no outline.
func styled(text string, l Lettering) StickerSpec {
	spec := plainSticker
	spec.Text, spec.Lettering = text, l
	return spec
}

// boundsOf is the least rectangle with all the pixels that match.
func boundsOf(img *image.NRGBA, match func(p image.Point, c color.NRGBA) bool) image.Rectangle {
	var b image.Rectangle
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if p := image.Pt(x, y); match(p, img.NRGBAAt(x, y)) {
				b = b.Union(image.Rectangle{Min: p, Max: p.Add(image.Pt(1, 1))})
			}
		}
	}
	return b
}

// The text is whole, in the middle of the bottom, and stays off the edges. The
// contour or the plate shows all around the letters: a letter cut off by its
// own bounds would touch the edge of what is painted.
func TestStickerPNG_text(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text string
		w, h       int
		lines      []string
	}{
		{"one word", "Мур", 512, 512, []string{"Мур"}},
		{"spaces collapse", "  Ну \n\t привет\u00a0 ", 512, 512, []string{"Ну привет"}},
		{"tails and accents", "ЙЁЩQ рущ", 512, 512, []string{"ЙЁЩQ рущ"}},
		{"two even lines", "Ну всё, я пошёл", 512, 512, []string{"Ну всё,", "я пошёл"}},
		{"three lines", "Ёжик ушёл в щучий пруд, йод и Щи", 512, 512, []string{"Ёжик ушёл в", "щучий пруд,", "йод и Щи"}},
		{"narrow", "Я", 100, 512, []string{"Я"}},
		{"narrow, two lines", "О я", 100, 512, []string{"О", "я"}},
		{"low", "Щука", 512, 140, []string{"Щука"}},
	}
	for _, tt := range tests {
		for name, l := range map[string]Lettering{"contour": LetteringContour, "plate": LetteringPlate} {
			t.Run(tt.name+", "+name, func(t *testing.T) {
				t.Parallel()
				gray := color.NRGBA{R: 128, G: 128, B: 128, A: 255}
				f, err := textFont()
				require.NoError(t, err)
				block, err := fitText(f, strings.Fields(tt.text), image.Pt(tt.w, tt.h), l)
				require.NoError(t, err)
				var lines []string
				for _, line := range block.lines {
					lines = append(lines, line.text)
				}
				require.Equal(t, tt.lines, lines)

				got := renderSticker(t, filled(tt.w, tt.h, gray), styled(tt.text, l))

				painted := boundsOf(got, func(_ image.Point, c color.NRGBA) bool { return c != gray })
				letters := boundsOf(got, func(_ image.Point, c color.NRGBA) bool {
					return (l == LetteringContour && c.R > 220) || (l == LetteringPlate && c.R < 36)
				})
				require.False(t, letters.Empty())
				require.True(t, painted.In(got.Rect.Inset(textMargin)), "%v is too close to the edges", painted)
				require.InDelta(t, tt.h-textMargin, painted.Max.Y, 1, "not at the bottom") // the last row may be too faint
				require.LessOrEqual(t, painted.Dy(), tt.h/2)
				require.InDelta(t, tt.w, painted.Min.X+painted.Max.X, 2, "not in the middle")
				around := l.reach(minTextSize) - 1 // a pixel is for the smooth edges
				require.True(t, letters.Inset(-around).In(painted), "letters %v are cut off by %v", letters, painted)
			})
		}
	}
}

func TestStickerPNG_textRefused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text string
		w, h       int
		want       error
	}{
		{"word wider than the sticker", "Достопримечательность", 512, 512, ErrTextDoesNotFit},
		{"word wider than a narrow sticker", "Привет", 100, 512, ErrTextDoesNotFit},
		{"too long", strings.Repeat("слово ", 30), 512, 512, ErrTextDoesNotFit},
		{"flat sticker", "Да", 512, 60, ErrTextDoesNotFit},
		{"sticker narrower than the margins", "Я", 20, 512, ErrTextDoesNotFit},
		{"kazakh", "Сәлем", 512, 512, ErrMissingGlyphs},
		{"emoji", "Огонь 🔥", 512, 512, ErrMissingGlyphs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, l := range []Lettering{LetteringContour, LetteringPlate} {
				_, err := StickerPNG(t.Context(), encodeTest(t, filled(tt.w, tt.h, red), false), styled(tt.text, l))
				require.ErrorIs(t, err, tt.want)
				require.NotContains(t, err.Error(), strings.Fields(tt.text)[0], "errors get logged")
			}
		})
	}
}

// Both ways bring a light and a dark of their own, whatever is behind.
func TestStickerPNG_textContrast(t *testing.T) {
	t.Parallel()
	black := color.NRGBA{A: 255}
	for name, back := range map[string]color.NRGBA{"black": black, "white": white, "clear": empty} {
		for _, l := range []Lettering{LetteringContour, LetteringPlate} {
			got := renderSticker(t, filled(512, 512, back), styled("Привет", l))
			count := map[color.NRGBA]int{}
			for y := range 512 {
				for x := range 512 {
					if c := got.NRGBAAt(x, y); c != back {
						count[c]++
					}
				}
			}
			for _, c := range []color.NRGBA{black, white} {
				if c != back {
					require.Greater(t, count[c], 2000, "lettering %d on %s: too little of %v", l, name, c)
				}
			}
		}
	}
}

// The text covers the outline, and the outline does not cover the picture.
func TestStickerPNG_textOverOutline(t *testing.T) {
	t.Parallel()
	const width, inside = 16, stickerSide - 2*16
	src := patches(inside, inside, map[image.Rectangle]color.NRGBA{image.Rect(0, 0, inside/2, inside): red})
	outline := image.Rect(width+inside/2, width, width+inside/2+width, width+inside) // right of the picture
	for _, l := range []Lettering{LetteringContour, LetteringPlate} {
		spec := styled("ШШШШШШ", l)
		spec.Outline = width
		got := renderSticker(t, src, spec)
		spec.Text = ""
		bare := renderSticker(t, src, spec)

		text := boundsOf(got, func(p image.Point, c color.NRGBA) bool { return c != bare.NRGBAAt(p.X, p.Y) })
		require.True(t, text.Overlaps(outline))
		var onOutline, onPicture int
		for y := text.Min.Y; y < text.Max.Y; y++ {
			for x := text.Min.X; x < text.Max.X; x++ {
				if got.NRGBAAt(x, y) != (color.NRGBA{A: 255}) {
					continue
				}
				if image.Pt(x, y).In(outline) {
					onOutline++
				} else if bare.NRGBAAt(x, y) == red {
					onPicture++
				}
			}
		}
		require.Greater(t, onOutline, 200, "lettering %d", l)
		require.Greater(t, onPicture, 2000, "lettering %d", l)
		require.Equal(t, white, got.NRGBAAt(outline.Min.X+width/2, text.Min.Y-10), "the outline above the text")
	}
}

// A photo turned on its side gets the text at the bottom of what the user sees.
func TestStickerPNG_textOnRotatedPhoto(t *testing.T) {
	t.Parallel()
	gray := color.NRGBA{R: 128, G: 128, B: 128, A: 255}
	data := jpegWithOrientation(t, filled(600, 300, gray), 6)

	out, err := StickerPNG(t.Context(), data, styled("Мяу", LetteringPlate))

	require.NoError(t, err)
	got, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 256, 512), got.Bounds())
	var plate image.Rectangle
	for y := range 512 {
		for x := range 256 {
			if r, _, _, _ := got.At(x, y).RGBA(); r > 0xf000 {
				plate = plate.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	require.InDelta(t, 512-textMargin, plate.Max.Y, 1, "not at the bottom")
	require.Greater(t, plate.Min.Y, 256)
	require.InDelta(t, 256, plate.Min.X+plate.Max.X, 2, "not in the middle")
}
