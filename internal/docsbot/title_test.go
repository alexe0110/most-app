package docsbot_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

func TestPickAutoTitle(t *testing.T) {
	const base = "Медицина — 08.11.2026"
	const id = docsbot.DocumentID("0190a1b2-c3d4-7e5f-8a9b-0c1d2ea1b2c3")
	long := strings.Repeat("я", docsbot.MaxTitleRunes)
	tests := []struct {
		name  string
		base  string
		taken []string
		want  string
	}{
		{"free base", base, nil, base},
		{"base taken", base, []string{base}, base + " (2)"},
		{"gap before the highest", base, []string{base, base + " (3)"}, base + " (2)"},
		{"only a number taken", base, []string{base + " (2)"}, base},
		{"unrelated titles ignored", base, []string{"Паспорт", base + " (x)"}, base},
		{"all 100 taken end with the id tail", base, docsbot.AutoTitleCandidates(base), base + " (a1b2c3)"},
		{"duplicate taken entries are harmless", base, []string{base, base}, base + " (2)"},
		{"long base fits as is", long, nil, long},
		{"long base cut for the number", long, []string{long}, strings.Repeat("я", docsbot.MaxTitleRunes-4) + " (2)"},
		{"long base cut for the id tail", long, docsbot.AutoTitleCandidates(long), strings.Repeat("я", docsbot.MaxTitleRunes-9) + " (a1b2c3)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := docsbot.PickAutoTitle(tt.base, id, tt.taken)
			require.Equal(t, tt.want, got)
			require.LessOrEqual(t, utf8.RuneCountInString(got), docsbot.MaxTitleRunes)
		})
	}

	cands := docsbot.AutoTitleCandidates(long)
	require.Len(t, cands, 100)
	require.Equal(t, strings.Repeat("я", docsbot.MaxTitleRunes-6)+" (100)", cands[99])
	for _, c := range cands {
		require.LessOrEqual(t, utf8.RuneCountInString(c), docsbot.MaxTitleRunes)
	}
}

func TestNormalizeTitle(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", " \t\n  ", ""},
		{"plain", "Паспорт", "Паспорт"},
		{"newlines and tabs", "a\nb\t\tc\r\nd", "a b c d"},
		{"control chars", "a\x00b\x07c", "a b c"},
		{"zero-width and bidi", "a\u200bb\u202ec\ufeffd", "a b c d"},
		{"collapse and trim", "  a    b  ", "a b"},
		{"html kept as text", "<script>alert(1)</script>", "<script>alert(1)</script>"},
		{"slash kept", "a/b\\c", "a/b\\c"},
		{"emoji joiner kept", "👨‍👩‍👧", "👨‍👩‍👧"},
		{"10000 chars", strings.Repeat("я", 10000), strings.Repeat("я", docsbot.MaxTitleRunes)},
		{"emoji not split at cap", strings.Repeat("a", 99) + "😀😀", strings.Repeat("a", 99) + "😀"},
		{"trailing space after cap trimmed", strings.Repeat("a", 99) + " b", strings.Repeat("a", 99)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := docsbot.NormalizeTitle(tt.in)
			require.Equal(t, tt.want, got)
			require.True(t, utf8.ValidString(got))
			require.LessOrEqual(t, utf8.RuneCountInString(got), docsbot.MaxTitleRunes)
		})
	}
}

func TestNormalizeTitle_edgeInputs(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"extension only keeps the name", ".pdf", ".pdf"},
		{"hebrew rtl", "  שלום   עולם ", "שלום עולם"},
		{"arabic rtl", "عقد الإيجار", "عقد الإيجار"},
		{"rtl with embedded marks", "abc\u200fdef", "abc def"},
		{"no-break space", "a\u00a0\u00a0b", "a b"},
		{"line and paragraph separators", "a\u2028b\u2029c", "a b c"},
		{"lone zero-width joiner is blank", "\u200d", ""},
		{"zwj with spaces is blank", " \u200d \u200d ", ""},
		{"invalid utf-8 does not panic", "a\xffb", "a�b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, docsbot.NormalizeTitle(tt.in))
		})
	}
}

