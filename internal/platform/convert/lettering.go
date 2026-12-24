package convert

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Errors of a sticker's text. They never quote it: errors get logged.
var (
	ErrTextDoesNotFit = errors.New("convert: text does not fit the sticker at a readable size")
	ErrMissingGlyphs  = errors.New("convert: the font cannot draw some of the text")
)

// Lettering is how the text of a sticker is drawn. The background is that of the
// chat, light or dark, so both ways bring a contrast of their own.
type Lettering uint8

const (
	// LetteringContour is white letters with a black contour.
	LetteringContour Lettering = iota
	// LetteringPlate is dark letters on a white rounded plate.
	LetteringPlate
)

// The text's sizes, in pixels of the finished sticker like StickerSpec.Outline.
// A phone shows 512 of them about 200 points wide, so the smallest letters are
// about 16 points there, the size of the chat's own text.
const (
	maxTextSize  = 72 // a larger one hides the picture
	minTextSize  = 40
	textSizeStep = 2

	textMargin   = 16 // clear space between the text and the sticker's edges
	maxTextLines = 3  // and at most half of the sticker's height

	// Shares of the text size: how thick the contour is and how far the plate
	// goes beyond the letters, which is also the radius of its corners.
	contourShare = 10
	plateShare   = 3
)

// MissingGlyphs lists the characters of text that StickerPNG cannot draw, each
// once, in order. It needs no image and no free slot.
func MissingGlyphs(text string) ([]rune, error) {
	f, err := textFont()
	if err != nil {
		return nil, err
	}
	return missingGlyphs(f, text)
}

// textFont parses Go Bold, which has Latin and Russian letters but no Kazakh
// ones and no emoji. It is part of golang.org/x/image and comes under the same
// BSD-style license, so the binary may carry it. Parsing only reads the font's
// table of contents, too little work to keep the result between calls.
func textFont() (*opentype.Font, error) {
	f, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, fmt.Errorf("parse font: %w", err)
	}
	return f, nil
}

func missingGlyphs(f *opentype.Font, text string) ([]rune, error) {
	var missing []rune
	for _, r := range text {
		if unicode.IsSpace(r) || slices.Contains(missing, r) {
			continue
		}
		// The font has a glyph for U+FFFD, which stands for broken UTF-8, and
		// an empty one for a control character.
		drawable := r != utf8.RuneError && unicode.IsGraphic(r)
		if drawable {
			glyph, err := f.GlyphIndex(nil, r)
			if err != nil {
				return nil, fmt.Errorf("find glyph: %w", err)
			}
			drawable = glyph != 0
		}
		if !drawable {
			missing = append(missing, r)
		}
	}
	return missing, nil
}

// drawText draws text at the bottom of canvas, in the middle, as large as it
// fits.
func drawText(canvas *image.NRGBA, text string, l Lettering) error {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	f, err := textFont()
	if err != nil {
		return err
	}
	missing, err := missingGlyphs(f, text)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return ErrMissingGlyphs
	}
	block, err := fitText(f, words, canvas.Bounds().Size(), l)
	if err != nil {
		return err
	}
	block.draw(canvas, l)
	return nil
}

// fitText lays the words out at the largest size that fits a canvas.
func fitText(f *opentype.Font, words []string, canvas image.Point, l Lettering) (textBlock, error) {
	for size := maxTextSize; size >= minTextSize; size -= textSizeStep {
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72}) // 72: a point is a pixel
		if err != nil {
			return textBlock{}, fmt.Errorf("make font face: %w", err)
		}
		if block, ok := layText(face, words, canvas, l.reach(size)); ok {
			return block, nil
		}
	}
	return textBlock{}, ErrTextDoesNotFit
}

// reach is how far the contour or the plate goes beyond the letters.
func (l Lettering) reach(size int) int {
	if l == LetteringPlate {
		return size / plateShare
	}
	return size / contourShare
}

