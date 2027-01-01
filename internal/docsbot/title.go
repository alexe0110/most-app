package docsbot

import (
	"fmt"
	"path/filepath"
	"slices"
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

// FileTitle is the title of a file sent under a name. It goes without the extension
// when RemoteName gives the same one back for the content type ("ВНЖ.pdf" -> "ВНЖ").
// Otherwise (the type is unknown, missing or of another file) the extension is all that
// tells what the file is, so it stays, whatever the length of the name.
func FileTitle(fileName, mime string) string {
	return withTitleSuffix(splitFileTitle(fileName, mime))
}

// PDFTitle is the title of a PDF the user has named, with the extension or without it.
// The extension goes by the rules of FileTitle, but nothing is cut: a name still longer
// than MaxTitleRunes is ErrTitleTooLong. One that leaves the file nothing but its
// extension is ErrEmptyTitle.
func PDFTitle(name string) (string, error) {
	const mime = "application/pdf"
	base, ext := splitFileTitle(name, mime)
	title := base + ext
	switch {
	case strings.EqualFold(RemoteName(title, mime, KindDocument), ".pdf"):
		return "", ErrEmptyTitle
	case utf8.RuneCountInString(title) > MaxTitleRunes:
		return "", ErrTitleTooLong
	}
	return title, nil
}

// splitFileTitle is FileTitle of any length, in two parts: the extension that stays in
// the title, "" for none, is apart, so that a cut can spare it.
func splitFileTitle(fileName, mime string) (base, ext string) {
	name := collapseTitle(fileName)
	ext = tailExt(name)
	base = strings.TrimSpace(strings.TrimSuffix(name, ext))
	if ext == "" || base == "" {
		return name, ""
	}
	// Without its last extension "a.tar.gz" would come back as "a.gz", and so would
	// "a.tgz": the name of an archive in an archive stays whole.
	nested := isKnownExt(tailExt(base)) || strings.EqualFold(ext, ".tgz")
	if sameExt(ext, typeExt(mime, KindDocument)) && !nested {
		return collapseTitle(base), "" // a lone joiner is blank without its extension
	}
	return base, ext
}

// CaptionTitle is the title of a file sent with a caption: the caption, and the
// extension of the file's name when nothing else tells what the file is.
func CaptionTitle(caption, fileName, mime string) string {
	title := NormalizeTitle(caption)
	file := Document{Title: FileTitle(fileName, mime), MIME: mime, Kind: KindDocument}
	return withTitleSuffix(title, missingExt(title, file))
}

// missingExt is what a new title of a document has to end with so that its file keeps
// the extension it came with; "" when RemoteName brings it back or the title already has
// an extension we know.
func missingExt(title string, old Document) string {
	ext, cur := ownExt(old), tailExt(title)
	if isKnownExt(cur) || strings.EqualFold(cur, tailExt(old.Title)) {
		return ""
	}
	return ext
}

// ownExt is the extension in a document's title that its content type does not give, both
// parts of a ".tar.gz"; "" when there is none.
func ownExt(doc Document) string {
	ext, tail := typeExt(doc.MIME, doc.Kind), tailExt(doc.Title)
	if ext != "" && (!isLooseExt(ext) || !isKnownExt(tail)) {
		return ""
	}
	if inner := tailExt(strings.TrimSuffix(doc.Title, tail)); strings.EqualFold(inner, ".tar") {
		return inner + tail
	}
	return tail
}

// tailExt returns the extension at the end of a name, with its dot; "" when the tail is
// not like one ("Отчёт 2026", "v1.2025").
func tailExt(name string) string {
	ext := filepath.Ext(name)
	if !isKnownExt(ext) && !looksLikeExt(strings.TrimPrefix(ext, ".")) {
		return ""
	}
	return ext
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

// mimeExt maps the content types people send to a file extension. A type that files
// with different extensions share, "application/x-compressed-tar" of .tar.gz and .tgz,
// is left out: such a file keeps the name it came with.
var mimeExt = map[string]string{
	"application/pdf": ".pdf",

	"image/jpeg":     ".jpg",
	"image/jpg":      ".jpg",
	"image/png":      ".png",
	"image/webp":     ".webp",
	"image/heic":     ".heic",
	"image/heif":     ".heif",
	"image/tiff":     ".tiff",
	"image/gif":      ".gif",
	"image/bmp":      ".bmp",
	"image/x-ms-bmp": ".bmp",
	"image/svg+xml":  ".svg",
	"image/vnd.djvu": ".djvu",

	"application/msword":            ".doc",
	"application/vnd.ms-excel":      ".xls",
	"application/vnd.ms-powerpoint": ".ppt",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
	"application/vnd.oasis.opendocument.text":                                   ".odt",
	"application/vnd.oasis.opendocument.spreadsheet":                            ".ods",
	"application/vnd.oasis.opendocument.presentation":                           ".odp",
	"application/vnd.apple.pages":                                               ".pages",
	"application/vnd.apple.numbers":                                             ".numbers",
	"application/vnd.apple.keynote":                                             ".key",

	"application/rtf":      ".rtf",
	"text/rtf":             ".rtf",
	"text/plain":           ".txt",
	"text/csv":             ".csv",
	"text/html":            ".html",
	"application/xml":      ".xml",
	"text/xml":             ".xml",
	"application/json":     ".json",
	"text/markdown":        ".md",
	"application/epub+zip": ".epub",
	"text/calendar":        ".ics",
	"text/vcard":           ".vcf",
	"text/x-vcard":         ".vcf",
	"message/rfc822":       ".eml",

	"application/zip":              ".zip",
	"application/x-zip-compressed": ".zip",
	"application/vnd.rar":          ".rar",
	"application/x-rar-compressed": ".rar",
	"application/x-rar":            ".rar",
	"application/x-7z-compressed":  ".7z",
	"application/gzip":             ".gz",
	"application/x-gzip":           ".gz",
	"application/x-tar":            ".tar",

	"video/mp4":       ".mp4",
	"video/quicktime": ".mov",
	"audio/mpeg":      ".mp3",
	"audio/mp4":       ".m4a",
	"audio/x-m4a":     ".m4a",
}

// extAlias maps the other extensions of a type in mimeExt to the one there.
var extAlias = map[string]string{
	".jpeg": ".jpg",
	".jpe":  ".jpg",
	".jfif": ".jpg",
	".heif": ".heic", // the container of .heic: phones send one under the type of the other
	".tif":  ".tiff",
	".htm":  ".html",
	".tgz":  ".gz",
}

// looseExts belong to content types that files of many formats are sent under: a .docx is
// a zip, a .csv is plain text. The extension such a file came with says more.
var looseExts = []string{".txt", ".zip", ".xml", ".gz"}

func isLooseExt(ext string) bool { return slices.Contains(looseExts, ext) }

// typeExt is the extension of a content type, "" when it is not known. A photo without
// a content type is a JPEG.
func typeExt(mime string, kind Kind) string {
	if mime == "" && kind == KindPhoto {
		return ".jpg"
	}
	mime, _, _ = strings.Cut(mime, ";")
	return mimeExt[strings.ToLower(strings.TrimSpace(mime))]
}

// RemoteName is the file name a document gets in the cloud: the title without
// path separators plus the extension that matches the content type. A title that
// already ends with that extension is kept; one that ends with the extension of
// another type we know (a JPG title for a PDF) gets it replaced; any other tail
// ("Акт v1.2a") is a part of the title. An unknown type leaves the title as is, and so
// does a loose one (looseExts) when the title has the extension of another.
// Upload and sync both use it, so a file is never renamed back and forth.
func RemoteName(title, mime string, kind Kind) string {
	name := remoteNameReplacer.Replace(title)
	ext, cur := typeExt(mime, kind), tailExt(name)
	known := isKnownExt(cur)
	if ext == "" || sameExt(cur, ext) || (known && isLooseExt(ext)) {
		return name
	}
	if known {
		name = strings.TrimSuffix(name, cur)
	}
	return name + ext
}

// formerRemoteName is the name RemoteName gave to a file while it knew the types of PDF
// and photos only and took any short tail of a title for an extension. A copy made then
// may still have it.
func formerRemoteName(doc Document) string {
	name := remoteNameReplacer.Replace(doc.Title)
	ext := typeExt(doc.MIME, doc.Kind)
	if !slices.Contains([]string{".pdf", ".jpg", ".png", ".webp", ".heic"}, ext) {
		return name
	}
	cur := filepath.Ext(name)
	if strings.EqualFold(cur, ext) || (ext == ".jpg" && strings.EqualFold(cur, ".jpeg")) {
		return name
	}
	if looksLikeExt(strings.TrimPrefix(cur, ".")) {
		name = strings.TrimSuffix(name, cur)
	}
	return name + ext
}

// sameExt compares extensions, in any case and spelling (.jpeg is .jpg).
func sameExt(a, b string) bool { return canonicalExt(a) == canonicalExt(b) }

func canonicalExt(ext string) string {
	ext = strings.ToLower(ext)
	if other, ok := extAlias[ext]; ok {
		return other
	}
	return ext
}

// isKnownExt reports whether ext, with its dot, belongs to a type in mimeExt.
func isKnownExt(ext string) bool {
	for _, known := range mimeExt {
		if sameExt(ext, known) {
			return true
		}
	}
	return false
}
