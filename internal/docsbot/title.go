package docsbot

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxTitleRunes is the longest title we keep.
const MaxTitleRunes = 100

const (
	// maxTitleSuffix is the last number an automatic title tries: "base (100)".
	maxTitleSuffix = 100
	// idTailLen is how many trailing characters of the document id end an
	// automatic title once every number is taken.
	idTailLen = 6
)

// AutoTitleCandidates lists the automatic titles tried for base, in order:
// base, "base (2)", ..., "base (100)". The base is cut so each fits MaxTitleRunes.
func AutoTitleCandidates(base string) []string {
	out := make([]string, 0, maxTitleSuffix)
	out = append(out, withTitleSuffix(base, ""))
	for n := 2; n <= maxTitleSuffix; n++ {
		out = append(out, withTitleSuffix(base, fmt.Sprintf(" (%d)", n)))
	}
	return out
}

// PickAutoTitle returns the first of AutoTitleCandidates(base) that is not
// taken. Once all are taken it ends base with the tail of the document id: no
// further lookup, and the same title on every retry of the save.
func PickAutoTitle(base string, id DocumentID, taken []string) string {
	used := make(map[string]bool, len(taken))
	for _, t := range taken {
		used[t] = true
	}
	for _, c := range AutoTitleCandidates(base) {
		if !used[c] {
			return c
		}
	}
	tail := strings.ReplaceAll(string(id), "-", "")
	if len(tail) > idTailLen {
		tail = tail[len(tail)-idTailLen:] // ids are ASCII (UUIDs): bytes are runes
	}
	return withTitleSuffix(base, " ("+tail+")")
}

// withTitleSuffix appends suffix to base, cutting base so the result fits MaxTitleRunes.
func withTitleSuffix(base, suffix string) string {
	room := MaxTitleRunes - utf8.RuneCountInString(suffix)
	if r := []rune(base); len(r) > room {
		base = strings.TrimSpace(string(r[:max(room, 0)]))
	}
	return base + suffix
}

// NormalizeTitle makes a user-supplied title safe to store and show: control and
// invisible format characters (newlines, tabs, zero-width, bidi marks) become
// spaces, whitespace runs collapse, the result is trimmed and capped at
// MaxTitleRunes runes (a rune is never split). Blank input yields "".
func NormalizeTitle(s string) string {
	s = collapseTitle(s)
	if r := []rune(s); len(r) > MaxTitleRunes {
		s = strings.TrimSpace(string(r[:MaxTitleRunes]))
	}
	return s
}

// collapseTitle is NormalizeTitle without the length cap.
func collapseTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) || isInvisibleFormat(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if strings.Trim(s, " \u200d") == "" { // only joiners left: visually blank
		return ""
	}
	return s
}

// isInvisibleFormat reports zero-width and bidi formatting characters. The
// zero-width joiner (U+200D) is kept: emoji sequences need it.
func isInvisibleFormat(r rune) bool {
	switch {
	case r == 0x200D:
		return false
	case r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E,
		r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x2069, r == 0xFEFF:
		return true
	}
	return false
}

// TrimExt drops a trailing file extension from a file name ("ВНЖ.pdf" -> "ВНЖ").
// A tail that is not extension-like ("Отчёт 2026", "v1.2025") stays, and so does a
// name that would become empty (".pdf").
func TrimExt(name string) string {
	if base := stripExt(name); base != "" {
		return base
	}
	return name
}

// stripExt drops an extension-like tail; the result may be empty.
func stripExt(name string) string {
	ext := filepath.Ext(name)
	if !looksLikeExt(strings.TrimPrefix(ext, ".")) {
		return name
	}
	return strings.TrimSpace(strings.TrimSuffix(name, ext))
}

// DerivedTitle names a document made from src (a compressed copy, a PDF): the
// file extension is dropped and suffix appended. The result fits MaxTitleRunes
// by trimming the base, never the suffix.
func DerivedTitle(src, suffix string) string {
	base := stripExt(NormalizeTitle(src))
	suffix = strings.TrimSpace(suffix)
	if base == "" {
		return suffix
	}
	room := MaxTitleRunes - len([]rune(suffix)) - 1
	if r := []rune(base); len(r) > room {
		base = strings.TrimSpace(string(r[:max(room, 0)]))
	}
	return NormalizeTitle(base + " " + suffix)
}

// looksLikeExt reports whether s is plausibly a file extension: 1-5 ASCII
// letters or digits with at least one letter (so a year like "2026" is not one).
func looksLikeExt(s string) bool {
	if len(s) < 1 || len(s) > 5 {
		return false
	}
	letter := false
	for _, r := range s {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !isLetter && (r < '0' || r > '9') {
			return false
		}
		letter = letter || isLetter
	}
	return letter
}

var remoteNameReplacer = strings.NewReplacer("/", "_", "\\", "_")

// mimeExt maps the content types we store to a file extension.
var mimeExt = map[string]string{
	"application/pdf": ".pdf",
	"image/jpeg":      ".jpg",
	"image/jpg":       ".jpg",
	"image/png":       ".png",
	"image/webp":      ".webp",
	"image/heic":      ".heic",
}

// RemoteName is the file name a document gets in the cloud: the title without
// path separators plus the extension that matches the content type. A title that
// already ends with that extension is kept; one that ends with a different
// extension-like tail (a JPG title for a PDF) gets the tail replaced. A photo
// without a known content type is a JPEG. An unknown type leaves the title as is.
// Upload and sync both use it, so a file is never renamed back and forth.
func RemoteName(title, mime string, kind Kind) string {
	name := remoteNameReplacer.Replace(title)
	ext := mimeExt[strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))]
	if ext == "" && kind == KindPhoto && mime == "" {
		ext = ".jpg"
	}
	if ext == "" {
		return name
	}
	cur := filepath.Ext(name)
	if looksLikeExt(strings.TrimPrefix(cur, ".")) {
		if sameExt(cur, ext) {
			return name
		}
		name = strings.TrimSuffix(name, cur)
	}
	return name + ext
}

// sameExt compares extensions case-insensitively, treating .jpeg as .jpg.
func sameExt(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(s)
		if s == ".jpeg" {
			return ".jpg"
		}
		return s
	}
	return norm(a) == norm(b)
}
