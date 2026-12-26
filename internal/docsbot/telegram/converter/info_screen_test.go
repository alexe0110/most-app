package converter

import (
	"os"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/platform/convert"
	"github.com/alexe0110/most-app/internal/platform/fileinfo"
)

// convertFixture reads a metadata fixture of platform/convert.
func convertFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../platform/convert/testdata/" + name)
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

func TestInspectable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		doc  docsbot.Document
		want bool
	}{
		{"photo", docsbot.Document{Kind: docsbot.KindPhoto}, true},
		{"heic by mime", docsbot.Document{Kind: docsbot.KindDocument, MIME: "image/heic"}, true},
		{"docx by mime", docsbot.Document{Kind: docsbot.KindDocument, MIME: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}, true},
		{"generic mime, known extension", docsbot.Document{Kind: docsbot.KindDocument, MIME: "application/octet-stream", Title: "IMG_1.HEIC"}, true},
		{"generic mime, unknown extension", docsbot.Document{Kind: docsbot.KindDocument, MIME: "application/octet-stream", Title: "a.bin"}, false},
		{"video", docsbot.Document{Kind: docsbot.KindDocument, MIME: "video/mp4"}, false},
		{"over the download limit", docsbot.Document{Kind: docsbot.KindDocument, MIME: mimePDF, FileSize: 21 << 20}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, Inspectable(tt.doc))
		})
	}
}

// The screen says, when a file with metadata gets no «🧹 Очистить», why.
func TestWithheldNote(t *testing.T) {
	t.Parallel()
	pdfInfo := []convert.MetaBlock{convert.BlockPDFInfo}
	tests := []struct {
		name     string
		info     convert.FileInfo
		want     string
		canClean bool
	}{
		{"photo with metadata", convert.FileInfo{Type: convert.FileHEIC, Blocks: []convert.MetaBlock{convert.BlockEXIF}}, "", true},
		{"metadata without a value to show", convert.FileInfo{Type: convert.FilePNG, Blocks: []convert.MetaBlock{convert.BlockText}}, "", true},
		{"clean", convert.FileInfo{Type: convert.FileJPEG}, "", false},
		{"signed pdf", convert.FileInfo{Type: convert.FilePDF, Signed: true, Blocks: pdfInfo}, textInfoSigned, false},
		{"owner password", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, Blocks: pdfInfo}, textInfoEncryptedOwner, false},
		{"owner password wins over the signature", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, Signed: true, Blocks: pdfInfo}, textInfoEncryptedOwner, false},
		{"signed pdf without metadata: nothing to explain", convert.FileInfo{Type: convert.FilePDF, Signed: true}, "", false},
		{"user password: the screen says it", convert.FileInfo{Type: convert.FilePDF, Encrypted: true, NeedsPassword: true}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, withheldNote(tt.info))
			require.Equal(t, tt.canClean, canClean(tt.info))
			got, _ := fileinfo.Render("f", tt.info, withheldNote(tt.info))
			require.Contains(t, got, tt.want, "the note needs no escaping")
		})
	}
}

func TestInfoKeyboard_cleanButtonOnlyWhenThereIsSomethingToClean(t *testing.T) {
	t.Parallel()
	require.Len(t, infoKeyboard("d1", true).InlineKeyboard[0], 2)
	require.Len(t, infoKeyboard("d1", false).InlineKeyboard[0], 1)
	require.Equal(t, cbMenuCancel, infoKeyboard("d1", false).InlineKeyboard[0][0].CallbackData, "back removes the screen")
}

func TestFileFormat_coversEveryType(t *testing.T) {
	t.Parallel()
	for _, ft := range []convert.FileType{
		convert.FileJPEG, convert.FilePNG, convert.FileWebP, convert.FileHEIC,
		convert.FilePDF, convert.FileDOCX, convert.FileXLSX, convert.FilePPTX,
	} {
		require.Equal(t, string(ft), string(fileFormat(ft)), "the event value matches the detected type")
	}
}

