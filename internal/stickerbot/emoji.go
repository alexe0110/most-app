package stickerbot

import (
	"strings"
	"unicode"
)

// MaxEmoji is how many emoji Telegram accepts for one sticker.
const MaxEmoji = 20

// MosaicEmoji is the emoji every mosaic tile is tagged with: Telegram requires
// one, and a tile of a picture has no meaning of its own.
const MosaicEmoji = "🧩"

// ParseEmoji splits text that consists of emoji only into single emoji, as
// Telegram's emoji_list wants them. It returns ErrBadEmoji when the text has
// anything else (letters, digits, punctuation) or no emoji at all. Telegram is
// the final judge: it may still reject an odd sequence (ErrBadEmoji from Sets).
//
// The split is a simplified grapheme segmentation that covers real emoji: a
// ZWJ joins the next character, variation selectors, skin tones, keycaps and
// tags extend the current one, and regional indicators pair into flags.
func ParseEmoji(text string) ([]string, error) {
	emoji, err := splitEmoji(text)
	if err != nil || len(emoji) > MaxEmoji {
		return nil, ErrBadEmoji
	}
	return emoji, nil
}

// IsEmojiText identifies emoji-only text even if the number of emoji
// exceeds the limit for a single sticker.
func IsEmojiText(text string) bool {
	_, err := splitEmoji(text)
	return err == nil
}

func splitEmoji(text string) ([]string, error) {
	text = strings.TrimSpace(text)
	var out []string
	var cur []rune
	joinNext := false
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = nil
		}
	}
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			flush()
			joinNext = false
			continue
		case r == zwj:
			if len(cur) == 0 {
				return nil, ErrBadEmoji
			}
			cur = append(cur, r)
			joinNext = true
			continue
		case extendsEmoji(r):
			if len(cur) == 0 {
				return nil, ErrBadEmoji
			}
			cur = append(cur, r)
			continue
		case joinNext:
			cur = append(cur, r)
			joinNext = false
			continue
		case isRegional(r) && len(cur) == 1 && isRegional(cur[0]):
			cur = append(cur, r)
			continue
		}
		flush()
		cur = []rune{r}
	}
	flush()
	if len(out) == 0 {
		return nil, ErrBadEmoji
	}
	for _, e := range out {
		if !looksLikeEmoji(e) {
			return nil, ErrBadEmoji
		}
	}
	return out, nil
}

const (
	zwj    = '‍'
	keycap = '⃣'
)

func extendsEmoji(r rune) bool {
	return r == '️' || r == '︎' || r == keycap ||
		(r >= 0x1f3fb && r <= 0x1f3ff) || // skin tones
		(r >= 0xe0020 && r <= 0xe007f) // tags (subdivision flags)
}

func isRegional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

// looksLikeEmoji rejects text characters: a cluster must start with a symbol
// outside ASCII and letters, except a keycap like 1️⃣ or #️⃣.
func looksLikeEmoji(cluster string) bool {
	rs := []rune(cluster)
	first := rs[0]
	if strings.ContainsRune(cluster, keycap) {
		return first < 0x80 && (unicode.IsDigit(first) || first == '#' || first == '*')
	}
	if isRegional(first) {
		return len(rs) == 2
	}
	switch first {
	case '‼', '⁉', '〰', '〽', 'ℹ':
		return true
	}
	return first >= 0x80 && !unicode.IsLetter(first) && !unicode.IsDigit(first) &&
		!unicode.IsPunct(first) && !unicode.IsMark(first)
}