func TestRemoteName(t *testing.T) {
	tests := []struct {
		name, title, mime string
		kind              docsbot.Kind
		want              string
	}{
		{"pdf gets extension", "Договор", "application/pdf", docsbot.KindDocument, "Договор.pdf"},
		{"jpeg becomes jpg", "Паспорт", "image/jpeg", docsbot.KindPhoto, "Паспорт.jpg"},
		{"png, webp, heic", "a", "image/png", docsbot.KindDocument, "a.png"},
		{"webp", "a", "image/webp", docsbot.KindDocument, "a.webp"},
		{"heic", "a", "image/heic", docsbot.KindDocument, "a.heic"},
		{"mime parameters ignored", "a", "application/pdf; charset=x", docsbot.KindDocument, "a.pdf"},
		{"photo without mime is jpg", "Фото", "", docsbot.KindPhoto, "Фото.jpg"},
		{"unknown mime keeps title", "a.xyz", "application/octet-stream", docsbot.KindDocument, "a.xyz"},
		{"mime in capitals", "a", " Application/PDF ", docsbot.KindDocument, "a.pdf"},
		{"document without mime keeps title", "a", "", docsbot.KindDocument, "a"},
		{"same extension is not doubled", "scan.pdf", "application/pdf", docsbot.KindDocument, "scan.pdf"},
		{"same extension, other case", "scan.PDF", "application/pdf", docsbot.KindDocument, "scan.PDF"},
		{"jpeg title for jpg mime", "p.jpeg", "image/jpeg", docsbot.KindPhoto, "p.jpeg"},
		{"tif title for a tiff", "p.TIF", "image/tiff", docsbot.KindDocument, "p.TIF"},
		{"tgz title for a gzip", "p.tgz", "application/gzip", docsbot.KindDocument, "p.tgz"},
		{"different extension is replaced", "scan.JPG", "application/pdf", docsbot.KindDocument, "scan.pdf"},
		{"other spelling of a different extension is replaced", "scan.jpeg", "application/pdf", docsbot.KindDocument, "scan.pdf"},
		{"a version is not an extension", "Акт v1.2a", "application/pdf", docsbot.KindDocument, "Акт v1.2a.pdf"},
		{"a word is not an extension", "report.final", "application/pdf", docsbot.KindDocument, "report.final.pdf"},
		{"an archive in an archive", "backup.tar.gz", "application/gzip", docsbot.KindDocument, "backup.tar.gz"},
		{"a table sent as plain text", "Выписка.csv", "text/plain", docsbot.KindDocument, "Выписка.csv"},
		{"an office file sent as a zip", "Договор.docx", "application/zip", docsbot.KindDocument, "Договор.docx"},
		{"plain text without an extension", "Заметка", "text/plain", docsbot.KindDocument, "Заметка.txt"},
		{"year is not an extension", "Счёт 01.02.2026", "application/pdf", docsbot.KindDocument, "Счёт 01.02.2026.pdf"},
		{"separators replaced", `a/b\c`, "application/pdf", docsbot.KindDocument, "a_b_c.pdf"},
		{"path traversal", "../etc/passwd", "", docsbot.KindDocument, ".._etc_passwd"},
		{"empty title", "", "", docsbot.KindDocument, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, docsbot.RemoteName(tt.title, tt.mime, tt.kind))
		})
	}
}

func TestFileTitle(t *testing.T) {
	const pdf, unknown = "application/pdf", "application/octet-stream"
	long := strings.Repeat("я", docsbot.MaxTitleRunes)
	tests := []struct{ name, file, mime, want string }{
		{"the type gives the extension back", "ВНЖ.pdf", pdf, "ВНЖ"},
		{"in capitals", "scan.PDF", pdf, "scan"},
		{"another spelling", "Паспорт РК.jpeg", "image/jpeg", "Паспорт РК"},
		{"only the last one goes", "a.b.c.pdf", pdf, "a.b.c"},
		{"unknown type", "Письмо.p7s", unknown, "Письмо.p7s"},
		{"no type", "ВНЖ.pdf", "", "ВНЖ.pdf"},
		{"the type is of another file", "ВНЖ.pdf", "image/jpeg", "ВНЖ.pdf"},
		{"an archive in an archive", "backup.tar.gz", "application/gzip", "backup.tar.gz"},
		{"the same in one extension", "backup.tgz", "application/gzip", "backup.tgz"},
		{"a loose type says less than the name", "Выписка.csv", "text/plain", "Выписка.csv"},
		{"two known extensions", "Договор.doc.pdf", pdf, "Договор.doc.pdf"},
		{"no extension", "Договор", pdf, "Договор"},
		{"a year", "Отчёт 2026", pdf, "Отчёт 2026"},
		{"digits only", "2026.11", pdf, "2026.11"},
		{"a word", "scan.final", pdf, "scan.final"},
		{"non-ASCII tail", "Длинное.расширение", pdf, "Длинное.расширение"},
		{"a final dot", "Справка №1.", pdf, "Справка №1."},
		{"control characters", "Сп\x00ра\tвка\u202e.pdf", pdf, "Сп ра вка"},
		{"path separators stay in the title", `a/b\c.pdf`, pdf, `a/b\c`},
		{"nothing but an extension", ".pdf", pdf, ".pdf"},
		{"a lone joiner and an extension", "\u200d.pdf", pdf, ""},
		{"empty", "", pdf, ""},
		{"spaces around", "  ВНЖ .pdf\n", pdf, "ВНЖ"},
		{"a long name", long + long + ".pdf", pdf, long},
		{"a long name keeps an extension nothing gives back", long + ".p7s", unknown, strings.Repeat("я", docsbot.MaxTitleRunes-4) + ".p7s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := docsbot.FileTitle(tt.file, tt.mime)
			require.Equal(t, tt.want, got)
			require.Equal(t, got, docsbot.NormalizeTitle(got), "receiving the file does not cut it again")
		})
	}
}

