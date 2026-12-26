package fileinfo

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// convertFixture reads a metadata fixture of platform/convert.

func convertFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../convert/testdata/" + name)
	require.NoError(t, err)
	return data
}

func fld(key string, v any) convert.Field { return convert.Field{Key: key, Value: v} }

func sens(key string, v any) convert.Field {
	return convert.Field{Key: key, Value: v, Sensitive: true}
}

func group(g convert.Group, fields ...convert.Field) convert.GroupFields {
	return convert.GroupFields{Group: g, Fields: fields}
}

// phoneInfo is an iPhone photo with a place, a direction, a device and a long tail.

func phoneInfo() convert.FileInfo {
	return convert.FileInfo{
		Type: convert.FileHEIC, Size: 1700 << 10,
		Blocks: []convert.MetaBlock{convert.BlockEXIF, convert.BlockXMP},
		Groups: []convert.GroupFields{
			group(convert.GroupLocation,
				sens("GPS:Coordinates", convert.Coordinates{Lat: 43.26525, Lon: 76.97681}),
				sens("EXIF:GPSAltitude", 812.4),
				sens("EXIF:GPSImgDirection", 245.0)),
			group(convert.GroupDevice,
				sens("EXIF:Make", "Apple"), sens("EXIF:Model", "iPhone 17"), fld("EXIF:Software", "26.6")),
			group(convert.GroupDates,
				fld("EXIF:DateTimeOriginal", convert.Moment{
					Time: time.Date(2026, 10, 31, 15, 49, 0, 0, time.FixedZone("", 5*3600)), HasZone: true})),
			group(convert.GroupShooting, fld("EXIF:FNumber", 1.78), fld("EXIF:ExposureTime", 1.0/120), fld("EXIF:ISOSpeedRatings", int64(64))),
			group(convert.GroupImage, fld("Image:Size", convert.Dimensions{Width: 4032, Height: 3024})),
			group(convert.GroupOther, fld("XMP:ContentIdentifier", "A1B2"), fld("EXIF:MakerNoteApple", convert.Binary{Bytes: 512})),
		},
	}
}

func TestRenderInfo_structure(t *testing.T) {
	t.Parallel()

	got, cut := Render("IMG_8092.HEIC", phoneInfo(), "")

	require.False(t, cut)
	for _, want := range []string{
		"ℹ️ <b>О файле</b>\n<code>IMG_8092.HEIC</code> · HEIC · 1,7\u00a0МБ",
		"⚠️ <b>Найдено 13\u00a0полей, чувствительных — 5</b>\n<i>Геолокация, направление съёмки, модель устройства</i>",
		"<b>Координаты:</b> <code>43.26525, 76.97681</code>",
		"https://maps.google.com/?q=43.265250,76.976810",
		"<b>Высота:</b> 812\u00a0м",
		"<b>Направление:</b> 245° (юго-запад)",
		"<b>Версия ПО:</b> 26.6",
		"<b>Снято:</b> 31.10.2026 15:49 <i>(UTC+05:00)</i>",
		"<b>Диафрагма:</b> f/1.78",
		"<b>Выдержка:</b> 1/120\u00a0с",
		"<b>Разрешение:</b> 4032\u00a0×\u00a03024",
		"🔧 <b>Прочее</b> · 2\u00a0поля",
		"<code>XMP:ContentIdentifier</code>: <code>A1B2</code>",
		"<code>EXIF:MakerNoteApple</code>: <code>двоичные данные, 512\u00a0байт</code>",
	} {
		require.Contains(t, got, want)
	}
	// Open groups first, the order of the issue, folded groups last.
	var last int
	for _, title := range []string{groupLocation, groupDevice, groupDates, groupShooting, groupImage, groupOther} {
		name := strings.TrimPrefix(title[strings.Index(title, " ")+1:], " ")
		i := strings.Index(got, "<b>"+name+"</b>")
		require.Greater(t, i, last, name)
		last = i
	}
	require.NotContains(t, got, groupAuthor, "an empty group is left out")
	require.NotContains(t, got, groupSecurity)
	require.Equal(t, 3, strings.Count(got, "<blockquote expandable>"), "shooting, image and other are folded")
	require.Equal(t, 3, strings.Count(got, "<blockquote>"), "location, device and dates are open")
	require.NotContains(t, got, TextClean)
}

func TestRenderInfo_summary(t *testing.T) {
	t.Parallel()
	safe := convert.FileInfo{Type: convert.FilePDF, Blocks: []convert.MetaBlock{convert.BlockPDFInfo},
		Groups: []convert.GroupFields{group(convert.GroupDocument, fld("PDF:Pages", int64(4)))}}
	users := convert.FileInfo{Type: convert.FileDOCX, Blocks: []convert.MetaBlock{convert.BlockOfficeProps},
		Groups: []convert.GroupFields{
			group(convert.GroupAuthor, sens("Office:Creator", "Ann"), sens("Office:Company", "Acme")),
			group(convert.GroupDocument, sens("Office:Template", `C:\Users\ann\Normal.dotm`))}}
	pageXMP := convert.FileInfo{Type: convert.FilePDF, Blocks: []convert.MetaBlock{convert.BlockPageXMP},
		Groups: []convert.GroupFields{group(convert.GroupDocument, fld("PDF:Pages", int64(4)), fld("PDF:PageMetadata", int64(2)))}}
	clean := convert.FileInfo{Type: convert.FilePNG, Size: 100,
		Groups: []convert.GroupFields{group(convert.GroupImage, fld("Image:Size", convert.Dimensions{Width: 1, Height: 1}))}}

	tests := []struct {
		name string
		info convert.FileInfo
		want string
	}{
		{"nothing sensitive", safe, "✅ <b>Найдено 1\u00a0поле, чувствительных нет</b>"},
		{"unread page XMP is not called safe", pageXMP, "⚠️ <b>Найдено 2\u00a0поля</b>\n<i>XMP страниц не читаю — там может быть автор или программа</i>"},
		{"people and paths, each kind once", users, "Найдено 3\u00a0поля, чувствительных — 3</b>\n<i>Автор, имя пользователя в пути</i>"},
		{"clean file", clean, "<b>" + TextClean + "</b>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := Render("f", tt.info, "")
			require.Contains(t, got, tt.want)
		})
	}
}