// textBlock is a text broken into lines and placed on a canvas.
type textBlock struct {
	face  font.Face
	lines []textLine
	ink   image.Rectangle // everything the letters paint
	reach int
}

type textLine struct {
	text string
	dot  fixed.Point26_6 // where its baseline starts
}

// layText places the words on a canvas; ok is false if they do not fit it at the
// size of face. It goes by the painted bounds of the glyphs, so nothing is cut
// off, whatever tails and accents the letters have.
func layText(face font.Face, words []string, canvas image.Point, reach int) (block textBlock, ok bool) {
	room := canvas.X - 2*(textMargin+reach)
	lines, widest, ok := wrapWords(face, words, fixed.I(room))
	if !ok {
		return textBlock{}, false
	}
	for { // as many lines, but narrower: filled ones leave a lone word at the end
		even, narrower, ok := wrapWords(face, words, widest-1)
		if !ok || len(even) > len(lines) {
			break
		}
		lines, widest = even, narrower
	}
	var ink fixed.Rectangle26_6
	placed := make([]textLine, len(lines))
	for i, line := range lines {
		bounds, _ := font.BoundString(face, line)
		dot := fixed.Point26_6{X: -(bounds.Min.X + bounds.Max.X) / 2, Y: face.Metrics().Height * fixed.Int26_6(i)}
		ink = ink.Union(bounds.Add(dot))
		placed[i] = textLine{line, dot}
	}
	at := image.Rect(ink.Min.X.Floor(), ink.Min.Y.Floor(), ink.Max.X.Ceil(), ink.Max.Y.Ceil())
	if at.Dx() > room || at.Dy()+2*reach > canvas.Y/2 {
		return textBlock{}, false
	}
	shift := image.Pt((canvas.X-at.Dx())/2, canvas.Y-textMargin-reach-at.Dy()).Sub(at.Min)
	for i := range placed {
		placed[i].dot = placed[i].dot.Add(fixed.P(shift.X, shift.Y))
	}
	return textBlock{face, placed, at.Add(shift), reach}, true
}

// wrapWords fills lines of at most width with whole words and tells how wide the
// widest of them is; ok is false if a word is wider or the lines are too many.
func wrapWords(face font.Face, words []string, width fixed.Int26_6) (lines []string, widest fixed.Int26_6, ok bool) {
	line, taken := "", fixed.Int26_6(0)
	for _, word := range words {
		if line != "" {
			longer := line + " " + word
			if w := inkWidth(face, longer); w <= width {
				line, taken = longer, w
				continue
			}
			lines, widest = append(lines, line), max(widest, taken)
		}
		line, taken = word, inkWidth(face, word)
		if taken > width || len(lines) == maxTextLines {
			return nil, 0, false
		}
	}
	return append(lines, line), max(widest, taken), true
}

func inkWidth(face font.Face, s string) fixed.Int26_6 {
	b, _ := font.BoundString(face, s)
	return b.Max.X - b.Min.X
}

// draw paints what is behind the letters, a contour or a plate, and then all of
// the letters, so no line covers another.
func (t textBlock) draw(canvas *image.NRGBA, l Lettering) {
	area := t.ink.Inset(-t.reach)
	letters := image.NewAlpha(area)
	for _, line := range t.lines {
		d := font.Drawer{Dst: letters, Src: image.Opaque, Face: t.face, Dot: line.dot}
		d.DrawString(line.text)
	}
	ink, behind, shape := color.White, color.Black, letters
	if l == LetteringPlate {
		ink, behind, shape = color.Black, color.White, image.NewAlpha(area)
		draw.Draw(shape, t.ink, image.Opaque, image.Point{}, draw.Src)
	}
	draw.DrawMask(canvas, area, image.NewUniform(behind), image.Point{}, dilate(shape, t.reach), area.Min, draw.Over)
	draw.DrawMask(canvas, area, image.NewUniform(ink), image.Point{}, letters, area.Min, draw.Over)
}