// The name a user gives to a PDF is its title, whether they typed the extension or not,
// and the file is called the same. It is never cut.
func TestPDFTitle(t *testing.T) {
	long := strings.Repeat("я", docsbot.MaxTitleRunes)
	tests := []struct {
		name, in, want, file string
		err                  error
	}{
		{"a name", "Маршрут", "Маршрут", "Маршрут.pdf", nil},
		{"with the extension", "Маршрут.pdf", "Маршрут", "Маршрут.pdf", nil},
		{"in capitals", "Маршрут.PDF", "Маршрут", "Маршрут.pdf", nil},
		{"words and spaces around", "  Маршрут   по Италии .pdf\n", "Маршрут по Италии", "Маршрут по Италии.pdf", nil},
		{"dots inside", "Акт v1.2a", "Акт v1.2a", "Акт v1.2a.pdf", nil},
		{"digits with a dot", "1.2", "1.2", "1.2.pdf", nil},
		{"a date", "Скан 30.12.2026", "Скан 30.12.2026", "Скан 30.12.2026.pdf", nil},
		{"an extension under the extension", "Отчёт.docx.pdf", "Отчёт.docx.pdf", "Отчёт.docx.pdf", nil},
		{"an archive in its name", "a.tar.pdf", "a.tar.pdf", "a.tar.pdf", nil},
		{"slashes", `Рейс 1/2\3`, `Рейс 1/2\3`, "Рейс 1_2_3.pdf", nil},
		{"control and invisible characters", "Мар\x00шрут\t\u200bв\u202eРим", "Мар шрут в Рим", "Мар шрут в Рим.pdf", nil},
		{"the longest", long, long, long + ".pdf", nil},
		{"the longest with the extension", long + ".pdf", long, long + ".pdf", nil},
		{"too long", long + "я", "", "", docsbot.ErrTitleTooLong},
		{"too long with the extension", long + "я.pdf", "", "", docsbot.ErrTitleTooLong},
		{"another extension", "Договор.docx", "Договор.docx", "Договор.pdf", nil},
		{"only the extension", ".pdf", "", "", docsbot.ErrEmptyTitle},
		{"only the extension, in capitals", " .PDF ", "", "", docsbot.ErrEmptyTitle},
		{"only another extension", ".docx", "", "", docsbot.ErrEmptyTitle},
		{"invisible before the extension", "\u200b.pdf", "", "", docsbot.ErrEmptyTitle},
		{"a lone joiner before the extension", "\u200d.pdf", "", "", docsbot.ErrEmptyTitle},
		{"blank", " \n\u200b\t", "", "", docsbot.ErrEmptyTitle},
		{"empty", "", "", "", docsbot.ErrEmptyTitle},
		{"only joiners and other zero-width characters", "\u200d\u200c\u2060\ufeff\u200d", "", "", docsbot.ErrEmptyTitle},
		{"a path upwards", "../../x", "../../x", ".._.._x.pdf", nil},
		{"quotes", `Отель "Рим"; x='y'`, `Отель "Рим"; x='y'`, `Отель "Рим"; x='y'.pdf`, nil},
		{"lines", "Маршрут\r\nпо Италии", "Маршрут по Италии", "Маршрут по Италии.pdf", nil},
		{"the longest of emoji", strings.Repeat("🧳", docsbot.MaxTitleRunes), strings.Repeat("🧳", docsbot.MaxTitleRunes), strings.Repeat("🧳", docsbot.MaxTitleRunes) + ".pdf", nil},
		{"too many emoji", strings.Repeat("🧳", docsbot.MaxTitleRunes+1), "", "", docsbot.ErrTitleTooLong},
		{"a joined emoji", "👨\u200d👩\u200d👧", "👨\u200d👩\u200d👧", "👨\u200d👩\u200d👧.pdf", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := docsbot.PDFTitle(tt.in)

			require.Equal(t, tt.err, err)
			require.Equal(t, tt.want, got)
			if err == nil {
				require.Equal(t, got, docsbot.NormalizeTitle(got), "storing the PDF does not change it")
				require.Equal(t, tt.file, docsbot.RemoteName(got, "application/pdf", docsbot.KindDocument))
			}
		})
	}
}

