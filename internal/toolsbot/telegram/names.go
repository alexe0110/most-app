package telegram

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/alexe0110/most-app/internal/toolsbot"
)

// maxNameRunes leaves room for a tag and an extension in a file name of any
// system.
const maxNameRunes = 60

// baseName makes the name of the user's file safe to build another one from: one
// path element without its extension, without control and invisible characters.
// "" if nothing is left.
func baseName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\':
			return '_'
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, name)
	if ext := filepath.Ext(name); isImageExt(ext) {
		name = strings.TrimSuffix(name, ext)
	}
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > maxNameRunes {
		name = strings.TrimSpace(string(r[:maxNameRunes]))
	}
	return name
}

// isImageExt reports the extension of a file the bot takes. Any other tail is a
// part of the name, like the date in «Чек 12.05».
func isImageExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

// resultName is the name of the file made from images: «Договор-сжатый.jpg»,
// «Скан 10.11.2026.pdf». The same names as in Most Files.
func resultName(images []image, op toolsbot.Operation, now time.Time) string {
	base := nameFallback
	if images[0].name != "" {
		base = images[0].name
	}
	switch op {
	case toolsbot.OpPhotoPDF:
		if len(images) > 1 || images[0].name == "" {
			return fmt.Sprintf(nameScan, now.Format("02.01.2006"))
		}
		return fmt.Sprintf(namePDF, base)
	case toolsbot.OpWebPJPG:
		return fmt.Sprintf(nameJPG, base)
	default:
		return fmt.Sprintf(nameCompressed, base)
	}
}
