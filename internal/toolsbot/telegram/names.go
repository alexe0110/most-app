package telegram

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileinfo"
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
	// Any other tail is a part of the name, like the date in «Чек 12.05».
	if fileinfo.DeclaredType("", name) != "" {
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > maxNameRunes {
		name = strings.TrimSpace(string(r[:maxNameRunes]))
	}
	return name
}

// title is the name of the user's file without the extension, or a word for it.
func (s source) title() string {
	switch {
	case s.name != "":
		return s.name
	case s.kind == kindImage:
		return nameFallback
	}
	return nameFallbackFile
}

// resultName is the name of the file made from the user's ones: «Договор-сжатый.jpg»,
// «Скан 10.11.2026.pdf». typ is the type of a cleaned one, which stays as it was. The
// same names as in Most Files.
func resultName(from []source, a action, typ convert.FileType, now time.Time) string {
	base := from[0].title()
	switch a.op {
	case toolsbot.OpPhotoPDF:
		if len(from) > 1 || from[0].name == "" {
			return fmt.Sprintf(nameScan, now.Format("02.01.2006"))
		}
		return fmt.Sprintf(namePDF, base)
	case toolsbot.OpWebPJPG:
		return fmt.Sprintf(nameJPG, base)
	case toolsbot.OpPDFRotate, toolsbot.OpPDFPages, toolsbot.OpPDFMerge:
		return fmt.Sprintf(nameEdited, base)
	case toolsbot.OpFileClean:
		return fmt.Sprintf(nameCleaned, base, fileinfo.Ext(typ))
	default:
		return fmt.Sprintf(nameCompressed, base, fileinfo.Ext(madeType(a.format)))
	}
}

// madeType is the type of an image made in the format; all but a compressed PNG are JPG.
func madeType(f convert.Format) convert.FileType {
	if f == convert.PNG {
		return convert.FilePNG
	}
	return convert.FileJPEG
}