func TestCaptionTitle(t *testing.T) {
	const unknown = "application/octet-stream"
	tests := []struct{ name, caption, file, mime, want string }{
		{"the type gives the extension", "Договор", "scan.pdf", "application/pdf", "Договор"},
		{"unknown type", "Договор", "Письмо.p7s", unknown, "Договор.p7s"},
		{"a loose type", "Декабрь", "Выписка.csv", "text/plain", "Декабрь.csv"},
		{"plain text", "Заметка", "readme.txt", "text/plain", "Заметка"},
		{"plain text, a dot in the file name", "Заметка", "report.final.txt", "text/plain", "Заметка"},
		{"a compressed tar", "Архив", "backup.tar.gz", "application/gzip", "Архив.tar.gz"},
		{"the caption has it", "Договор.P7S", "Письмо.p7s", unknown, "Договор.P7S"},
		{"the caption has another known one", "Договор.docx", "Письмо.bin", unknown, "Договор.docx"},
		{"no file name", "Договор", "", unknown, "Договор"},
		{"a long caption", strings.Repeat("я", 300), "Письмо.p7s", unknown, strings.Repeat("я", docsbot.MaxTitleRunes-4) + ".p7s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, docsbot.CaptionTitle(tt.caption, tt.file, tt.mime))
		})
	}
}

// A file of every type the bot knows comes to the cloud under its own name, and a
// document renamed or titled by a caption gets the extension of its type, once.
func TestFileNames_roundTrip(t *testing.T) {
	const ooxml, odf = "application/vnd.openxmlformats-officedocument.", "application/vnd.oasis.opendocument."
	types := map[string][]string{
		".pdf": {"application/pdf"},
		".jpg": {"image/jpeg", "image/jpg"}, ".png": {"image/png"}, ".webp": {"image/webp"}, ".heic": {"image/heic"},
		".heif": {"image/heif"}, ".tiff": {"image/tiff"}, ".gif": {"image/gif"}, ".bmp": {"image/bmp", "image/x-ms-bmp"},
		".svg": {"image/svg+xml"}, ".djvu": {"image/vnd.djvu"},
		".doc": {"application/msword"}, ".docx": {ooxml + "wordprocessingml.document"},
		".xls": {"application/vnd.ms-excel"}, ".xlsx": {ooxml + "spreadsheetml.sheet"},
		".ppt": {"application/vnd.ms-powerpoint"}, ".pptx": {ooxml + "presentationml.presentation"},
		".odt": {odf + "text"}, ".ods": {odf + "spreadsheet"}, ".odp": {odf + "presentation"},
		".pages": {"application/vnd.apple.pages"}, ".numbers": {"application/vnd.apple.numbers"}, ".key": {"application/vnd.apple.keynote"},
		".rtf": {"application/rtf", "text/rtf"}, ".txt": {"text/plain"}, ".csv": {"text/csv"}, ".html": {"text/html"},
		".xml": {"application/xml", "text/xml"}, ".json": {"application/json"}, ".md": {"text/markdown"}, ".epub": {"application/epub+zip"},
		".ics": {"text/calendar"}, ".vcf": {"text/vcard", "text/x-vcard"}, ".eml": {"message/rfc822"},
		".zip": {"application/zip", "application/x-zip-compressed"}, ".rar": {"application/vnd.rar", "application/x-rar-compressed", "application/x-rar"},
		".7z": {"application/x-7z-compressed"}, ".gz": {"application/gzip", "application/x-gzip"}, ".tar": {"application/x-tar"},
		".mp4": {"video/mp4"}, ".mov": {"video/quicktime"}, ".mp3": {"audio/mpeg"}, ".m4a": {"audio/mp4", "audio/x-m4a"},
	}
	for ext, mimes := range types {
		for _, mime := range mimes {
			t.Run(mime, func(t *testing.T) {
				remote := func(title string) string { return docsbot.RemoteName(title, mime, docsbot.KindDocument) }
				title := docsbot.FileTitle("Договор"+ext, mime)
				require.Equal(t, "Договор", title)
				require.Equal(t, "Договор", docsbot.FileTitle("Договор"+strings.ToUpper(ext), mime))
				for renamed, want := range map[string]string{
					title: "Договор" + ext, "Договор" + ext: "Договор" + ext, "Акт v1.2a": "Акт v1.2a" + ext, "report.final": "report.final" + ext, "Счёт 2026": "Счёт 2026" + ext,
				} {
					require.Equal(t, want, remote(renamed))
					require.Equal(t, want, remote(want), "the name is stable")
				}
			})
		}
	}
}
