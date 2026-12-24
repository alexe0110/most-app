package stickerbot

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxStickerText is the longest text of a sticker, in characters. A shorter one
// may still not fit: that depends on its words and on the picture.
const MaxStickerText = 40

// Picture is an image to make a sticker of: its Telegram file and its look.
type Picture struct {
	FileID string
	Style  Style
}

// Style is what the user added to the picture. The zero value is the picture as
// it is.
type Style struct {
	Outline   Outline
	Text      string    // as StickerText returns it, "" for none
	Lettering Lettering // of Text; zero without one
}

// Outline is the white outline of a cut-out picture.
type Outline int

// Outlines a sticker can have.
const (
	OutlineNone Outline = iota
	OutlineThin
	OutlineThick
)

// Lettering is how the text is drawn to be read on any picture.
type Lettering int

// Ways to draw the text.
const (
	LetteringContour Lettering = iota // white letters with a black contour
	LetteringPlate                    // black letters on a white plate
)

// WithText is the style with another text. "" removes the text and how it was
// drawn, so a style with nothing left in it is the zero one.
func (s Style) WithText(text string) Style {
	s.Text = text
	if text == "" {
		s.Lettering = LetteringContour
	}
	return s
}

// Tinted reports whether the preview has a tinted background instead of a white
// one: a white outline and a white plate cannot be seen on white. The background
// shows only through transparent pixels, so an opaque sticker looks the same.
func (s Style) Tinted() bool {
	return s.Outline != OutlineNone || (s.Text != "" && s.Lettering == LetteringPlate)
}

// StickerText is the text to draw for what the user typed: in one line, without
// extra spaces, "" if there is nothing but them. ErrTextTooLong and
// *MissingGlyphsError tell why it cannot be drawn. Whether it fits the picture
// only the render knows: ErrTextDoesNotFit.
func (s *Service) StickerText(typed string) (string, error) {
	text := composeRussian(strings.Join(strings.Fields(typed), " "))
	if utf8.RuneCountInString(text) > MaxStickerText {
		return "", ErrTextTooLong
	}
	missing, err := s.conv.MissingGlyphs(text)
	if err != nil {
		return "", fmt.Errorf("check sticker text: %w", err)
	}
	if len(missing) > 0 {
		return "", &MissingGlyphsError{Runes: missing}
	}
	return text, nil
}

// composeRussian makes one character of each й and ё that came as a letter and a
// combining mark, which is how macOS copies them from file names: the font has no
// marks of their own. These are the only such letters of the Russian alphabet.
func composeRussian(s string) string {
	const breve, diaeresis = "\u0306", "\u0308"
	return strings.NewReplacer(
		"и"+breve, "й", "И"+breve, "Й", "е"+diaeresis, "ё", "Е"+diaeresis, "Ё",
	).Replace(s)
}