func TestNotInspectableText(t *testing.T) {
	t.Parallel()
	big := docsbot.Document{Kind: docsbot.KindDocument, MIME: mimePDF, FileSize: 21 << 20}
	require.Equal(t, infoTooLargeText(), notInspectableText(big), "a stale button on a file over the limit")
	require.Contains(t, infoTooLargeText(), "20\u00a0МБ", "the limit is taken from convert.MaxInputBytes")
	require.Equal(t, textInfoUnsupported, notInspectableText(docsbot.Document{Kind: docsbot.KindDocument, MIME: "video/mp4"}))
}

func TestCleanedCaption(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		before, after convert.FileInfo
		want          string
	}{
		{"names the sensitive kinds first, then what was checked", convert.FileInfo{Type: convert.FileHEIC, Groups: []convert.GroupFields{
			group(convert.GroupLocation, sens("GPS:Coordinates", convert.Coordinates{Lat: 1, Lon: 2}), sens("EXIF:GPSImgDirection", 245.0)),
			group(convert.GroupDevice, sens("EXIF:Make", "Apple"), fld("EXIF:Software", "26.6")),
		}}, convert.FileInfo{Type: convert.FileHEIC},
			"🧹 Очищенная копия\nУбрал 4\u00a0поля, включая геолокация, направление съёмки, модель устройства\n" +
				"Проверил копию — не нашёл: EXIF и XMP. Может остаться: миниатюры и другие данные контейнера HEIC.\n" +
				"Оригинал не изменится, пока не выберешь."},
		{"nothing sensitive", convert.FileInfo{Type: convert.FileDOCX, Groups: []convert.GroupFields{group(convert.GroupDates, fld("Office:Created", "x"))}},
			convert.FileInfo{Type: convert.FileDOCX}, "🧹 Очищенная копия\nУбрал 1\u00a0поле\n" +
				"Проверил копию — не нашёл: свойства документа (docProps). Может остаться: комментарии и исправления с именами авторов, " +
				"встроенные объекты, миниатюра, метаданные картинок и другие части документа.\nОригинал не изменится, пока не выберешь."},
		{"nothing counted", convert.FileInfo{}, convert.FileInfo{}, "🧹 Очищенная копия\nОригинал не изменится, пока не выберешь."},
		{"names at most three kinds", convert.FileInfo{Groups: []convert.GroupFields{
			group(convert.GroupLocation, sens("GPS:Coordinates", convert.Coordinates{Lat: 1, Lon: 2})),
			group(convert.GroupAuthor, sens("PDF:Author", "Ann")),
			group(convert.GroupDevice, sens("EXIF:Make", "Apple")),
			group(convert.GroupOther, sens("PDF:Path", "/Users/ann")),
		}}, convert.FileInfo{}, "🧹 Очищенная копия\nУбрал 4\u00a0поля, включая геолокация, автор, модель устройства\nОригинал не изменится, пока не выберешь."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, cleanedCaption(tt.before, tt.after))
		})
	}
}

// maxCaptionUnits is Telegram's limit for a caption, in UTF-16 units.
const maxCaptionUnits = 1024

func TestCleanedCaption_fitsTelegramLimit(t *testing.T) {
	t.Parallel()
	every := convert.FileInfo{Dropped: 100000, Groups: []convert.GroupFields{
		group(convert.GroupLocation, sens("GPS:Coordinates", "x"), sens("EXIF:GPSImgDirection", "x")),
		group(convert.GroupAuthor, sens("PDF:Author", "x"), sens("EXIF:OwnerName", "x")),
		group(convert.GroupDevice, sens("EXIF:Make", "x"), sens("EXIF:BodySerialNumber", "x"), sens("XMP:HostComputer", "x")),
		group(convert.GroupOther, sens("PDF:Path", "x")),
	}}
	for _, ft := range []convert.FileType{
		convert.FileJPEG, convert.FilePNG, convert.FileWebP, convert.FileHEIC,
		convert.FilePDF, convert.FileDOCX, convert.FileXLSX, convert.FilePPTX,
	} {
		before := every
		before.Type = ft

		got := cleanedCaption(before, convert.FileInfo{Type: ft})

		require.Contains(t, got, "Может остаться", ft)
		require.LessOrEqual(t, len(utf16.Encode([]rune(got))), maxCaptionUnits, ft)
	}
}