func TestRenderInfo_valuesAreText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{"html", "<b>x</b> & y", "&lt;b&gt;x&lt;/b&gt; &amp; y"},
		{"quotes", `"><img src=x>`, "&#34;&gt;&lt;img src=x&gt;"},
		{"control and invisible characters", "a\x00b\u202Ec\u200Bd\x1b[0m", "abcd[0m"},
		{"line breaks", "one\r\ntwo\tthree", "one  two three"},
		{"long value", strings.Repeat("я", 300), strings.Repeat("я", maxShownRunes-1) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := convert.FileInfo{Type: convert.FileJPEG, Blocks: []convert.MetaBlock{convert.BlockEXIF},
				Groups: []convert.GroupFields{group(convert.GroupDevice, fld("EXIF:Software", tt.value))}}

			got, _ := Render("f", info, "")

			require.Contains(t, got, "<b>Версия ПО:</b> "+tt.want+"</blockquote>")
		})
	}
}

func TestRenderInfo_cleanFile(t *testing.T) {
	t.Parallel()
	got, cut := Render("a.png", convert.FileInfo{Type: convert.FilePNG, Size: 100}, "")

	require.False(t, cut)
	require.Contains(t, got, TextClean)
	require.NotContains(t, got, groupLocation)
	require.NotContains(t, got, "Найдено")
}

func TestRenderInfo_encryptedPDFIsNotCalledClean(t *testing.T) {
	t.Parallel()
	info := convert.FileInfo{Type: convert.FilePDF, Encrypted: true, NeedsPassword: true}

	got, _ := Render("a.pdf", info, "")

	require.Contains(t, got, TextEncrypted)
	require.NotContains(t, got, TextClean)
}

// An owner password alone does not hide the metadata: the reader gets the author
// and the rest, and the screen must show them.
func TestRenderInfo_ownerPasswordOnlyShowsWhatWasRead(t *testing.T) {
	t.Parallel()
	info := convert.FileInfo{Type: convert.FilePDF, Encrypted: true, Blocks: []convert.MetaBlock{convert.BlockPDFInfo},
		Groups: []convert.GroupFields{
			group(convert.GroupAuthor, sens("PDF:Author", "Ann Author")),
			group(convert.GroupSecurity, fld("PDF:Encrypted", true)),
		}}

	got, _ := Render("a.pdf", info, "")

	require.Contains(t, got, "<b>Автор:</b> Ann Author")
	require.NotContains(t, got, TextEncrypted, "they were read")
}

// The screen says what it checks for the format and, under it, what the bot has to
// say about cleaning.
func TestRender_scopeAndNote(t *testing.T) {
	t.Parallel()
	pdfInfo := []convert.MetaBlock{convert.BlockPDFInfo}
	author := []convert.GroupFields{group(convert.GroupAuthor, sens("PDF:Author", "Ann"))}
	pdfScope := "<i>Проверяю: свойства документа, XMP документа и страниц. Может остаться: аннотации, вложенные файлы, " +
		"поля форм, закладки, метаданные картинок, служебные данные программ и другие данные внутри PDF.</i>"
	tests := []struct {
		name string
		info convert.FileInfo
		note string
		want string // "" when nothing was checked
	}{
		{"photo with metadata", phoneInfo(), "",
			"<i>Проверяю: EXIF и XMP. Может остаться: миниатюры и другие данные контейнера HEIC.</i>\n\n"},
		{"clean jpeg: no claim beyond the scope", convert.FileInfo{Type: convert.FileJPEG}, "",
			"<b>" + TextClean + "</b>\n\n<i>Проверяю: EXIF (кроме ориентации), XMP, IPTC и комментарий. Может остаться: ориентация и цветовой профиль.</i>"},
		{"png", convert.FileInfo{Type: convert.FilePNG, Blocks: []convert.MetaBlock{convert.BlockText}}, "",
			"<i>Проверяю: EXIF (кроме ориентации), XMP, текстовые блоки и время изменения. Может остаться: ориентация, цветовой профиль и другие служебные блоки.</i>"},
		{"webp", convert.FileInfo{Type: convert.FileWebP}, "",
			"<i>Проверяю: EXIF (кроме ориентации) и XMP. Может остаться: ориентация, цветовой профиль и другие служебные блоки.</i>"},
		{"xlsx", convert.FileInfo{Type: convert.FileXLSX}, "",
			"<i>Проверяю: свойства документа (docProps). Может остаться: комментарии и исправления с именами авторов, " +
				"встроенные объекты, миниатюра, метаданные картинок и другие части документа.</i>"},
		{"a note", convert.FileInfo{Type: convert.FilePDF, Signed: true, Blocks: pdfInfo, Groups: author}, "Подпись <важна>.",
			pdfScope + "\nПодпись &lt;важна&gt;.\n\n"},
		{"user password: nothing was checked", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, NeedsPassword: true}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := Render("f", tt.info, tt.note)

			require.Contains(t, got, tt.want)
			require.Equal(t, tt.want != "", strings.Contains(got, "Проверяю"))
			assertTelegramHTML(t, got)
		})
	}
}
